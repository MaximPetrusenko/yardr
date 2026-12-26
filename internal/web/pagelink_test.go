package web_test

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	bolt "go.etcd.io/bbolt"

	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/web"
)

// linkPolicy lets the actor it names link no page, and asks the core for the
// rest.
type linkPolicy struct{ refuse string }

func (p linkPolicy) May(ctx context.Context, tx *bolt.Tx, actor string, act store.Action, obj store.Object) error {
	if act == store.ActLinkPage && actor == p.refuse {
		return errors.New(actor + " links no page")
	}
	return store.CorePolicy.May(ctx, tx, actor, act, obj)
}

// Behind a gateway the page's originator and an operator see its links, make
// one, whose address the answer shows once, and take one back; a member who
// only reads the page is shown none and changes none. The yard stands behind an
// edge with no edge running: the page has a link's host on its row already, so
// a new link's address is answered at once.
func TestPageLinksBehindTheGateway(t *testing.T) {
	t.Parallel()
	y := newApproveYard(t, true)
	ctx := context.Background()
	jo, sam := y.token("jo@example.net"), y.token("sam@example.net")
	_, key, err := ed25519.GenerateKey(nil)
	must(t, err)
	edge := store.Edge{URL: "https://edge.example.net", Key: store.Public(key), Handle: "jo", Name: "home"}
	must(t, y.st.SetSetting(ctx, store.EdgeSetting, edge.String(), "jo"))
	html, err := y.st.PutBlob(ctx, []byte("<!doctype html><title>Report</title><h1>Report</h1>"))
	must(t, err)
	files := []store.BlobFile{{Hash: html.Hash, Name: "report.html"}}
	publish := func(title, for_ string) string {
		t.Helper()
		p, err := y.st.PublishPage(ctx, store.NewPage{Title: title, For: for_, Files: files}, "jo")
		must(t, err)
		return p.Bead.ID
	}
	mine, theirs := publish("Sam's report", "sam"), publish("Jo's report", "jo")
	_, err = y.st.PublishPage(ctx, store.NewPage{ID: mine, Files: files}, "jo")
	must(t, err)
	_, err = y.st.SharePage(ctx, theirs, true, "jo")
	must(t, err)
	host := "s-1.preview.example.net"
	standing := map[string]*store.NewPageLink{}
	for _, id := range []string{mine, theirs} {
		l, err := y.st.LinkPage(ctx, id, 0, 7, "jo")
		must(t, err)
		standing[id] = l
		_, err = y.own.UpdatePreview(ctx, store.WatchApp(id), store.PreviewUpdate{LinkHost: &host})
		must(t, err)
	}
	links := func(id string) []string {
		t.Helper()
		all, err := y.st.PageLinks(ctx, id)
		must(t, err)
		var out []string
		for _, l := range all {
			out = append(out, l.ID)
		}
		return out
	}
	path := "/pages/" + mine
	form := func(version, days string) url.Values {
		return url.Values{"action": {"link"}, "version": {version}, "days": {days}}
	}

	// Its originator and an operator each make one, for the version and the days
	// asked.
	address := regexp.MustCompile(`href="(https://s-1\.preview\.example\.net/([A-Za-z0-9_-]{43}))" rel="noreferrer" hx-boost="false">([^<]*)</a>`)
	var tokens []string
	for _, c := range []struct {
		who, token    string
		version, days int
	}{{"sam", sam, 0, 7}, {"jo", jo, 1, 30}} {
		r := y.post(path, c.token, form(strconv.Itoa(c.version), strconv.Itoa(c.days)))
		found := address.FindStringSubmatch(r.body)
		if r.status != http.StatusOK || found == nil || found[1] != found[3] {
			t.Fatalf("%s makes a link = %d: %.600s", c.who, r.status, r.body)
		}
		if strings.Contains(r.body, "wv-live") || !strings.Contains(r.body, `<article class="wv-page" data-kind="bead" hx-history="false">`) ||
			!strings.Contains(r.body, "It is shown this once.") || r.header.Get("Cache-Control") != "no-store" {
			t.Errorf("%s's answer (Cache-Control %q) keeps what it shows once:\n%s", c.who, r.header.Get("Cache-Control"), r.body)
		}
		token := found[2]
		tokens = append(tokens, token)
		l, err := y.own.OpenPageLink(ctx, mine, token)
		if err != nil || l.Version != c.version || l.By != c.who {
			t.Fatalf("%s's link = %+v, %v, want version %d by them", c.who, l, err, c.version)
		}
		if ends := l.Expires.Local().Format("2 Jan 2006"); !strings.Contains(r.body, "ends "+ends) || !strings.Contains(r.body, "until "+ends+".") {
			t.Errorf("%s's answer does not say the day %s it ends:\n%s", c.who, ends, r.body)
		}
	}

	// The page then lists each link, by its id and never by its address, to
	// both, in HTML and in JSON.
	made := links(mine)
	if len(made) != 3 {
		t.Fatalf("links of the page = %v, want the first and the two made", made)
	}
	for who, token := range map[string]string{"sam": sam, "jo": jo} {
		body := y.surfaceBody(path, token)
		asJSON := y.getNoFollow(path, token, "Accept", "application/json").body
		var view web.PageViewer
		must(t, json.Unmarshal([]byte(asJSON), &view))
		if !view.MayLink || len(view.Links) != 3 {
			t.Errorf("%s's /pages/<id> in JSON = may_link %v, %+v", who, view.MayLink, view.Links)
		}
		for _, want := range append([]string{"version 1 alone · made by jo", "the current version · made by sam", "Make a link</button>",
			`value="1">version 1 alone`, `value="2">version 2 alone`, `name="days" value="7" min="1" max="30"`}, made...) {
			if !strings.Contains(body, want) {
				t.Errorf("%s's /pages/<id> lacks %q:\n%s", who, want, body)
			}
		}
		for _, token := range tokens {
			if strings.Contains(body, token) || strings.Contains(asJSON, token) {
				t.Errorf("%s's /pages/<id> holds a link's address", who)
			}
		}
	}

	// What is refused redraws the page with why, and makes and ends nothing.
	for _, c := range []struct {
		name string
		form url.Values
		want string
	}{
		{"no day", form("0", "0"), "stands for 1 to 30 days, not 0"},
		{"31 days", form("0", "31"), "stands for 1 to 30 days, not 31"},
		{"days that are no number", form("0", "a week"), "stands for 1 to 30 days, not &#34;a week&#34;"},
		{"a version that is not there", form("9", "7"), "has no version 9"},
		{"a version that is no number", form("last", "7"), "&#34;last&#34; is no version of the page"},
		{"an unknown action", url.Values{"action": {"share"}}, "no page write is named &#34;share&#34;"},
		{"unlink with no link", url.Values{"action": {"unlink"}}, "no link is named to take back"},
		{"unlink of no link", url.Values{"action": {"unlink"}, "link": {"nothing0"}}, "has no link nothing0 that stands"},
	} {
		r := y.post(path, sam, c.form)
		if r.status != http.StatusOK || !strings.Contains(r.body, c.want) || !strings.Contains(r.body, "Sam&#39;s report") {
			t.Errorf("%s = %d, want the page with %q:\n%.900s", c.name, r.status, c.want, r.body)
		}
		if now := links(mine); !slices.Equal(now, made) {
			t.Errorf("%s changed the links: %v, want %v", c.name, now, made)
		}
	}
	if r := y.post(path, sam, form("0", "7"), "Origin", "https://other.example.net"); r.status != http.StatusForbidden {
		t.Errorf("a link posted from another origin = %d", r.status)
	}
	if now := links(mine); !slices.Equal(now, made) {
		t.Errorf("another origin changed the links: %v, want %v", now, made)
	}

	// Take back ends the one link and lands on the page.
	if r := y.post(path, sam, url.Values{"action": {"unlink"}, "link": {made[1]}}); r.status != http.StatusSeeOther || r.header.Get("Location") != path {
		t.Errorf("Take back = %d (%q): %.400s", r.status, r.header.Get("Location"), r.body)
	}
	if now, want := links(mine), []string{made[0], made[2]}; !slices.Equal(now, want) {
		t.Errorf("links after Take back = %v, want %v", now, want)
	}

	// A member who reads a shared page that is not theirs is shown no link, and
	// changes none.
	other := "/pages/" + theirs
	body := y.surfaceBody(other, sam)
	asJSON := y.getNoFollow(other, sam, "Accept", "application/json").body
	for _, none := range []string{`id="links"`, "Take back", "Make a link", standing[theirs].ID} {
		if strings.Contains(body, none) {
			t.Errorf("a reader of a shared page is shown %q:\n%s", none, body)
		}
	}
	for _, none := range []string{`"may_link"`, `"links"`, standing[theirs].ID} {
		if strings.Contains(asJSON, none) {
			t.Errorf("a reader's JSON of a shared page holds %q: %s", none, asJSON)
		}
	}
	for _, f := range []url.Values{form("0", "7"), {"action": {"unlink"}, "link": {standing[theirs].ID}}} {
		if r := y.post(other, sam, f); r.status != http.StatusOK || !strings.Contains(r.body, "only the page&#39;s originator or an operator") {
			t.Errorf("a reader's %s = %d: %.400s", f.Get("action"), r.status, r.body)
		}
	}
	if now, want := links(theirs), []string{standing[theirs].ID}; !slices.Equal(now, want) {
		t.Errorf("a reader changed the links: %v, want %v", now, want)
	}

	// The view asks the yard's policy who links a page, so one that refuses its
	// originator hides the links from them and keeps them: the store takes a
	// link back for anyone who asks.
	y.own.SetPolicy(linkPolicy{refuse: "sam"})
	if body := y.surfaceBody(path, sam); strings.Contains(body, `id="links"`) {
		t.Errorf("an originator the policy refuses is shown the links:\n%s", body)
	}
	if r := y.post(path, sam, url.Values{"action": {"unlink"}, "link": {made[0]}}); r.status != http.StatusOK || !strings.Contains(r.body, "only the page&#39;s originator or an operator") {
		t.Errorf("Take back by an originator the policy refuses = %d: %.400s", r.status, r.body)
	}
	if now, want := links(mine), []string{made[0], made[2]}; !slices.Equal(now, want) {
		t.Errorf("an originator the policy refuses changed the links: %v, want %v", now, want)
	}
	y.own.SetPolicy(store.CorePolicy)

	// With no edge the page says so, and no link stands.
	must(t, y.st.SetSetting(ctx, store.EdgeSetting, "", "jo"))
	if r := y.post(path, sam, form("0", "7")); r.status != http.StatusOK || !strings.Contains(r.body, "this yard is connected to no edge") {
		t.Errorf("a link with no edge = %d: %.600s", r.status, r.body)
	}
	if now, want := links(mine), []string{made[0], made[2]}; !slices.Equal(now, want) {
		t.Errorf("links after a refused link = %v, want %v", now, want)
	}
}
