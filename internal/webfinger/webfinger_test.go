package webfinger

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"yardr.dev/yardr/internal/source"
	"yardr.dev/yardr/internal/standin"
	"yardr.dev/yardr/internal/store"
)

func newKeys(t *testing.T) (key, enc string) {
	t.Helper()
	_, k, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if _, enc, err = store.GenerateEnc(); err != nil {
		t.Fatal(err)
	}
	return store.Public(k), enc
}

type link map[string]string

// jrd is the record of a yard: its subject and the three links it is read for.
func jrd(subject, endpoint, key, enc string) map[string]any {
	return map[string]any{"subject": subject, "links": []link{
		{"rel": relation + "endpoint", "href": endpoint},
		{"rel": relation + "signing-key", "href": keyData + key},
		{"rel": relation + "encryption-key", "href": keyData + enc},
		{"rel": "http://webfinger.net/rel/profile-page", "href": "https://my.example.com/ada"},
	}}
}

// far serves h over TLS as whatever public host is asked for: the lookup's
// connections go to it, and every name passes for a public one but those
// under private.example.com.
func far(t *testing.T, h http.HandlerFunc) {
	t.Helper()
	srv := httptest.NewTLSServer(h)
	t.Cleanup(srv.Close)
	wasTransport, wasHost := publicTransport, publicHost
	t.Cleanup(func() { publicTransport, publicHost = wasTransport, wasHost })
	publicTransport = func(bound time.Duration) *http.Transport {
		tr := wasTransport(bound)
		tr.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
			return new(net.Dialer).DialContext(ctx, network, srv.Listener.Addr().String())
		}
		tr.TLSClientConfig = srv.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
		return tr
	}
	publicHost = func(_ context.Context, host string) error {
		if strings.HasSuffix(host, "private.example.com") {
			return fmt.Errorf("the host %s has the address 10.0.0.5, which is not public", host)
		}
		return nil
	}
}

func answerJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/jrd+json")
	_ = json.NewEncoder(w).Encode(v)
}

const ada = "https://my.example.com/ada/kestrel"

// A lookup is one GET of the record at the address's own host, with the
// address as its resource, and gives what the yard's invite would hold, marked
// as looked up.
func TestLookup(t *testing.T) {
	key, enc := newKeys(t)
	var asked []string
	far(t, func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.Method+" "+r.Host+r.URL.Path+" "+r.URL.Query().Get("resource"))
		answerJSON(w, jrd(r.URL.Query().Get("resource"), "https://my.example.com/peers/ada/kestrel", key, enc))
	})
	inv, err := Client{}.Lookup(context.Background(), ada)
	want := store.Invite{Name: "kestrel", Key: key, Enc: enc, URL: "https://my.example.com/peers/ada/kestrel", Public: true}
	if err != nil || inv != want {
		t.Fatalf("Lookup = %+v, %v; want %+v", inv, err, want)
	}
	if len(asked) != 1 || asked[0] != "GET my.example.com/.well-known/webfinger "+ada {
		t.Fatalf("the lookup asked %q", asked)
	}
	// An https edge gives no address an exception: one under it is looked up
	// as any other is.
	if inv, err := (Client{Edge: "https://my.example.com"}).Lookup(context.Background(), ada); err != nil || !inv.Public {
		t.Fatalf("Lookup under an https edge = %+v, %v", inv, err)
	}
	// The host is read in lower case and 443 is https's own port.
	if a, err := (Client{}).Parse("https://My.Example.COM:443/ada/kestrel/"); err != nil || a.URL != ada || a.Host != "my.example.com" || a.Name != "kestrel" {
		t.Fatalf("Parse = %+v, %v", a, err)
	}
	if a, err := (Client{}).Parse("https://kestrel.example.com"); err != nil || a.Name != "kestrel.example.com" {
		t.Fatalf("Parse of an address with no path = %+v, %v", a, err)
	}
}

// An address that is not an https URL on 443 of a public host name is refused
// before anything is asked.
func TestAddressRefused(t *testing.T) {
	var asked atomic.Int32
	far(t, func(http.ResponseWriter, *http.Request) { asked.Add(1) })
	for _, bad := range []string{
		"", "ada/kestrel", "kestrel", "http://my.example.com/ada/kestrel", "ftp://my.example.com/ada",
		"https://my.example.com:8790/ada/kestrel", "https://my.example.com:/ada/kestrel",
		"https://ada@my.example.com/kestrel", "https://ada:pw@my.example.com/kestrel",
		ada + "?a=1", ada + "?", ada + "#a", ada + "#",
		"https://127.0.0.1/ada", "https://10.0.0.5/ada", "https://8.8.8.8/ada", "https://[::1]/ada", "https://[2606:4700::1111]/ada",
		"https://2130706433/ada", "https://0x7f.1/ada", "https://127.1/ada",
		"https://localhost/ada", "https://kestrel/ada", "https://a.localhost/ada", "https://kestrel.local/ada",
		"https://db.internal/ada", "https://nas.home.arpa/ada", "https://NAS.Home.ARPA/ada", "https://my.example.com./ada",
		"https://m\u00fc.example.com/ada", "https://my.example.com/ada/ke strel", "https://my.example.com/ada/%2e%2e",
		"https://my.example.com/" + strings.Repeat("a", maxAddress),
	} {
		if inv, err := (Client{}).Lookup(context.Background(), bad); err == nil {
			t.Errorf("Lookup(%q) = %+v, want it refused", bad, inv)
		}
	}
	if n := asked.Load(); n != 0 {
		t.Fatalf("%d requests were made for addresses that are refused", n)
	}
}

// A record that is not the address's own, whole and small, gives no invite.
func TestRecordRefused(t *testing.T) {
	key, enc := newKeys(t)
	endpoint := "https://my.example.com/peers/ada/kestrel"
	without := func(rel string) map[string]any {
		rec := jrd(ada, endpoint, key, enc)
		var kept []link
		for _, l := range rec["links"].([]link) {
			if l["rel"] != relation+rel {
				kept = append(kept, l)
			}
		}
		rec["links"] = kept
		return rec
	}
	twice := jrd(ada, endpoint, key, enc)
	twice["links"] = append(twice["links"].([]link), link{"rel": relation + "signing-key", "href": keyData + key})
	record := func(v any) http.HandlerFunc { return func(w http.ResponseWriter, _ *http.Request) { answerJSON(w, v) } }
	var led atomic.Int32
	for name, tc := range map[string]struct {
		h    http.HandlerFunc
		want string
	}{
		"another address's":        {record(jrd("https://my.example.com/ada/other", endpoint, key, enc)), "not of this address"},
		"no subject":               {record(jrd("", endpoint, key, enc)), "not of this address"},
		"no signing key":           {record(without("signing-key")), "no signing key"},
		"no encryption key":        {record(without("encryption-key")), "no encryption key"},
		"no endpoint":              {record(without("endpoint")), "names no endpoint"},
		"two signing keys":         {record(twice), "two links signing-key"},
		"a signing key that is no": {record(jrd(ada, endpoint, "abc", enc)), "its signing key"},
		"an encryption key too":    {record(jrd(ada, endpoint, key, "abc")), "its encryption key"},
		"an http endpoint":         {record(jrd(ada, "http://my.example.com/peers/ada/kestrel", key, enc)), "not https"},
		"an endpoint on a port":    {record(jrd(ada, "https://my.example.com:8790/peers", key, enc)), "names a port"},
		"a loopback endpoint":      {record(jrd(ada, "https://127.0.0.1/peers", key, enc)), "no host name"},
		"an endpoint with a query": {record(jrd(ada, endpoint+"?a=1", key, enc)), "a query"},
		"a private endpoint":       {record(jrd(ada, "https://a.private.example.com/peers", key, enc)), "which is not public"},
		"a redirect": {func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/next" {
				led.Add(1)
				answerJSON(w, jrd(ada, endpoint, key, enc))
				return
			}
			http.Redirect(w, r, "https://my.example.com/next", http.StatusFound)
		}, "redirect (302)"},
		"over the size": {func(w http.ResponseWriter, _ *http.Request) {
			rec := jrd(ada, endpoint, key, enc)
			rec["aliases"] = []string{strings.Repeat("a", maxRecord)}
			answerJSON(w, rec)
		}, "larger than 32768 bytes"},
		"a page": {func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, "<p>hello")
		}, "no WebFinger record"},
		"no JSON":  {func(w http.ResponseWriter, _ *http.Request) { answerJSON(w, "ada") }, "no WebFinger record"},
		"no yard":  {http.NotFound, "yardr edge findable on"},
		"an error": {func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(500) }, "it answered 500"},
	} {
		t.Run(name, func(t *testing.T) {
			far(t, tc.h)
			inv, err := Client{}.Lookup(context.Background(), ada)
			if err == nil || !strings.Contains(err.Error(), tc.want) || inv != (store.Invite{}) {
				t.Fatalf("Lookup = %+v, %v; want an error that says %q", inv, err, tc.want)
			}
		})
	}
	if led.Load() != 0 {
		t.Fatal("the redirect was followed")
	}
}

// A lookup connects to nothing but a public address: a name that has any other
// is refused before the dial, and one that is public to that check and private
// to the connection is refused at the connection. The guard is the product's
// own here; only the port is the test's listener's, which must accept nothing.
func TestLookupDialsNoPrivateAddress(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	accepted := make(chan struct{}, 8)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			c.Close()
			accepted <- struct{}{}
		}
	}()
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	was := publicTransport
	defer func() { publicTransport = was }()
	publicTransport = func(bound time.Duration) *http.Transport {
		tr := source.PublicTransport(bound)
		dial := tr.DialContext
		tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, _, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			return dial(ctx, network, net.JoinHostPort(host, port))
		}
		return tr
	}
	public := []string{"8.8.8.8"}
	names := &standin.Names{Hosts: map[string][][]string{
		"loopback.example.com":   {{"127.0.0.1"}},
		"private.example.com":    {{"10.0.0.5"}},
		"shared.example.com":     {{"100.64.0.1"}},
		"translated.example.com": {{"64:ff9b::7f00:1"}},
		"mixed.example.com":      {{"8.8.8.8", "127.0.0.1"}},
		"turned.example.com":     {public, {"127.0.0.1"}},
		"turned10.example.com":   {public, {"10.0.0.5"}},
		"turned100.example.com":  {public, {"100.64.0.1"}},
		"turned64.example.com":   {public, {"64:ff9b::a00:5"}},
		"turned6.example.com":    {public, {"::1"}},
	}}
	old := net.DefaultResolver
	net.DefaultResolver = names.Resolver()
	defer func() { net.DefaultResolver = old }()
	for host := range names.Hosts {
		want := "which is not public"
		if strings.HasPrefix(host, "turned") {
			want = "is dialled only where it is public"
		}
		_, err := Client{}.Lookup(context.Background(), "https://"+host+"/ada/kestrel")
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("Lookup at %s = %v, want %q", host, err, want)
		}
	}
	// The listener counts: the test's own connection is the first it takes.
	c, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	<-accepted
	if n := len(accepted); n != 0 {
		t.Fatalf("the lookups connected to the loopback %d times", n)
	}
}

// Beside a stand-in edge, which is plain http on this machine, an address
// under it is looked up there and its invite is not marked; any other address
// is held to the rules of every address, and so is that one for a yard that is
// not connected to it.
func TestLookupAtAStandInEdge(t *testing.T) {
	key, enc := newKeys(t)
	var srv *httptest.Server
	endpoint := "/peers/ada/kestrel"
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		to := endpoint
		if strings.HasPrefix(to, "/") {
			to = srv.URL + to
		}
		answerJSON(w, jrd(r.URL.Query().Get("resource"), to, key, enc))
	}))
	defer srv.Close()
	address := srv.URL + "/ada/kestrel"
	inv, err := Client{Edge: srv.URL}.Lookup(context.Background(), address)
	if want := (store.Invite{Name: "kestrel", Key: key, Enc: enc, URL: srv.URL + endpoint}); err != nil || inv != want {
		t.Fatalf("Lookup = %+v, %v; want %+v", inv, err, want)
	}
	for name, c := range map[string]Client{"no edge": {}, "an https edge": {Edge: "https://my.example.com"}, "another stand-in": {Edge: "http://127.0.0.1:1"}} {
		if _, err := c.Lookup(context.Background(), address); err == nil || !strings.Contains(err.Error(), "not https") {
			t.Errorf("Lookup with %s = %v, want it refused", name, err)
		}
	}
	endpoint = "http://127.0.0.1:1/peers/ada/kestrel"
	if _, err := (Client{Edge: srv.URL}).Lookup(context.Background(), address); err == nil || !strings.Contains(err.Error(), "not under the stand-in edge") {
		t.Fatalf("an endpoint elsewhere = %v, want it refused", err)
	}
}
