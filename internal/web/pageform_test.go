package web_test

import (
	"context"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"yardr.dev/yardr/docs"
	"yardr.dev/yardr/internal/pack"
	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/storetest"
	"yardr.dev/yardr/internal/web"
)

// directives are a policy's, by name.
func directives(csp string) map[string]string {
	out := map[string]string{}
	for _, d := range strings.Split(csp, ";") {
		name, vals, _ := strings.Cut(strings.TrimSpace(d), " ")
		out[name] = vals
	}
	return out
}

// A published page's form, from the page to the confirm screen: who is shown
// the page and under which policy, the step that brings the browser's cookie
// back, and what the screen lists, refuses and says of an older version.
func TestPageFormReachesTheConfirmScreen(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	pf := newPagesFixture(t)
	st := pf.st
	must(t, func() error { _, err := st.AddUser(ctx, "op", "op"); return err }())
	must(t, st.SetSetting(ctx, store.OperatorSetting, "op", "op"))
	for _, u := range []string{"ada", "bob"} {
		must(t, func() error { _, err := st.AddUser(ctx, u, "op"); return err }())
	}
	must(t, st.PutDepot(ctx, store.Depot{Name: "webapp", Base: "origin/main"}, "op"))
	viewFor := func(user string) *fixture {
		t.Helper()
		return (&fixture{t: t, client: testClient(t), st: st, home: pf.home}).as(t, user)
	}
	ada, bob := viewFor("ada"), viewFor("bob")

	put := func(text string) store.BlobFile {
		t.Helper()
		r, err := st.PutBlob(ctx, []byte(text))
		must(t, err)
		return store.BlobFile{Hash: r.Hash}
	}
	named := func(f store.BlobFile, name string) store.BlobFile { f.Name = name; return f }
	const formV1 = "<!doctype html><title>Request a box</title><form><input name=title><button>Send</button></form>"
	const formV2 = "<!doctype html><title>Request a box, again</title><form><input name=title><button>Send</button></form>"
	first, second := named(put(formV1), "form.html"), named(put(formV2), "form.html")
	other := named(put("<!doctype html><title>Terms</title><form><button>Send</button></form>"), "terms.html")
	csv := named(put("month,total\nnov,42\n"), "numbers.csv")
	page, err := st.PublishPage(ctx, store.NewPage{Title: "Request a <box>", For: "ada", Files: []store.BlobFile{first}}, "ada")
	must(t, err)
	id := page.Bead.ID
	_, err = st.PublishPage(ctx, store.NewPage{ID: id, Files: []store.BlobFile{csv, second, other}}, "ada")
	must(t, err)
	work, err := st.CreateBead(ctx, store.NewBead{Title: "work bead", Type: "task", For: "ada"}, "ada")
	must(t, err)
	v1, v2 := "/pages/"+id+"/v/1", "/pages/"+id+"/v/2"

	// Each version's first page, under a policy that is the page policy but for
	// the two directives a form needs. The same bytes everywhere else keep it.
	for path, want := range map[string]string{v1: formV1, v2: formV2} {
		r := ada.get(path)
		if r.status != http.StatusOK || r.body != want || r.header.Get("Cache-Control") != "no-cache" {
			t.Errorf("GET %s = %d %q, Cache-Control %q", path, r.status, r.body, r.header.Get("Cache-Control"))
		}
		csp := r.header.Get("Content-Security-Policy")
		got := directives(csp)
		if got["sandbox"] != "allow-forms allow-top-navigation-by-user-activation" || got["form-action"] != "'self'" {
			t.Errorf("GET %s: sandbox %q, form-action %q", path, got["sandbox"], got["form-action"])
		}
		assertPagePolicy(t, strings.Replace(strings.Replace(csp, "allow-forms ", "", 1), "form-action 'self'", "form-action 'none'", 1))
	}
	assertPagePolicy(t, ada.get("/blobs/"+second.Hash+"/form.html").header.Get("Content-Security-Policy"))
	for _, inert := range []bool{true, false} {
		rec := httptest.NewRecorder()
		web.KeptPageHandler(st, pf.home, nil)(rec, httptest.NewRequest(http.MethodGet, "/", nil), id, "", inert)
		if got := directives(rec.Header().Get("Content-Security-Policy")); rec.Code != http.StatusOK || got["form-action"] != "'none'" || strings.Contains(got["sandbox"], "allow-forms") {
			t.Errorf("the page's own address (inert %v) = %d, sandbox %q, form-action %q", inert, rec.Code, got["sandbox"], got["form-action"])
		}
	}

	// Open leads there from the current version's first page and nowhere else.
	viewer := ada.get("/pages/" + id).body
	for _, want := range []string{
		`<a class="wv-btn wv-btn--primary" href="` + v2 + `" hx-boost="false">Open</a>`,
		`<a class="wv-btn wv-btn--primary" href="/blobs/` + other.Hash + `/terms.html" hx-boost="false">Open</a>`,
		`:8789/blobs/` + second.Hash + `/form.html`,
		`<a href="/blobs/` + first.Hash + `/form.html" hx-boost="false">form.html</a>`,
	} {
		if !strings.Contains(viewer, want) {
			t.Errorf("/pages/<id> lacks %q", want)
		}
	}
	if n := strings.Count(viewer, "/v/"); n != 1 {
		t.Errorf("/pages/<id> links %d addresses of a version, want the current one's Open alone", n)
	}

	// Who may not read the page, and what is no version of one, is a 404 on
	// the page's address and on the confirm screen alike.
	for _, tail := range []string{"", "/send", "/send?title=a"} {
		for _, r := range []struct {
			who  string
			f    *fixture
			path string
		}{
			{"bob", bob, v1}, {"a visitor", bob.bare(), v1}, {"ada without her cookie", ada.bare(), v1},
			{"ada", ada, "/pages/yd-nope/v/1"}, {"ada", ada, "/pages/" + work.ID + "/v/1"},
			{"ada", ada, "/pages/" + id + "/v/0"}, {"ada", ada, "/pages/" + id + "/v/01"},
			{"ada", ada, "/pages/" + id + "/v/+1"}, {"ada", ada, "/pages/" + id + "/v/3"}, {"ada", ada, "/pages/" + id + "/v/one"},
		} {
			if got := r.f.get(r.path + tail); got.status != http.StatusNotFound || strings.Contains(got.body, "Request a") {
				t.Errorf("%s GET %s%s = %d: %.200s", r.who, r.path, tail, got.status, got.body)
			}
		}
	}

	// A submit is answered alike whoever sent it and whether or not there is
	// such a page: a page of the view, under the view's own policy, that moves
	// the browser on with the query as it came. A form with no named field
	// sends a lone "?".
	const query = "title=A+box&note=%22%3E%3Cscript%3E&team=blue%26green"
	for _, q := range []string{query, ""} {
		var answers []string
		for _, c := range []struct {
			f  *fixture
			id string
		}{{ada, id}, {ada.bare(), id}, {bob, id}, {bob.bare(), "yd-nope"}, {ada.bare(), work.ID}} {
			r := c.f.get("/pages/" + c.id + "/v/1?" + q)
			to := "0;url=/pages/" + c.id + "/v/1/send?" + q
			if r.status != http.StatusOK || !strings.Contains(html.UnescapeString(r.body), `<meta http-equiv="refresh" content="`+to+`">`) ||
				r.header.Get("Cache-Control") != "no-store" || strings.Contains(r.header.Get("Content-Security-Policy"), "sandbox") {
				t.Errorf("a submit to %s = %d, want a refresh to %q:\n%s", c.id, r.status, to, r.body)
			}
			answers = append(answers, strings.ReplaceAll(r.body, c.id, "ID"))
		}
		if len(slices.Compact(answers)) != 1 {
			t.Errorf("a submit is answered differently for different ids or readers: %q", answers)
		}
	}

	// The confirm screen: who sends what, every field in the order sent, a
	// repeated name once for each value, HTML as text and line breaks kept.
	sent := "yardr%3Afiles=request%40webapp&team=blue&why=The+old+one%0D%0Ais+gone%E2%80%AE&team=green&title=%3Cb%3Ea+box%3C%2Fb%3E&empty="
	want := []web.FormField{
		{Name: "yardr:files", Value: "request@webapp"}, {Name: "team", Value: "blue"}, {Name: "why", Value: "The old one\nis gone"},
		{Name: "team", Value: "green"}, {Name: "title", Value: "<b>a box</b>"}, {Name: "empty"},
	}
	var got web.PageForm
	ada.getJSON(v2+"/send?"+sent, &got)
	if got.As != "ada" || got.ID != id || got.Version != 2 || got.Current != 2 || got.Refused != "" || !slices.Equal(got.Fields, want) {
		t.Errorf("the confirm screen's JSON = %+v, want ada's, of version 2 of 2, with %+v", got, want)
	}
	screen := ada.get(v2 + "/send?" + sent)
	if csp := screen.header.Get("Content-Security-Policy"); screen.status != http.StatusOK || strings.Contains(csp, "sandbox") || !strings.Contains(csp, "default-src 'self'") {
		t.Errorf("the confirm screen = %d under %q, want the view's own policy", screen.status, csp)
	}
	for _, want := range []string{
		"The page “Request a &lt;box&gt;” (" + id + ", version 2) wants to send this as ada.",
		`<dt>team</dt><dd class="wv-text">blue</dd>`, `<dt>team</dt><dd class="wv-text">green</dd>`,
		"<dd class=\"wv-text\">The old one\nis gone</dd>", "&lt;b&gt;a box&lt;/b&gt;",
		`href="` + v2 + `" hx-boost="false">Back to the page</a>`,
	} {
		if !strings.Contains(screen.body, want) {
			t.Errorf("the confirm screen lacks %q", want)
		}
	}
	for _, no := range []string{"<b>a box", "a newer one", "cannot be sent"} {
		if strings.Contains(screen.body, no) {
			t.Errorf("the confirm screen holds %q", no)
		}
	}
	if body := ada.get(v1 + "/send?title=a").body; !strings.Contains(body, "This form is from version 1. The page has a newer one, version 2.") {
		t.Errorf("the confirm screen of an older version does not say so")
	}
	if body := ada.get(v2 + "/send?").body; !strings.Contains(body, "The form sent no field.") {
		t.Errorf("the confirm screen of a form without fields does not say so")
	}

	// In JWT mode the token says who the reader is, at every step.
	users := map[string]string{"ada@example.net": "ada", "bob@example.net": "bob"}
	keys := mustJWTTestKeys(t)
	jwks := newJWKStub(t, jwksDoc(t, rsaJWK("a", &keys.a.PublicKey)))
	setJWTUsers(t, st, users)
	srv, err := web.NewServer(st, pf.home, nil)
	must(t, err)
	must(t, srv.UseJWT(t.Context(), web.JWTConfig{Issuer: jwtTestIssuer, Audience: jwtTestAudience, JWKSURL: jwks.ts.URL, Users: users}))
	gated := httptest.NewServer(srv)
	defer shut(gated)
	as := func(user, path string) resp {
		t.Helper()
		return jwtGet(t, gated, path, web.DefaultJWTHeader, signRSA(t, keys.a, "a", jwtClaims(user+"@example.net")))
	}
	if r := as("ada", v2); r.status != http.StatusOK || r.body != formV2 || !strings.Contains(r.header.Get("Content-Security-Policy"), "form-action 'self'") {
		t.Errorf("GET %s in JWT mode = %d under %q", v2, r.status, r.header.Get("Content-Security-Policy"))
	}
	if r := as("ada", v2+"/send?title=a"); r.status != http.StatusOK || !strings.Contains(r.body, "wants to send this as ada.") {
		t.Errorf("the confirm screen in JWT mode = %d, and does not name the token's user", r.status)
	}
	for _, path := range []string{v2, v2 + "/send?title=a"} {
		if r := as("bob", path); r.status != http.StatusNotFound {
			t.Errorf("GET %s in JWT mode as one who may not read the page = %d, want 404", path, r.status)
		}
	}

	// What cannot be sent says why, and offers what came for reading.
	for _, c := range []struct {
		name, query, refused string
		fields               int
	}{
		{"8 KiB of query", "why=" + strings.Repeat("a", 8<<10-4), "", 1},
		{"a byte over", "why=" + strings.Repeat("a", 8<<10-3), "sent 8193 bytes", 0},
		{"50 fields", strings.Repeat("box=a&", 50), "", 50},
		{"51 values of one name", strings.Repeat("box=a&", 51), "sent 51 fields", 51},
		{"a name of 64", strings.Repeat("n", 64) + "=a", "", 1},
		{"a name of 65", strings.Repeat("n", 65) + "=a", "is not 1 to 64", 1},
		{"every letter a name may have", "a.B_9-z=a", "", 1},
		{"a name with a space", "a+b=a", `the field name "a b"`, 1},
		{"a name with a line break", "a%0Ab=a", "the field name", 1},
		{"a name with markup", "%3Cb%3E=a", `the field name "<b>"`, 1},
		{"a letter past z", "stra%C3%9Fe=a", "the field name", 1},
		{"no name", "=a", `the field name ""`, 1},
		{"another reserved name", "yardr%3Astage=a", `the field "yardr:stage"`, 1},
		{"the reserved name in capitals", "Yardr%3Afiles=a", "the field name", 1},
		{"yardr:files twice", "yardr%3Afiles=a%40b&yardr%3Afiles=a%40b", "the field yardr:files twice", 2},
		{"title twice", "title=a&team=b&title=a", "the field title twice", 3},
		{"an escape cut short", "why=100%", "does not read as a form's", 1},
	} {
		var d web.PageForm
		ada.getJSON(v2+"/send?"+c.query, &d)
		if len(d.Fields) != c.fields || (c.refused == "") != (d.Refused == "") || !strings.Contains(d.Refused, c.refused) {
			t.Errorf("%s: %d fields, refused %q, want %d and %q", c.name, len(d.Fields), d.Refused, c.fields, c.refused)
		}
		if c.refused == "" {
			continue
		}
		if body := ada.get(v2 + "/send?" + c.query).body; !strings.Contains(body, "This form cannot be sent: ") || strings.Contains(body, "<form") || strings.Contains(body, "<b>") {
			t.Errorf("%s: the confirm screen does not say it is refused:\n%.400s", c.name, body)
		}
	}
}

// postRoute is a route of the view that takes a write, as server.go names it.
var postRoute = regexp.MustCompile(`HandleFunc\("POST ([^"]+)"`)

// A form on a published page may name method="post" and any address of the
// view. The browser then sends it from the page's sandbox, with Origin null,
// and every route that takes a write refuses that: in JWT mode too, where the
// gateway vouches for the reader and no cookie of the view's is asked for. The
// routes are read out of the source, so that one added later is held to it.
func TestNoWriteFromAPagesForm(t *testing.T) {
	t.Parallel()
	src, err := os.ReadFile("server.go")
	must(t, err)
	routes := postRoute.FindAllSubmatch(src, -1)
	if len(routes) < 10 {
		t.Fatalf("%d POST routes read out of server.go, want every one", len(routes))
	}
	y := newApproveYard(t, true)
	jo := y.token("jo@example.net")
	acting, _ := talkFixture(t, "jo")
	for _, m := range routes {
		path := regexp.MustCompile(`\{[a-z]+\}`).ReplaceAllString(string(m[1]), "1")
		if r := y.post(path, jo, url.Values{"comment": {"a"}, "text": {"a"}}, "Origin", "null"); r.status != http.StatusForbidden || !strings.Contains(r.body, `the request's origin is "null"`) {
			t.Errorf("POST %s from a page's sandbox, in JWT mode = %d: %.200s", path, r.status, r.body)
		}
		// With --as the browser leaves the cookie off as well; the origin alone
		// is enough to refuse it.
		if r := acting.bare().postForm(path, url.Values{}, "Origin", "null"); r.status != http.StatusForbidden {
			t.Errorf("POST %s from a page's sandbox, with --as = %d", path, r.status)
		}
		cookie := acting.session.Name + "=" + acting.session.Value
		if r := acting.bare().postForm(path, url.Values{"csrf": {acting.csrf}}, "Origin", "null", "Cookie", cookie); r.status != http.StatusForbidden {
			t.Errorf("POST %s from a page's sandbox with both proofs = %d", path, r.status)
		}
	}
	// The page's own address takes no POST at all.
	if r := y.post("/pages/1/v/1", jo, url.Values{}, "Origin", "null"); r.status != http.StatusMethodNotAllowed {
		t.Errorf("POST of a version's address = %d, want 405", r.status)
	}
}

// pageFormYard is a yard whose depot webapp starts a request in triage, which
// people work, and anything else in new, which agents build: bob's beads on
// bob's login, hal's on the operator's. ada published version 1 of a shared
// page from the bead work, and every one of them has a view.
type pageFormYard struct {
	*pagesFixture
	page, work string
	views      map[string]*fixture
}

func newPageFormYard(t *testing.T, html []byte) *pageFormYard {
	t.Helper()
	ctx := context.Background()
	y := &pageFormYard{pagesFixture: newPagesFixture(t), views: map[string]*fixture{}}
	st := y.st
	for _, u := range []string{"op", "ada", "bob", "hal"} {
		must(t, func() error { _, err := st.AddUser(ctx, u, "op"); return err }())
	}
	must(t, st.SetSetting(ctx, store.OperatorSetting, "op", "op"))
	must(t, st.PutDepot(ctx, store.Depot{Name: "webapp", Base: "origin/main"}, "op"))
	for typ, text := range map[string]string{"request": "triage -> done\ndone terminal\n", "": "new -> done\ndone terminal\n"} {
		f, err := store.ParseFlow(text)
		must(t, err)
		f.Name = "flow" + typ
		must(t, func() error { _, err := st.PutFlow(ctx, *f, "op"); return err }())
		must(t, st.SetFlowPointer(ctx, "webapp", typ, f.Name, "op"))
	}
	must(t, st.PutGroup(ctx, store.Group{Name: "desk", Runner: "manual"}, "op"))
	must(t, st.PutGroup(ctx, store.Group{Name: "builders", Runner: "herdr", Config: map[string]any{"kind": "claude"}, Limit: 1}, "op"))
	must(t, st.PutGroup(ctx, store.Group{Name: "bob-builders", Runner: "herdr", Config: map[string]any{"kind": "claude", "login_for": "bob"}, Limit: 1}, "op"))
	for _, r := range []store.Route{
		{Stage: "triage", Group: "desk", Originator: ptr(store.OriginatorAny)},
		{Stage: "new", Group: "bob-builders", Originator: ptr("bob")},
		{Stage: "new", Group: "builders", Originator: ptr("hal")},
	} {
		must(t, func() error { _, err := st.AddRoute(ctx, r, "op"); return err }())
	}
	work, err := st.CreateBead(ctx, store.NewBead{Title: "make the form", Type: "task", For: "ada"}, "ada")
	must(t, err)
	blob, err := st.PutBlob(ctx, html)
	must(t, err)
	page, err := st.PublishPage(ctx, store.NewPage{Title: "Request a box", For: "ada", FromBead: work.ID,
		Files: []store.BlobFile{{Hash: blob.Hash, Name: "form.html"}}}, "ada")
	must(t, err)
	must(t, func() error { _, err := st.SharePage(ctx, page.Bead.ID, true, "ada"); return err }())
	y.page, y.work = page.Bead.ID, work.ID
	for _, u := range []string{"ada", "bob", "hal"} {
		y.views[u] = (&fixture{t: t, client: testClient(t), st: st, home: y.home}).as(t, u)
	}
	return y
}

func (y *pageFormYard) address() string { return "/pages/" + y.page + "/v/1/send" }

// sendForm is the confirm screen's form, by what Send on it posts.
var sendForm = regexp.MustCompile(`(?s)<form class="wv-ask__row" method="post" action="([^"]+)">.*?<input type="hidden" name="csrf" value="([^"]+)">.*?<input type="hidden" name="query" value="([^"]*)">`)

// send opens the confirm screen of query as user and presses Send on it.
func (y *pageFormYard) send(user, query string) resp {
	y.t.Helper()
	f := y.views[user]
	screen := f.get(y.address() + "?" + query)
	m := sendForm.FindStringSubmatch(screen.body)
	if m == nil {
		y.t.Fatalf("the confirm screen of %q has no Send:\n%s", query, screen.body)
	}
	return f.postForm(html.UnescapeString(m[1]), url.Values{"csrf": {m[2]}, "query": {html.UnescapeString(m[3])}},
		"Origin", f.ts.URL, "X-CSRF-Token", m[2])
}

// filed is the bead a Send answered with, which it leads to.
func (y *pageFormYard) filed(r resp) *store.Bead {
	y.t.Helper()
	id, ok := strings.CutPrefix(r.header.Get("Location"), "/beads/")
	if r.status != http.StatusSeeOther || !ok {
		y.t.Fatalf("Send = %d to %q, want 303 to the bead it filed:\n%s", r.status, r.header.Get("Location"), r.body)
	}
	b, err := y.st.GetBead(context.Background(), id)
	must(y.t, err)
	return b
}

// everything is how many beads the yard has and how many notes the page and
// the bead that published it have: what a refused Send leaves as it was.
func (y *pageFormYard) everything() [3]int {
	y.t.Helper()
	ctx := context.Background()
	beads, err := y.st.ListBeads(ctx, store.BeadFilter{All: true})
	must(y.t, err)
	page, err := y.st.Notes(ctx, y.page)
	must(y.t, err)
	work, err := y.st.Notes(ctx, y.work)
	must(y.t, err)
	return [3]int{len(beads), len(page), len(work)}
}

const plainForm = "<!doctype html><title>Request a box</title><form><input name=title><button>Send</button></form>"

// Send files what the confirm screen lists: a comment on the page by its
// reader, or a bead of the reader's in the first stage of its flow.
func TestPageFormSends(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	y := newPageFormYard(t, []byte(plainForm))
	const fields = "team=blue&why=The+old+one%0D%0Ais+gone&team=green&csrf=a%22b&empty="
	const text = "team: blue\nwhy: The old one\n  is gone\nteam: green\ncsrf: a\"b\nempty: "

	// Without yardr:files: a comment, and the publishing bead hears of it.
	if body := y.views["bob"].get(y.address() + "?" + fields).body; !strings.Contains(body, "It adds this to the page as a comment by bob.") {
		t.Error("the confirm screen does not say that Send comments on the page as bob")
	}
	before := y.everything()
	if r := y.send("bob", fields); r.status != http.StatusSeeOther || r.header.Get("Location") != "/pages/"+y.page {
		t.Fatalf("Send of a comment = %d to %q", r.status, r.header.Get("Location"))
	}
	if got, want := y.everything(), [3]int{before[0], before[1] + 1, before[2] + 1}; got != want {
		t.Errorf("beads, notes of the page and of its bead = %v after a comment, want %v", got, want)
	}
	notes, err := y.st.Notes(ctx, y.page)
	must(t, err)
	if n := notes[len(notes)-1]; n.Author != "bob" || n.Text != "Form sent from version 1:\n"+text {
		t.Errorf("the comment is by %s: %q", n.Author, n.Text)
	}
	notes, err = y.st.Notes(ctx, y.work)
	must(t, err)
	if n := notes[len(notes)-1]; n.Author != "bob" || n.Ref != y.page {
		t.Errorf("the publishing bead's note = %+v, want bob's, pointing at the page", n)
	}

	// With it: the member's bead, not the page's author's.
	b := y.filed(y.send("bob", "yardr%3Afiles=request%40webapp&"+fields))
	if b.Type != "request" || b.Depot == nil || *b.Depot != "webapp" || b.Stage != "triage" || b.Priority != store.DefaultPriority ||
		b.Originator != "bob" || b.CreatedBy == nil || *b.CreatedBy != "bob" || b.Title != "Request a box" {
		t.Errorf("the form filed %+v", b)
	}
	if want := "Sent by bob from the page “Request a box” (" + y.page + ", version 1): the fields below come from a form on that page.\n\nyardr:files: request@webapp\n" + text; b.Body != want {
		t.Errorf("its body is %q, want %q", b.Body, want)
	}
	meta := map[string]any{"form.team": "blue\ngreen", "form.why": "The old one\nis gone", "form.csrf": `a"b`, "form.empty": ""}
	if !reflect.DeepEqual(b.Metadata, meta) {
		t.Errorf("its metadata is %v, want %v", b.Metadata, meta)
	}
	// The title is the field title, as one line; a blank one is the page's.
	for title, want := range map[string]string{"+A%0Abox+": "A box", "++": "Request a box", strings.Repeat("a", 200): strings.Repeat("a", 160) + "…"} {
		if b := y.filed(y.send("bob", "yardr%3Afiles=request%40webapp&title="+title)); b.Title != want {
			t.Errorf("a form titled %q filed %q, want %q", title, b.Title, want)
		}
	}
}

// The confirm screen says what Send files, where that starts and whose login
// builds it there: the one a route's first group declares, the operator's for a
// subsidy route, and none for a stage that people work or no route takes. A
// role the flow names for the stage goes before the routes, as in dispatch.
func TestPageFormSaysWhoBuilds(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	y := newPageFormYard(t, []byte(plainForm))
	f, err := store.ParseFlow("new -> done\ndone terminal\n")
	must(t, err)
	f.Name, f.Roles = "seated", map[string]store.StageRole{"new": {Role: "desk"}}
	must(t, func() error { _, err := y.st.PutFlow(ctx, *f, "op"); return err }())
	must(t, y.st.SetFlowPointer(ctx, "webapp", "seated", "seated", "op"))
	for _, c := range []struct{ user, typ, stage, login string }{
		{"bob", "task", "new", "bob"},
		{"hal", "task", "new", "op"},
		{"ada", "task", "new", ""},
		{"bob", "request", "triage", ""},
		{"bob", "seated", "new", ""},
	} {
		query := "?yardr%3Afiles=" + c.typ + "%40webapp"
		var d web.PageForm
		y.views[c.user].getJSON(y.address()+query, &d)
		if want := (web.FormBead{Type: c.typ, Depot: "webapp", Stage: c.stage, Login: c.login}); d.Refused != "" || d.Files == nil || *d.Files != want {
			t.Errorf("%s's %s: files %+v, refused %q, want %+v", c.user, c.typ, d.Files, d.Refused, want)
		}
		body := y.views[c.user].get(y.address() + query).body
		says := "It files a bead of type " + c.typ + " in webapp, as " + c.user + "'s work. The bead starts in the stage " + c.stage + "."
		if c.login != "" {
			says += " An agent there works on it with " + c.login + "'s login."
		}
		if !strings.Contains(body, says+"</p>") {
			t.Errorf("%s's %s: the confirm screen lacks %q", c.user, c.typ, says)
		}
	}
}

// What cannot be filed says why, on the screen and to a Send that comes all
// the same, and files nothing. A Send that is not the view's own is refused.
func TestPageFormSendRefused(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	y := newPageFormYard(t, []byte(plainForm))
	bob := y.views["bob"]
	before := y.everything()
	post := func(query string, headers ...string) resp {
		return bob.postForm(y.address(), url.Values{"query": {query}}, headers...)
	}
	for query, why := range map[string]string{
		"yardr:files=journal@webapp":                            "a bead of type journal is none",
		"yardr:files=memory@webapp":                             "a bead of type memory is none",
		"yardr:files=kept-page@webapp":                          "a bead of type kept-page is none",
		"yardr:files=question@webapp":                           "a bead of type question is none",
		"yardr:files=request@nowhere":                           "depot nowhere: not found",
		"yardr:files=request":                                   "names a type and a depot",
		"yardr:files=@webapp":                                   "names a type and a depot",
		"yardr:files=request@":                                  "names a type and a depot",
		"yardr:files=":                                          "names a type and a depot",
		"yardr:files=request@webapp&yardr:files=request@webapp": "the field yardr:files twice",
		"yardr:stage=new":                                       `the field "yardr:stage" is none the yard knows`,
		"why=" + strings.Repeat("a", 8<<10):                     "a form may send 8192",
	} {
		screen := bob.get(y.address() + "?" + query)
		sent := post(query, "Origin", bob.ts.URL)
		for at, r := range map[string]resp{"the confirm screen": screen, "Send": sent} {
			if body := html.UnescapeString(r.body); r.status != http.StatusOK || !strings.Contains(body, "This form cannot be sent: ") || !strings.Contains(body, why) || strings.Contains(body, "<form") {
				t.Errorf("%.60s: %s = %d and does not say %q alone:\n%.600s", query, at, r.status, why, body)
			}
		}
	}
	// What only the store refuses, it refuses in its words.
	if r := post("yardr:files=Re+quest@webapp", "Origin", bob.ts.URL); r.status != http.StatusOK || !strings.Contains(r.body, "This form cannot be sent: bead type &#34;Re quest&#34;") || r.header.Get("HX-Push-Url") != "false" {
		t.Errorf("Send of a type that is no name = %d:\n%.600s", r.status, r.body)
	}

	const query = "yardr:files=request@webapp"
	for name, r := range map[string]resp{
		"from another origin": post(query, "Origin", "https://example.com"),
		"with no origin":      post(query),
		"with no CSRF value":  post(query, "Origin", bob.ts.URL, "X-CSRF-Token", "none"),
		"with no cookie":      bob.bare().postForm(y.address(), url.Values{"query": {query}, "csrf": {bob.csrf}}, "Origin", bob.ts.URL),
	} {
		if r.status != http.StatusForbidden {
			t.Errorf("Send %s = %d, want 403", name, r.status)
		}
	}
	_, err := y.st.SharePage(ctx, y.page, false, "ada")
	must(t, err)
	if r := post(query, "Origin", bob.ts.URL); r.status != http.StatusNotFound || strings.Contains(r.body, "Request a box") {
		t.Errorf("Send by one who may no longer read the page = %d, want 404", r.status)
	}
	if got := y.everything(); got != before {
		t.Errorf("beads, notes of the page and of its bead = %v after refusals, want %v", got, before)
	}
}

// The form docs/users.md shows its authors, dressed and published as the page
// says, files the bead the page says it does.
func TestPageFormOfTheDocs(t *testing.T) {
	t.Parallel()
	page, err := docs.FS.ReadFile("users.md")
	must(t, err)
	_, section, ok := strings.Cut(string(page), "\n### A form on a page\n")
	if !ok {
		t.Fatal("docs/users.md has no section A form on a page")
	}
	block := func(lang string) string {
		t.Helper()
		_, rest, _ := strings.Cut(section, "\n```"+lang+"\n")
		text, _, ok := strings.Cut(rest, "\n```\n")
		if !ok {
			t.Fatalf("the section has no %s block", lang)
		}
		return text
	}
	form, body := block("html"), block("text")
	frame, err := pack.FrameFor(context.Background(), storetest.Open(t, filepath.Join(t.TempDir(), "yard.db")), t.TempDir(), "", pack.FrameKindPage)
	must(t, err)
	dressed, err := pack.Dress(frame, []byte(form), "Request a box")
	must(t, err)
	y := newPageFormYard(t, dressed)
	if served := y.views["ada"].get("/pages/" + y.page + "/v/1"); !strings.Contains(served.body, form) {
		t.Fatalf("the page is served without the form as the docs have it:\n%s", served.body)
	}

	// The browser's part: each field by its name, in the order of the page.
	typed := map[string]string{"title": "A staging box for the demo", "why": "The old one is gone.\r\nIt is needed by Friday."}
	var query []string
	for _, m := range regexp.MustCompile(`<(?:input|select|textarea)[^>]* name="([^"]+)"(?: value="([^"]+)")?[^>]*>(?:<option>([^<]+))?`).FindAllStringSubmatch(form, -1) {
		query = append(query, url.QueryEscape(m[1])+"="+url.QueryEscape(typed[m[1]]+m[2]+m[3]))
	}
	b := y.filed(y.send("ada", strings.Join(query, "&")))
	if want := strings.ReplaceAll(body, "<id>", y.page); b.Body != want {
		t.Errorf("the bead reads\n%s\nand the docs say\n%s", b.Body, want)
	}
	meta := map[string]any{"form.title": typed["title"], "form.team": "blue", "form.why": "The old one is gone.\nIt is needed by Friday."}
	if b.Type != "request" || *b.Depot != "webapp" || b.Stage != "triage" || b.Originator != "ada" || b.Title != typed["title"] || !reflect.DeepEqual(b.Metadata, meta) {
		t.Errorf("the docs' form filed %+v", b)
	}
}
