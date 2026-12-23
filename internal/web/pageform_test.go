package web_test

import (
	"context"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"yardr.dev/yardr/internal/store"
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
		"Sending is not built yet", `href="` + v2 + `" hx-boost="false">Back to the page</a>`,
	} {
		if !strings.Contains(screen.body, want) {
			t.Errorf("the confirm screen lacks %q", want)
		}
	}
	for _, no := range []string{"<b>a box", "a newer one", "cannot be sent", "<form"} {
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
		if body := ada.get(v2 + "/send?" + c.query).body; !strings.Contains(body, "This form cannot be sent: ") || strings.Contains(body, "Sending is not built yet") || strings.Contains(body, "<b>") {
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
