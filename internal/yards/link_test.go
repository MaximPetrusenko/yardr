package yards

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"yardr.dev/yardr/internal/standin"
	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/storetest"
	"yardr.dev/yardr/internal/webfinger"
	"yardr.dev/yardr/internal/yardkey"
)

// linkYard is a yard that is asked for links, with its lookups in the test's
// hands: at is what each address resolves to, looked the addresses looked up.
type linkYard struct {
	st     store.API
	rc     *Receiver
	to     string
	now    time.Time
	at     map[string]store.Invite
	looked []string
}

func newLinkYard(t *testing.T) *linkYard {
	t.Helper()
	api, own := storetest.NewOwned(t)
	keyFile := filepath.Join(t.TempDir(), "peer.key")
	key, _, err := yardkey.Ensure(keyFile)
	if err != nil {
		t.Fatal(err)
	}
	y := &linkYard{st: api, rc: NewReceiver(own, keyFile, nil), to: store.Public(key),
		now: time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC), at: map[string]store.Invite{}}
	y.rc.SetClock(func() time.Time { return y.now })
	y.rc.asks.lookup = func(_ context.Context, _ webfinger.Client, address string) (store.Invite, error) {
		y.looked = append(y.looked, address)
		inv, ok := y.at[address]
		if !ok {
			return store.Invite{}, errors.New("no yard that can be found is at that address")
		}
		return inv, nil
	}
	return y
}

func newAsker(t *testing.T) ed25519.PrivateKey {
	t.Helper()
	k, _, err := yardkey.Ensure(filepath.Join(t.TempDir(), "asker.key"))
	if err != nil {
		t.Fatal(err)
	}
	return k
}

// found puts key's yard at address.
func (y *linkYard) found(address string, key ed25519.PrivateKey) {
	y.at[address] = store.Invite{Name: address[strings.LastIndexByte(address, '/')+1:], Key: store.Public(key), URL: "https://my.example.com/peers/x", Public: true}
}

// ask is an ask of key's yard to y, signed over body, which change may then
// spoil.
func (y *linkYard) ask(t *testing.T, key ed25519.PrivateKey, body []byte, change func(*http.Request)) *http.Request {
	t.Helper()
	nonce, err := store.NewPeerNonce()
	if err != nil {
		t.Fatal(err)
	}
	desc := store.PeerRequestSig{Method: http.MethodPost, Authority: "example.com", Path: PathLink, To: y.to, Nonce: nonce}
	input, sig := yardkey.SignPeerRequest(key, &desc, body, y.now)
	r := httptest.NewRequest(http.MethodPost, PathLink, bytes.NewReader(body))
	for name, value := range map[string]string{yardkey.HeaderSigInput: input, yardkey.HeaderSignature: sig, yardkey.HeaderPeerTo: y.to,
		yardkey.HeaderPeerNonce: nonce, yardkey.HeaderContentDigest: desc.Digest} {
		r.Header.Set(name, value)
	}
	if change != nil {
		change(r)
	}
	return r
}

func addressed(address string) []byte {
	b, _ := json.Marshal(map[string]string{"address": address})
	return b
}

// serve is y's answer to r: its status and its body, which must be signed as
// the answer to r, and is a 401's only where it is not.
func (y *linkYard) serve(t *testing.T, r *http.Request) (int, string) {
	t.Helper()
	w := httptest.NewRecorder()
	y.rc.Handler().ServeHTTP(w, r)
	desc, err := described(r)
	if err != nil {
		t.Fatal(err)
	}
	err = yardkey.VerifyPeerResponse(y.to, w.Code, desc, w.Header().Get(yardkey.HeaderPeerNonce), w.Header().Get(yardkey.HeaderContentDigest),
		w.Header().Get(yardkey.HeaderSigInput), w.Header().Get(yardkey.HeaderSignature), w.Body.Bytes())
	if signed := err == nil; signed == (w.Code == http.StatusUnauthorized) {
		t.Fatalf("a %d answer, signed: %v (%v)", w.Code, signed, err)
	}
	return w.Code, strings.TrimSpace(w.Body.String())
}

func (y *linkYard) told(t *testing.T) []store.Event {
	t.Helper()
	evs, err := y.st.Events(context.Background(), "", 500)
	if err != nil {
		t.Fatal(err)
	}
	var out []store.Event
	for _, e := range evs {
		if e.Kind == "peer_link_asked" {
			out = append(out, e)
		}
	}
	return out
}

const adas = "https://my.example.com/ada/kestrel"

// An ask from a yard whose address holds is told once a day, whatever it asks
// in between, and answered in one word; a yard that is a peer already is
// answered without a lookup.
func TestLinkAsked(t *testing.T) {
	y, key := newLinkYard(t), newAsker(t)
	y.found(adas, key)
	for i := range 3 {
		if code, body := y.serve(t, y.ask(t, key, addressed(adas), nil)); code != http.StatusAccepted || body != `{"state":"asked"}` {
			t.Fatalf("ask %d = %d %s", i, code, body)
		}
		y.now = y.now.Add(6 * time.Hour)
	}
	evs := y.told(t)
	if len(evs) != 1 || evs[0].Actor != "yard" || len(evs[0].Data) != 3 ||
		evs[0].Data["address"] != adas || evs[0].Data["name"] != "kestrel" || evs[0].Data["key"] != store.Public(key) {
		t.Fatalf("peer_link_asked after three asks in a day = %+v", evs)
	}
	y.now = y.now.Add(6 * time.Hour) // a day after the one told
	if code, _ := y.serve(t, y.ask(t, key, addressed(adas), nil)); code != http.StatusAccepted || len(y.told(t)) != 2 {
		t.Fatalf("an ask the next day = %d, told %d", code, len(y.told(t)))
	}

	if _, err := y.st.AddPeer(context.Background(), store.Peer{Name: "ada", Key: store.Public(key)}, "jo"); err != nil {
		t.Fatal(err)
	}
	looked := len(y.looked)
	y.now = y.now.Add(time.Hour)
	if code, body := y.serve(t, y.ask(t, key, addressed(adas), nil)); code != http.StatusOK || body != `{"state":"linked"}` {
		t.Fatalf("the ask of a peer = %d %s", code, body)
	}
	if len(y.looked) != looked || len(y.told(t)) != 2 {
		t.Fatalf("the ask of a peer looked up %d addresses and told %d", len(y.looked)-looked, len(y.told(t))-2)
	}
}

// What is wrong before the lookup causes none and is not told: the 401s, which
// are not signed, and the 400s, which are.
func TestLinkRefusedBeforeTheLookup(t *testing.T) {
	y, key, other := newLinkYard(t), newAsker(t), newAsker(t)
	y.found(adas, key)
	good := addressed(adas)
	header := func(name, value string) func(*http.Request) {
		return func(r *http.Request) { r.Header.Set(name, value) }
	}
	for name, tc := range map[string]struct {
		r    *http.Request
		want int
	}{
		"no signature": {y.ask(t, key, good, func(r *http.Request) { r.Header.Del(yardkey.HeaderSignature); r.Header.Del(yardkey.HeaderSigInput) }), 401},
		"another key's signature": {y.ask(t, key, good, func(r *http.Request) {
			r.Header.Set(yardkey.HeaderSignature, y.ask(t, other, good, nil).Header.Get(yardkey.HeaderSignature))
		}), 401},
		"another yard's Yardr-Peer-To": {y.ask(t, key, good, header(yardkey.HeaderPeerTo, store.Public(other))), 401},
		"another digest signed for":    {y.ask(t, key, good, header(yardkey.HeaderContentDigest, store.ContentDigest([]byte("x")))), 401},
		"a body that is not the digest's": {y.ask(t, key, good, func(r *http.Request) {
			r.Body = io.NopCloser(bytes.NewReader(addressed(adas + "x")))
		}), 400},
		"a body over 4 KiB":   {y.ask(t, key, append(good, bytes.Repeat([]byte(" "), maxLinkBody)...), nil), 400},
		"no JSON":             {y.ask(t, key, []byte("kestrel"), nil), 400},
		"no address":          {y.ask(t, key, []byte("{}"), nil), 400},
		"a private address":   {y.ask(t, key, addressed("https://10.0.0.5/ada"), nil), 400},
		"an address on http":  {y.ask(t, key, addressed("http://my.example.com/ada/kestrel"), nil), 400},
		"an address inside":   {y.ask(t, key, addressed("https://nas.local/ada"), nil), 400},
		"an address on 8790":  {y.ask(t, key, addressed("https://my.example.com:8790/ada"), nil), 400},
		"a loopback stand-in": {y.ask(t, key, addressed("http://127.0.0.1:1/ada/kestrel"), nil), 400},
	} {
		if code, body := y.serve(t, tc.r); code != tc.want {
			t.Errorf("%s = %d %s, want %d", name, code, body, tc.want)
		}
	}
	// Signed ten minutes ago.
	late := y.ask(t, key, good, nil)
	y.now = y.now.Add(10 * time.Minute)
	if code, _ := y.serve(t, late); code != http.StatusUnauthorized {
		t.Errorf("an old signature = %d, want 401", code)
	}
	if len(y.looked) != 0 || len(y.told(t)) != 0 {
		t.Fatalf("the refused asks looked up %q and told %+v", y.looked, y.told(t))
	}
}

// An address that does not hold is answered 403 after one lookup, and not
// told: a record of another key, and any lookup that fails (webfinger's tests
// say which those are).
func TestLinkRefusedAfterTheLookup(t *testing.T) {
	y, key, other := newLinkYard(t), newAsker(t), newAsker(t)
	y.found(adas, key)
	for _, address := range []string{adas, "https://my.example.com/ada/nowhere"} {
		for range 2 {
			if code, body := y.serve(t, y.ask(t, other, addressed(address), nil)); code != http.StatusForbidden || body != `{"refused":"not_found_there"}` {
				t.Errorf("%s = %d %s, want 403", address, code, body)
			}
		}
	}
	if len(y.looked) != 2 || len(y.told(t)) != 0 {
		t.Fatalf("looked up %q, want each address once: a failure is kept too; told %+v", y.looked, y.told(t))
	}
}

// A result stands five minutes for its whole address and for no other: two
// yards of one account, at one host, never answer for each other.
func TestLinkLookupsAreKeptByWholeAddress(t *testing.T) {
	y, one, two := newLinkYard(t), newAsker(t), newAsker(t)
	const second = "https://my.example.com/ada/laptop"
	y.found(adas, one)
	y.found(second, two)
	want := func(key ed25519.PrivateKey, address string, code int) {
		t.Helper()
		if got, body := y.serve(t, y.ask(t, key, addressed(address), nil)); got != code {
			t.Fatalf("the ask from %s = %d %s, want %d", address, got, body, code)
		}
	}
	want(one, adas, 202)
	want(two, second, 202)
	want(one, second, 403)
	want(two, adas, 403)
	if len(y.looked) != 2 {
		t.Fatalf("looked up %q, want each address once", y.looked)
	}
	y.now = y.now.Add(linkKept - time.Second)
	want(one, adas, 202)
	if len(y.looked) != 2 {
		t.Fatalf("looked up again before five minutes: %q", y.looked)
	}
	y.now = y.now.Add(time.Second)
	want(one, adas, 202)
	if len(y.looked) != 3 {
		t.Fatalf("looked up %q, want the address again after five minutes", y.looked)
	}
}

// The three limits on lookups in an hour: for a host, for a key and in all.
// Over one the answer is 429, with no lookup and nothing told, and an hour
// later there is room again.
func TestLinkLookupLimits(t *testing.T) {
	address := func(host, n int) string { return fmt.Sprintf("https://h%d.example.com/ada/y%d", host, n) }
	for name, tc := range map[string]struct {
		room int
		// from is the nth ask's: its address, and whether its key is new.
		from func(n int) (string, bool)
	}{
		"for a host": {linkHostLookup, func(n int) (string, bool) { return address(0, n), true }},
		"for a key":  {linkKeyLookup, func(n int) (string, bool) { return address(n, n), false }},
		"in all":     {linkAllLookup, func(n int) (string, bool) { return address(n/4, n), n%4 == 0 }},
	} {
		t.Run(name, func(t *testing.T) {
			y, key := newLinkYard(t), newAsker(t)
			ask := func(n int) int {
				at, fresh := tc.from(n)
				if fresh {
					key = newAsker(t)
				}
				y.found(at, key)
				code, _ := y.serve(t, y.ask(t, key, addressed(at), nil))
				return code
			}
			for n := range tc.room {
				if code := ask(n); code != http.StatusAccepted {
					t.Fatalf("ask %d = %d, want 202", n, code)
				}
			}
			told := len(y.told(t))
			if code := ask(tc.room); code != http.StatusTooManyRequests {
				t.Fatalf("the ask over the limit = %d, want 429", code)
			}
			if len(y.looked) != tc.room || len(y.told(t)) != told {
				t.Fatalf("the ask over the limit looked up (%d, want %d) or was told", len(y.looked), tc.room)
			}
			y.now = y.now.Add(linkHour)
			if code := ask(tc.room); code != http.StatusAccepted {
				t.Fatalf("the ask an hour later = %d, want 202", code)
			}
		})
	}
}

// At most 32 asks are told in a day, however many keys ask; the answer does
// not say which were.
func TestLinkAsksToldInADay(t *testing.T) {
	y := newLinkYard(t)
	ask := func(n int) {
		t.Helper()
		key, at := newAsker(t), fmt.Sprintf("https://h%d.example.com/ada/y", n)
		y.found(at, key)
		if code, body := y.serve(t, y.ask(t, key, addressed(at), nil)); code != http.StatusAccepted || body != `{"state":"asked"}` {
			t.Fatalf("ask %d = %d %s", n, code, body)
		}
	}
	for n := range linkTold + 3 {
		ask(n)
	}
	if got := len(y.told(t)); got != linkTold {
		t.Fatalf("told %d asks in a day, want %d", got, linkTold)
	}
	y.now = y.now.Add(linkDay)
	ask(100)
	if got := len(y.told(t)); got != linkTold+1 {
		t.Fatalf("told %d asks a day later, want %d", got, linkTold+1)
	}
}

// AskLink takes the other yard's word only where its key signed it for this
// very ask: an answer kept and played for the next one is refused, as is one
// by another key, and a redirect is not followed.
func TestAskLinkTakesOnlyItsOwnAnswer(t *testing.T) {
	y, key := newLinkYard(t), newAsker(t)
	y.now = time.Now()
	y.found(adas, key)
	var kept *httptest.ResponseRecorder
	replay := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !replay {
			kept = httptest.NewRecorder()
			y.rc.Handler().ServeHTTP(kept, r)
		}
		for name, values := range kept.Header() {
			w.Header()[name] = values
		}
		w.WriteHeader(kept.Code)
		_, _ = w.Write(kept.Body.Bytes())
	}))
	defer srv.Close()
	ctx, c, p := context.Background(), &Caller{Key: key}, store.Peer{Name: "far", Key: y.to, URL: srv.URL}
	if state, err := c.AskLink(ctx, p, adas); err != nil || state != LinkAsked {
		t.Fatalf("AskLink = %q, %v", state, err)
	}
	replay = true
	if state, err := c.AskLink(ctx, p, adas); !errors.Is(err, ErrUnsigned) || state != "" {
		t.Fatalf("AskLink answered with the last answer = %q, %v; want ErrUnsigned", state, err)
	}
	replay = false
	if state, err := c.AskLink(ctx, store.Peer{Name: "far", Key: store.Public(key), URL: srv.URL}, adas); !errors.Is(err, ErrUnsigned) || state != "" {
		t.Fatalf("AskLink answered by another key = %q, %v; want ErrUnsigned", state, err)
	}
	if _, err := c.AskLink(ctx, p, "https://my.example.com/ada/nowhere"); err == nil || !strings.Contains(err.Error(), "(403)") {
		t.Fatalf("AskLink from an address that does not hold = %v", err)
	}
}

// No request to a peer follows a redirect: what it leads to hears nothing.
func TestCallerFollowsNoRedirect(t *testing.T) {
	var led atomic.Int32
	next := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { led.Add(1) }))
	defer next.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, next.URL+r.URL.Path, http.StatusTemporaryRedirect)
	}))
	defer srv.Close()
	c, p := sealedPair(t, srv.URL)
	ctx := context.Background()
	for name, hc := range map[string]*http.Client{"the default client": nil, "a client of its own": {}} {
		c.HTTP = hc
		_, pull := c.Pull(ctx, p, 0, 0)
		_, ask := c.AskLink(ctx, p, adas)
		for what, err := range map[string]error{"push": c.Push(ctx, p, store.PeerMessage{ID: "m1", Kind: "ping", Body: json.RawMessage(`{}`)}), "pull": pull, "ask": ask} {
			if !errors.Is(err, ErrUnsigned) || !strings.Contains(err.Error(), "307") {
				t.Errorf("a %s by %s answered with a redirect = %v, want the 307 refused", what, name, err)
			}
		}
	}
	if led.Load() != 0 {
		t.Fatalf("a redirect was followed %d times", led.Load())
	}
}

// sealedPair is a caller and the peer it calls at url, both keys pinned.
func sealedPair(t *testing.T, url string) (*Caller, store.Peer) {
	t.Helper()
	priv, _, err := store.GenerateEnc()
	if err != nil {
		t.Fatal(err)
	}
	_, enc, err := store.GenerateEnc()
	if err != nil {
		t.Fatal(err)
	}
	return &Caller{Key: newAsker(t), Enc: priv}, store.Peer{Name: "far", Key: store.Public(newAsker(t)), Enc: enc, URL: url}
}

// A peer whose URL came from a lookup is checked at every connection, not only
// when it was looked up: once its name points at this network, a push, a pull
// and an ask connect to nothing there. A peer an operator typed is dialled
// wherever the name leads, as before.
func TestMarkedPeerIsDialledAtAPublicAddressOnly(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var accepted atomic.Int32
	srv := &http.Server{Handler: http.NotFoundHandler(), ConnState: func(_ net.Conn, s http.ConnState) {
		if s == http.StateNew {
			accepted.Add(1)
		}
	}}
	go func() { _ = srv.Serve(ln) }()
	defer srv.Close()
	_, port, _ := net.SplitHostPort(ln.Addr().String())

	old := net.DefaultResolver
	defer func() { net.DefaultResolver = old }()
	names := &standin.Names{Hosts: map[string][][]string{"far.example.com": {{"8.8.8.8"}, {"127.0.0.1"}}}}
	net.DefaultResolver = names.Resolver()
	// Public when it was looked up.
	if ips, err := net.DefaultResolver.LookupHost(context.Background(), "far.example.com"); err != nil || len(ips) != 1 || ips[0] != "8.8.8.8" {
		t.Fatalf("the first lookup = %v, %v", ips, err)
	}
	c, p := sealedPair(t, "http://far.example.com:"+port)
	c.HTTP = &http.Client{} // what the daemon gives it does not lift the check
	call := func(p store.Peer) map[string]error {
		ctx := context.Background()
		_, pull := c.Pull(ctx, p, 0, 0)
		_, ask := c.AskLink(ctx, p, adas)
		return map[string]error{"push": c.Push(ctx, p, store.PeerMessage{ID: "m1", Kind: "ping", Body: json.RawMessage(`{}`)}), "pull": pull, "ask": ask}
	}
	p.Public = true
	for what, err := range call(p) {
		if err == nil || !strings.Contains(err.Error(), "dialled only where it is public") {
			t.Errorf("a %s to a marked peer that moved inside = %v, want it refused at the dial", what, err)
		}
	}
	if n := accepted.Load(); n != 0 {
		t.Fatalf("the private listener accepted %d connections for a marked peer", n)
	}
	p.Public = false
	for what, err := range call(p) {
		if !errors.Is(err, ErrUnsigned) || !strings.Contains(err.Error(), "404") {
			t.Errorf("a %s to a peer the operator typed = %v, want the 404 of what listens there", what, err)
		}
	}
	if n := accepted.Load(); n != 3 {
		t.Fatalf("the listener accepted %d connections for an unmarked peer, want 3", n)
	}
}

// pipes is a listener whose connections are pipes in this process, which a
// synctest bubble's clock can wait on.
type pipes struct {
	conns chan net.Conn
	done  chan struct{}
}

func (p *pipes) Accept() (net.Conn, error) {
	select {
	case c := <-p.conns:
		return c, nil
	case <-p.done:
		return nil, net.ErrClosed
	}
}
func (p *pipes) Close() error   { close(p.done); return nil }
func (p *pipes) Addr() net.Addr { return &net.IPAddr{} }

// A pull held longer than a lookup may take still completes on a marked link:
// the checked transport it goes over is the product's, with no bound of its
// own, and only the connection is the test's. The hold is on the bubble's
// clock, so the test takes no real time.
func TestHeldPullOutlastsALookupOnAMarkedLink(t *testing.T) {
	const held = 50 * time.Second
	was := publicTransport
	defer func() { publicTransport = was }()
	synctest.Test(t, func(t *testing.T) {
		c, p := sealedPair(t, "http://far.example.com")
		farKey := newAsker(t)
		p.Key, p.Public = store.Public(farKey), true
		ln := &pipes{conns: make(chan net.Conn), done: make(chan struct{})}
		publicTransport = func(bound time.Duration) *http.Transport {
			tr := was(bound)
			tr.DialContext = func(context.Context, string, string) (net.Conn, error) {
				client, server := net.Pipe()
				ln.conns <- server
				return client, nil
			}
			return tr
		}
		srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			desc, err := described(r)
			if err != nil {
				t.Error(err)
			}
			time.Sleep(held)
			writeSigned(w, farKey, desc, http.StatusOK, []byte("sealed"))
		})}
		go func() { _ = srv.Serve(ln) }()
		defer srv.Close()
		start := time.Now()
		page, err := c.Pull(context.Background(), p, 0, 55*time.Second)
		if err != nil || string(page.Body) != "sealed" {
			t.Fatalf("the held pull = %q, %v; want what the far yard signed", page.Body, err)
		}
		if took := time.Since(start); took < held {
			t.Fatalf("the pull took %s, want the %s it was held", took, held)
		}
	})
}
