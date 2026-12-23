package cli

import (
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"yardr.dev/yardr/internal/standin"
	"yardr.dev/yardr/internal/store"
)

// lookupYard asks the edge for the record of the yard at address, as a
// stranger who has the address does: the status, and for a record its links by
// their relation.
func lookupYard(t *testing.T, srv *httptest.Server, address string) (int, map[string]string) {
	t.Helper()
	resp, err := srv.Client().Get(srv.URL + "/.well-known/webfinger?resource=" + url.QueryEscape(address))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return resp.StatusCode, nil
	}
	var record struct {
		Subject string
		Links   []struct{ Rel, Href string }
	}
	if err := json.NewDecoder(resp.Body).Decode(&record); err != nil {
		t.Fatal(err)
	}
	if record.Subject != address {
		t.Errorf("the record is of %q, want %q", record.Subject, address)
	}
	links := map[string]string{}
	for _, l := range record.Links {
		links[l.Rel] = l.Href
	}
	return resp.StatusCode, links
}

// yardr edge findable on sends the yard's enrolment again with findable, so
// the edge answers a lookup of the yard's address with its peer URL and the
// keys yardr peer key prints, and off has the edge answer it as an address
// that names no yard, each in one call with no code, and nothing else of the
// connection changed. A yard that is not connected, and an edge that answers a
// code, another name or a 503, leave the setting as it was, and say what to do.
func TestEdgeFindable(t *testing.T) {
	t.Parallel()
	st, edge, srv := edgeYard(t)
	nothing := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		t.Errorf("a yard that is not connected made a request to %s", r.URL)
		return nil, errors.New("no network in this test")
	})}
	for _, word := range []string{"on", "off"} {
		_, _, err := edgeAs(t, st, nothing, "jo", "edge", "findable", word)
		if err == nil || !strings.Contains(err.Error(), "not connected to an edge") || !strings.Contains(err.Error(), "run yardr edge connect <url> first") {
			t.Errorf("edge findable %s on a yard that is not connected = %v", word, err)
		}
	}
	if _, _, err := edgeAs(t, st, nothing, "jo", "edge", "findable", "maybe"); err == nil || !strings.Contains(err.Error(), `findable is on or off, not "maybe"`) {
		t.Errorf("edge findable maybe = %v", err)
	}
	if all := settingsOf(t, st); all[store.EdgeSetting] != "" {
		t.Errorf("the edge setting of a yard that is not connected = %q", all[store.EdgeSetting])
	}

	mustEdge(t, st, srv.Client(), "edge", "connect", srv.URL)
	address := srv.URL + "/mckean/mckean"
	// The keys as yardr peer key prints them: the signing key alone on its
	// line, then "encryption: <key>".
	printed := strings.Fields(mustAs(t, st, "jo", "peer", "key"))
	record := map[string]string{
		"https://yardr.dev/peers/endpoint":       srv.URL + "/peers/mckean/mckean",
		"https://yardr.dev/peers/signing-key":    "data:," + printed[0],
		"https://yardr.dev/peers/encryption-key": "data:," + printed[2],
	}
	connected, hook := edgeSetting(t, st), settingsOf(t, st)[store.HookPublicURLSetting]
	if status, _ := lookupYard(t, srv, address); status != http.StatusNotFound {
		t.Errorf("a yard that just connected is looked up: %d, want 404", status)
	}

	calls := len(edge.State().Enrols)
	out, _ := mustEdge(t, st, srv.Client(), "edge", "findable", "on")
	edgeLines(t, out, "findable: "+address, "Anyone who has this address can read this yard's peer URL and public keys.")
	status, links := lookupYard(t, srv, address)
	if status != http.StatusOK || !maps.Equal(links, record) {
		t.Errorf("the lookup of a findable yard = %d %v, want %v", status, links, record)
	}
	want := connected
	want.Findable = true
	if got := edgeSetting(t, st); got != want || settingsOf(t, st)[store.HookPublicURLSetting] != hook {
		t.Errorf("turned on, the edge setting = %+v and hook_public_url %q, want %+v and %q", got, settingsOf(t, st)[store.HookPublicURLSetting], want, hook)
	}
	if n := len(edge.State().Enrols); n != calls+1 {
		t.Errorf("turning findable on made %d calls, want one", n-calls)
	}

	// Each of these leaves the setting as it was: the yard does not say it is
	// no longer findable until the edge has answered as for this yard.
	for _, tc := range []struct {
		name   string
		behave func(*standin.EdgeBehaviour)
		says   []string
	}{
		{"a code", func(b *standin.EdgeBehaviour) { b.ApproveAfter = 1 << 20 },
			[]string{"the edge no longer knows this yard", "Nothing was written", "yardr edge disconnect", "yardr edge connect " + srv.URL}},
		{"another name", func(b *standin.EdgeBehaviour) { b.Name = "other" },
			[]string{`answered for "mckean/other"`, `names "mckean/mckean"`, "nothing was written", "yardr edge disconnect", "yardr edge connect " + srv.URL}},
		{"another account", func(b *standin.EdgeBehaviour) { b.Handle = "other" },
			[]string{`answered for "other/mckean"`, "nothing was written"}},
		{"a 503", func(b *standin.EdgeBehaviour) { b.Refuse = http.StatusServiceUnavailable },
			[]string{"(503)", "nothing was written", "ask again with yardr edge findable off"}},
	} {
		before := settingsOf(t, st)[store.EdgeSetting]
		edge.Behave(tc.behave)
		_, _, err := edgeAs(t, st, srv.Client(), "jo", "edge", "findable", "off")
		for _, want := range tc.says {
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("%s: edge findable off = %v, want it to say %q", tc.name, err, want)
			}
		}
		if got := settingsOf(t, st)[store.EdgeSetting]; got != before {
			t.Errorf("%s: the edge setting = %q, want it left as %q", tc.name, got, before)
		}
		edge.Behave(func(b *standin.EdgeBehaviour) { b.ApproveAfter, b.Handle, b.Name, b.Refuse = 1, "mckean", "mckean", 0 })
	}

	out, _ = mustEdge(t, st, srv.Client(), "edge", "findable", "off")
	edgeLines(t, out, "not findable: the edge answers no lookup of "+address)
	if status, _ := lookupYard(t, srv, address); status != http.StatusNotFound {
		t.Errorf("the lookup after findable off = %d, want 404", status)
	}
	if got := edgeSetting(t, st); got != connected || settingsOf(t, st)[store.HookPublicURLSetting] != hook {
		t.Errorf("turned off, the edge setting = %+v, want %+v", got, connected)
	}

	// With --json the view carries the state, and the address while it is
	// findable.
	for word, want := range map[string]string{"on": address, "off": ""} {
		out, _ = mustEdge(t, st, srv.Client(), "edge", "findable", word, "--json")
		var view edgeView
		if err := json.Unmarshal([]byte(out), &view); err != nil || view.Findable != (word == "on") || view.Address != want {
			t.Errorf("edge findable %s --json = %+v, %v; want the address %q", word, view, err, want)
		}
	}

	// A disconnect the edge refuses leaves its row, so the address of a yard
	// that was findable is still looked up, and the command says so and how to
	// stop it. Connecting again enrols the yard not findable, which replaces
	// what the row holds.
	mustEdge(t, st, srv.Client(), "edge", "findable", "on")
	edge.Behave(func(b *standin.EdgeBehaviour) { b.DisconnectStatus = http.StatusForbidden })
	_, errs := mustEdge(t, st, srv.Client(), "edge", "disconnect")
	warned := "This yard was findable: while that row stands, " + address + " is still answered with its peer URL and public keys. To stop that, run yardr edge connect " + srv.URL + ", which connects it not findable, then yardr edge disconnect again if you want to leave.\n"
	if !strings.Contains(errs, warned) {
		t.Errorf("a refused disconnect of a findable yard lacks %q on stderr:\n%s", warned, errs)
	}
	if status, _ := lookupYard(t, srv, address); status != http.StatusOK {
		t.Errorf("the lookup after a refused disconnect = %d, want 200", status)
	}
	mustEdge(t, st, srv.Client(), "edge", "connect", srv.URL)
	if status, _ := lookupYard(t, srv, address); status != http.StatusNotFound {
		t.Errorf("the lookup after connecting again = %d, want 404", status)
	}

	// A disconnect the edge takes drops the row, so it says nothing of that.
	edge.Behave(func(b *standin.EdgeBehaviour) { b.DisconnectStatus = 0 })
	mustEdge(t, st, srv.Client(), "edge", "findable", "on")
	out, errs = mustEdge(t, st, srv.Client(), "edge", "disconnect")
	if strings.Contains(out+errs, "findable") {
		t.Errorf("a disconnect the edge took speaks of being findable:\n%s%s", out, errs)
	}
}
