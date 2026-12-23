// Package webfinger looks a yard up by its address: one GET of the
// WebFinger record (RFC 7033) at the address's own host, which names where
// the yard is called and its two public keys. What it returns is what an
// invite holds, so a link by address is made as one by an invite is
// (docs/peers.md, "By address").
//
// The address may be a stranger's to choose (yards' link route looks the
// asker up), so the fetch is held to public addresses at the connection
// itself, by the guard a declared source's redirected file has
// (source.PublicTransport), and to a small answer in a short time.
package webfinger

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"yardr.dev/yardr/internal/source"
	"yardr.dev/yardr/internal/store"
)

const (
	// lookupTime bounds a whole lookup: resolving, the request and its body.
	lookupTime = 5 * time.Second
	// maxRecord bounds the record read: an address, a URL and two keys.
	maxRecord = 32 << 10
	// maxAddress bounds an address, which a stranger's ask puts in an event
	// a crew member reads.
	maxAddress = 256

	recordPath = "/.well-known/webfinger"
	// relation starts the rel of each link a yard's record holds.
	relation = "https://yardr.dev/peers/"
	// keyData starts a key's href: the key as text, as yardr peer key prints it.
	keyData = "data:,"
)

// publicTransport and publicHost are the guard on where a lookup connects. A
// test puts a listener of its own behind them, since none has a public
// address.
var (
	publicTransport = source.PublicTransport
	publicHost      = source.PublicHost
)

// Client looks yards up.
type Client struct {
	// Edge is the URL of the edge this yard is connected to, "" for none.
	// Where it is plain http it is a stand-in on this machine
	// (store.CheckEdgeURL), and the addresses under it are looked up there,
	// over the loopback alone. An https edge changes nothing.
	Edge string
}

// Address is a yard's address, held to what a lookup takes.
type Address struct {
	URL  string // as it is asked for, and as the record must name it
	Host string // the host asked, in lower case, with a stand-in's port
	// Name is what the yard is called there: the last segment of the path, or
	// the host of an address without one.
	Name string
	// standin says the address is under this machine's stand-in edge.
	standin bool
}

// Parse reads address, or says why it is none this yard looks up. It asks no
// network.
func (c Client) Parse(address string) (Address, error) {
	refuse := func(why string) (Address, error) {
		return Address{}, fmt.Errorf("address %q: %s", clip(address), why)
	}
	if len(address) > maxAddress {
		return refuse(fmt.Sprintf("it is longer than %d characters", maxAddress))
	}
	// The mark alone is no query to url.Parse, and would be asked for.
	if strings.ContainsAny(address, "?#") {
		return refuse("it has a query or a fragment, and a yard's address is an https URL without one")
	}
	a := Address{standin: c.standsIn(address)}
	if a.standin {
		clean, err := store.CleanURL(address)
		if err != nil {
			return Address{}, err
		}
		a.URL = clean
	} else {
		clean, err := publicURL(address)
		if err != nil {
			return Address{}, err
		}
		a.URL = clean
	}
	u, err := url.Parse(a.URL)
	if err != nil {
		return refuse("it is no URL")
	}
	a.Host, a.Name = u.Host, u.Hostname()
	if i := strings.LastIndexByte(u.EscapedPath(), '/'); i >= 0 {
		a.Name = u.EscapedPath()[i+1:]
	}
	if !store.ValidName(a.Name) {
		return refuse(fmt.Sprintf("its last part, %q, is no yard's name", clip(a.Name)))
	}
	return a, nil
}

// standsIn reports whether raw is under the edge this yard is connected to and
// that edge is a stand-in on this machine, over plain http.
func (c Client) standsIn(raw string) bool {
	return strings.HasPrefix(c.Edge, "http://") && strings.HasPrefix(raw, c.Edge+"/")
}

// hostName is a host name of two labels or more in its ASCII form. The last
// label starts with a letter, as every top-level domain does and no part of an
// IP address, in any of the ways one is written, ends a name.
var hostName = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]*[a-z0-9])?\.)+[a-z]([a-z0-9-]*[a-z0-9])?$`)

// inside are the names that stand for a machine or a network of one's own.
var inside = []string{"local", "localhost", "internal", "home.arpa"}

// publicURL is raw as a lookup and the endpoint a record names are held to: an
// https URL on port 443 of a host name anyone may resolve. The host is put in
// lower case and the port left out.
func publicURL(raw string) (string, error) {
	refuse := func(why string) (string, error) { return "", fmt.Errorf("%q: %s", clip(raw), why) }
	clean, err := store.CleanURL(raw)
	if err != nil {
		return "", err
	}
	u, err := url.Parse(clean)
	switch {
	case err != nil:
		return refuse("it is no URL")
	case u.Scheme != "https":
		return refuse("it is not https")
	case u.Port() != "" && u.Port() != "443" || strings.HasSuffix(u.Host, ":"):
		return refuse("it names a port, and a yard found by its address answers on 443")
	}
	host := strings.ToLower(u.Hostname())
	if !hostName.MatchString(host) {
		return refuse("its host is no host name of two parts or more, such as my.yardr.dev, in ASCII")
	}
	for _, name := range inside {
		if host == name || strings.HasSuffix(host, "."+name) {
			return refuse("its host is a name for one network's own machines")
		}
	}
	u.Host = host
	return u.String(), nil
}

// Lookup is the invite of the yard at address: its name there, its two keys
// and where it is called. The record must be of the address itself, and the
// endpoint is held to the rules the address is, with every address its host
// resolves to a public one, so the invite is marked store.Invite.Public. One
// looked up at a stand-in edge is not, and its endpoint is under that edge.
func (c Client) Lookup(ctx context.Context, address string) (store.Invite, error) {
	a, err := c.Parse(address)
	if err != nil {
		return store.Invite{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, lookupTime)
	defer cancel()
	inv, err := c.lookup(ctx, a)
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			err = fmt.Errorf("nothing within %s", lookupTime)
		}
		return store.Invite{}, fmt.Errorf("looking up %s: %w", a.URL, err)
	}
	return inv, nil
}

func (c Client) lookup(ctx context.Context, a Address) (store.Invite, error) {
	origin, transport := "https://"+a.Host, publicTransport(lookupTime)
	if a.standin {
		origin, transport = c.Edge, source.LoopbackTransport(lookupTime)
	} else if err := publicHost(ctx, a.Host); err != nil {
		return store.Invite{}, err
	}
	transport.MaxResponseHeaderBytes = maxRecord
	rec, err := fetch(ctx, transport, origin+recordPath+"?resource="+url.QueryEscape(a.URL))
	if err != nil {
		return store.Invite{}, err
	}
	if rec.Subject != a.URL {
		return store.Invite{}, fmt.Errorf("the record there is of %q, not of this address", clip(rec.Subject))
	}
	links, err := rec.links()
	if err != nil {
		return store.Invite{}, err
	}
	inv := store.Invite{Name: a.Name, Public: !a.standin}
	if inv.Key, err = keyOf(links, "signing-key"); err != nil {
		return store.Invite{}, err
	}
	if _, err := store.ParsePublic(inv.Key); err != nil {
		return store.Invite{}, fmt.Errorf("its signing key: %w", err)
	}
	if inv.Enc, err = keyOf(links, "encryption-key"); err != nil {
		return store.Invite{}, err
	}
	if _, err := store.ParseEncPublic(inv.Enc); err != nil {
		return store.Invite{}, fmt.Errorf("its encryption key: %w", err)
	}
	if inv.URL, err = c.endpoint(ctx, links["endpoint"], a.standin); err != nil {
		return store.Invite{}, fmt.Errorf("where it says it is called: %w", err)
	}
	return inv, nil
}

// endpoint is the URL a record says its yard is called at, as this yard will
// keep it.
func (c Client) endpoint(ctx context.Context, href string, standin bool) (string, error) {
	if href == "" {
		return "", errors.New("the record names no endpoint")
	}
	if strings.ContainsAny(href, "?#") {
		return "", fmt.Errorf("%q has a query or a fragment", clip(href))
	}
	if standin {
		clean, err := store.CleanURL(href)
		if err == nil && !c.standsIn(clean) {
			err = fmt.Errorf("%q is not under the stand-in edge %s", clip(href), c.Edge)
		}
		return clean, err
	}
	clean, err := publicURL(href)
	if err != nil {
		return "", err
	}
	u, err := url.Parse(clean)
	if err != nil {
		return "", err
	}
	return clean, publicHost(ctx, u.Host)
}

// record is what is read of a WebFinger answer.
type record struct {
	Subject string `json:"subject"`
	Links   []struct {
		Rel  string `json:"rel"`
		Href string `json:"href"`
	} `json:"links"`
}

// links are the hrefs of a yard's own relations, by the last word of each. A
// record that has one twice does not say which holds, and is refused.
func (r record) links() (map[string]string, error) {
	out := map[string]string{}
	for _, l := range r.Links {
		rel, ok := strings.CutPrefix(l.Rel, relation)
		if !ok {
			continue
		}
		if _, twice := out[rel]; twice {
			return nil, fmt.Errorf("the record has two links %s", clip(rel))
		}
		out[rel] = l.Href
	}
	return out, nil
}

func keyOf(links map[string]string, rel string) (string, error) {
	key, ok := strings.CutPrefix(links[rel], keyData)
	if !ok {
		return "", fmt.Errorf("the record has no %s", strings.ReplaceAll(rel, "-", " "))
	}
	return key, nil
}

// fetch reads one record. A redirect is an answer like any other that is no
// record: it is not followed, since where it leads is not the address.
func fetch(ctx context.Context, transport http.RoundTripper, from string) (*record, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, from, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/jrd+json, application/json")
	client := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		// Without the URL, which the caller names shorter.
		var failed *url.Error
		if errors.As(err, &failed) {
			err = failed.Err
		}
		return nil, err
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return nil, errors.New("no yard that can be found is at that address (404): its operator turns that on with yardr edge findable on")
	case resp.StatusCode >= 300 && resp.StatusCode < 400:
		return nil, fmt.Errorf("it answered with a redirect (%d), which is not followed", resp.StatusCode)
	case resp.StatusCode != http.StatusOK:
		return nil, fmt.Errorf("it answered %d", resp.StatusCode)
	}
	if kind, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type")); kind != "application/jrd+json" && kind != "application/json" {
		return nil, fmt.Errorf("it answered %q, which is no WebFinger record", clip(kind))
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxRecord+1))
	if err != nil {
		return nil, err
	}
	if len(body) > maxRecord {
		return nil, fmt.Errorf("its record is larger than %d bytes", maxRecord)
	}
	var rec record
	if err := json.Unmarshal(body, &rec); err != nil {
		return nil, errors.New("its answer is no WebFinger record")
	}
	return &rec, nil
}

// clip keeps text a stranger wrote short in an error.
func clip(s string) string {
	if len(s) > 80 {
		return s[:80] + "..."
	}
	return s
}
