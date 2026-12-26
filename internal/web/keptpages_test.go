package web_test

import (
	"context"
	"crypto/ed25519"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"yardr.dev/yardr/internal/preview"
	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/web"
)

func TestKeptPagesWebBoundaryViewerAndSandbox(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	pf := newPagesFixture(t)
	st := pf.st
	must(t, func() error { _, err := st.AddUser(ctx, "op", "op"); return err }())
	must(t, st.SetSetting(ctx, store.OperatorSetting, "op", "op"))
	for _, u := range []string{"ada", "bob"} {
		must(t, func() error { _, err := st.AddUser(ctx, u, "op"); return err }())
	}

	// Views over the same store and home: anonymous (pf), ada (--as), bob (--as), op (--as).
	viewFor := func(user string) *fixture {
		t.Helper()
		f := &fixture{t: t, client: testClient(t), st: st, home: pf.home}
		return f.as(t, user)
	}
	ada := viewFor("ada")
	bob := viewFor("bob")
	op := viewFor("op")

	work, err := st.CreateBead(ctx, store.NewBead{Title: "work bead", Type: "task", For: "ada"}, "ada")
	must(t, err)
	otherWork, err := st.CreateBead(ctx, store.NewBead{Title: "other work", Type: "task", For: "bob"}, "bob")
	must(t, err)

	privHTML := []byte("<!doctype html><title>Private Report</title><h1>Private Report</h1>")
	privV2HTML := []byte("<!doctype html><title>Private Report v2</title><h1>Private Report v2</h1><script>document.title='ran'</script>")
	sharedHTML := []byte("<!doctype html><title>Shared Brief</title><h1>Shared Brief</h1>")
	dualHTML := []byte("<!doctype html><title>Dual Page</title><h1>Dual Page</h1>")
	pngBytes := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x02\x00\x00\x00\x90wS\xde")
	csvBytes := []byte("month,total\nnov,42\n")

	put := func(b []byte) *store.BlobRef {
		t.Helper()
		r, err := st.PutBlob(ctx, b)
		must(t, err)
		return r
	}
	privRef1 := put(privHTML)
	privRef2 := put(privV2HTML)
	sharedRef := put(sharedHTML)
	dualRef := put(dualHTML)
	imgRef := put(pngBytes)
	csvRef := put(csvBytes)

	// Attach dualRef to a generic work bead to verify ordinary note pages keep today's policies.
	workNote, err := st.AddNotedAs(ctx, otherWork.ID, "ordinary note page", "bob", "", store.BlobFile{Hash: dualRef.Hash, Name: "dual.html"})
	must(t, err)

	// A depot work bead of type "page" stays work: listed in /beads, absent from /pages, keeps run links.
	workPage, err := st.CreateBead(ctx, store.NewBead{Title: "Website pricing page", Type: "page", Stage: "backlog", For: "ada"}, "ada")
	must(t, err)
	_, err = st.AddNotedAs(ctx, workPage.ID, "mockup attached", "ada", "", store.BlobFile{Hash: dualRef.Hash, Name: "mock.html"})
	must(t, err)

	// Publish version 1 and version 2 of Ada's private page from work.
	priv1, err := st.PublishPage(ctx, store.NewPage{
		Title: "Private October numbers", For: "ada", FromBead: work.ID, Note: "first secret draft",
		Files: []store.BlobFile{{Hash: privRef1.Hash, Name: "report.html"}, {Hash: dualRef.Hash, Name: "dual.html"}},
	}, "ada")
	must(t, err)
	priv2, err := st.PublishPage(ctx, store.NewPage{
		ID: priv1.Bead.ID, FromBead: work.ID, Note: "second secret draft",
		Files: []store.BlobFile{
			{Hash: privRef2.Hash, Name: "report-v2.html"},
			{Hash: imgRef.Hash, Name: "chart.png"},
			{Hash: csvRef.Hash, Name: "numbers.csv"},
		},
	}, "ada")
	must(t, err)

	// Publish a shared page.
	shared, err := st.PublishPage(ctx, store.NewPage{
		Title: "Shared release note", For: "ada", Note: "public to yard",
		Files: []store.BlobFile{{Hash: sharedRef.Hash, Name: "release.html"}},
	}, "ada")
	must(t, err)
	_, err = st.SharePage(ctx, shared.Bead.ID, true, "ada")
	must(t, err)

	// 1. /pages list (HTML + JSON): anonymous sees none, bob sees only shared, ada and op see both.
	var anonList, bobList, adaList, opList web.PagesList
	pf.getJSON("/pages", &anonList)
	if len(anonList.Pages) != 0 {
		t.Errorf("anonymous /pages = %+v, want empty", anonList.Pages)
	}
	if body := pf.get("/pages").body; !strings.Contains(body, "Pages") || strings.Contains(body, "Private October numbers") || strings.Contains(body, "Shared release note") {
		t.Errorf("anonymous /pages HTML leaked pages: %s", body)
	}
	bob.getJSON("/pages", &bobList)
	if len(bobList.Pages) != 1 || bobList.Pages[0].ID != shared.Bead.ID {
		t.Errorf("bob /pages = %+v, want only shared", bobList.Pages)
	}
	ada.getJSON("/pages", &adaList)
	op.getJSON("/pages", &opList)
	if len(adaList.Pages) != 2 || len(opList.Pages) != 2 {
		t.Errorf("ada=%d op=%d /pages, want 2 each", len(adaList.Pages), len(opList.Pages))
	}
	// Run link is never offered on /pages list.
	if body := ada.get("/pages").body; strings.Contains(body, ":8789/") {
		t.Errorf("/pages list must not offer run links: %s", body)
	}

	// 2. /pages/<id> viewer: anonymous and bob get 404 for private, unknown id and work bead get 404.
	for _, r := range []resp{
		pf.get("/pages/" + priv1.Bead.ID),
		pf.get("/pages/" + shared.Bead.ID),
		bob.get("/pages/" + priv1.Bead.ID),
		ada.get("/pages/yd-nope"),
		ada.get("/pages/" + work.ID),
		ada.get("/pages/" + workPage.ID),
	} {
		if r.status != http.StatusNotFound {
			t.Errorf("expected 404, got %d: %.200s", r.status, r.body)
		}
		if strings.Contains(r.body, "Private October numbers") || strings.Contains(r.body, "first secret draft") {
			t.Errorf("404 leaked private page words: %s", r.body)
		}
	}
	// Bob sees shared page viewer; Ada sees private viewer with current files, inline image, inert open, run, download, versions, page_from link, comment box.
	if r := bob.get("/pages/" + shared.Bead.ID); r.status != 200 || !strings.Contains(r.body, "Shared release note") {
		t.Errorf("bob /pages/shared = %d", r.status)
	}
	viewerBody := ada.get("/pages/" + priv1.Bead.ID).body
	for _, want := range []string{
		"Private October numbers",
		`href="/beads/` + work.ID + `"`,
		`href="/blobs/` + privRef2.Hash + `/report-v2.html"`,
		`:8789/blobs/` + privRef2.Hash + `/report-v2.html`,
		`<img src="/blobs/` + imgRef.Hash + `/chart.png"`,
		`href="/blobs/` + csvRef.Hash + `/numbers.csv"`,
		">file · ",
		"first secret draft",
		"second secret draft",
		`name="comment"`,
	} {
		if !strings.Contains(viewerBody, want) {
			t.Errorf("viewer missing %q", want)
		}
	}
	var viewerJSON web.PageViewer
	ada.getJSON("/pages/"+priv1.Bead.ID, &viewerJSON)
	if viewerJSON.Version != 2 || len(viewerJSON.Versions) != 2 || viewerJSON.PageFrom != work.ID {
		t.Errorf("viewer JSON = %+v", viewerJSON)
	}
	if viewerJSON.Current == nil || len(viewerJSON.Current.Files) != 3 || viewerJSON.Current.Files[0].PageKind != "" {
		t.Errorf("document page JSON files = %+v, want empty page_kind", viewerJSON.Current)
	}
	// A document page says nothing of kinds and offers no presentation.
	documentJSON := ada.get("/pages/"+priv1.Bead.ID, "Accept", "application/json").body
	for where, got := range map[string]string{"HTML": viewerBody, "JSON": documentJSON} {
		for _, absent := range []string{"#s1", "present_url", ">Present<", "· deck"} {
			if strings.Contains(got, absent) {
				t.Errorf("a document page's %s holds %q", where, absent)
			}
		}
	}

	// Deck and board pages carry page_kind in /pages/<id> JSON; unknown/body-only do not.
	deckRef := put([]byte(`<!doctype html><head><meta name="yardr:kind" content="deck"><title>Deck</title></head><body></body>`))
	boardRef := put([]byte(`<!doctype html><head><meta name="yardr:kind" content="board"><title>Board</title></head><body></body>`))
	deckPub, err := st.PublishPage(ctx, store.NewPage{
		Title: "Q4 Deck", For: "ada", Note: "slides and board",
		Files: []store.BlobFile{
			{Hash: deckRef.Hash, Name: "deck.html"},
			{Hash: boardRef.Hash, Name: "board.html"},
		},
	}, "ada")
	must(t, err)
	var deckJSON web.PageViewer
	ada.getJSON("/pages/"+deckPub.Bead.ID, &deckJSON)
	if deckJSON.Current == nil || len(deckJSON.Current.Files) != 2 ||
		deckJSON.Current.Files[0].PageKind != "deck" || deckJSON.Current.Files[1].PageKind != "board" {
		t.Errorf("/pages/%s JSON files = %+v, want [deck, board]", deckPub.Bead.ID, deckJSON.Current)
	}
	// A deck says so beside its file and presents at its first slide, under
	// the view's own policy; a board is neither.
	present := "/blobs/" + deckRef.Hash + "/deck.html#s1"
	if deckJSON.Current != nil && len(deckJSON.Current.Files) == 2 &&
		(deckJSON.Current.Files[0].PresentURL != present || deckJSON.Current.Files[1].PresentURL != "") {
		t.Errorf("/pages/%s JSON present_url = %q and %q, want %q and none", deckPub.Bead.ID,
			deckJSON.Current.Files[0].PresentURL, deckJSON.Current.Files[1].PresentURL, present)
	}
	deckBody := ada.get("/pages/" + deckPub.Bead.ID).body
	for _, want := range []string{
		"HTML page · deck · ",
		`<a class="wv-btn" href="` + present + `" hx-boost="false">Present</a>`,
	} {
		if !strings.Contains(deckBody, want) {
			t.Errorf("a deck's page lacks %q", want)
		}
	}
	if n := strings.Count(deckBody, ">Present<"); n != 1 {
		t.Errorf("a deck and a board offer %d presentations, want the deck's alone", n)
	}

	// 3. Comment from viewer via POST /pages/<id>: stands on bead and writes comment pointer on work.
	if r := bob.postForm("/pages/"+priv1.Bead.ID, url.Values{"comment": {"sneak"}}, "Origin", bob.ts.URL); r.status != http.StatusNotFound {
		t.Errorf("bob POST /pages/priv = %d, want 404", r.status)
	}
	if r := ada.postForm("/pages/"+priv1.Bead.ID, url.Values{"comment": {"please check Q4"}}, "Origin", ada.ts.URL); r.status != http.StatusSeeOther || r.header.Get("Location") != "/pages/"+priv1.Bead.ID {
		t.Errorf("ada POST /pages/priv = %d (%q)", r.status, r.header.Get("Location"))
	}
	if body := ada.get("/pages/" + priv1.Bead.ID).body; !strings.Contains(body, "please check Q4") {
		t.Errorf("comment not shown on viewer")
	}

	// A comment on one frame: offered from the shown version's anchors, posted as
	// <file hash>#<id>, and still version 1's after a version 2 without the frame.
	frames := func(body string) *store.BlobRef {
		return put([]byte(`<!doctype html><head><meta name="yardr:kind" content="board"></head><body>` + body + `</body>`))
	}
	boardV1 := frames(`<section class="frame" id="signup-a"></section><section class="frame" id="signup-b"><h3>B: two &lt;steps></h3></section>`)
	boardPub, err := st.PublishPage(ctx, store.NewPage{Title: "Sign-up", For: "ada", Files: []store.BlobFile{{Hash: boardV1.Hash, Name: "sign up.html"}}}, "ada")
	must(t, err)
	boardPath := "/pages/" + boardPub.Bead.ID
	comment := func(at string) resp {
		return ada.postForm(boardPath, url.Values{"comment": {"keep this"}, "at": {at}}, "Origin", ada.ts.URL)
	}
	onID := func() string {
		_, rest, _ := strings.Cut(ada.get(boardPath).body, `<select class="wv-field" id="`)
		id, _, _ := strings.Cut(rest, `" hx-preserve="true" name="at">`)
		return id
	}
	commentID := func() string {
		_, rest, _ := strings.Cut(ada.get(boardPath).body, `<input class="wv-field" type="text" id="`)
		id, _, _ := strings.Cut(rest, `" hx-preserve="true" name="comment"`)
		return id
	}
	unsent := onID()
	unsentComment := commentID()
	if !regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]*$`).MatchString(unsentComment) {
		t.Errorf("the comment box id %q is not a plain identifier", unsentComment)
	}
	must(t, st.AddNote(ctx, boardPub.Bead.ID, "by another", "hal"))
	if again := onID(); again != unsent || !strings.HasPrefix(again, "page-comment-on-") || strings.ContainsAny(again, "/. <") {
		t.Errorf("the choice of a frame is lost when another comments: the list's id was %q, now %q", unsent, again)
	}
	if againComment := commentID(); againComment != unsentComment {
		t.Errorf("another user's comment changed the box id: was %q, now %q", unsentComment, againComment)
	}
	choice := `<option value="` + boardV1.Hash + `#signup-b">B: two &lt;steps&gt;</option>`
	if body := ada.get(boardPath).body; !strings.Contains(body, choice) || !strings.Contains(body, `#signup-a">signup-a</option>`) || strings.Contains(body, "first 2") {
		t.Errorf("the comment form does not offer the board's two frames: %s", body)
	}
	if r := comment(boardV1.Hash + "#signup-b"); r.status != http.StatusSeeOther {
		t.Errorf("a comment on a frame = %d: %.300s", r.status, r.body)
	}
	if onID() == unsent {
		t.Error("the choice of a frame is kept past the comment it was made for")
	}
	ownComment := commentID()
	if ownComment == unsentComment {
		t.Errorf("the reader's own comment did not change the box id: %q", ownComment)
	}
	many := ""
	for i := 1; i <= 205; i++ {
		many += fmt.Sprintf(`<section class="frame" id="f%d"><h3>Frame %d</h3></section>`, i, i)
	}
	boardV2 := frames(many)
	_, err = st.PublishPage(ctx, store.NewPage{ID: boardPub.Bead.ID, Files: []store.BlobFile{{Hash: boardV2.Hash, Name: "sign up.html"}}}, "ada")
	must(t, err)
	if versionComment := commentID(); versionComment != ownComment {
		t.Errorf("a new version changed the box id: was %q, now %q", ownComment, versionComment)
	}
	opens := "/blobs/" + boardV1.Hash + "/sign%20up.html#signup-b"
	boardBody := ada.get(boardPath).body
	for _, want := range []string{
		`<a href="` + opens + `" hx-boost="false">on B: two &lt;steps&gt;, version 1</a>`,
		"sign up.html: first 200 of 205",
		`#f200">Frame 200</option>`,
	} {
		if !strings.Contains(boardBody, want) {
			t.Errorf("version 2 of the board lacks %q", want)
		}
	}
	// The frame past 200 is looked for with its #, as an option's value has
	// it: the page's CSRF value is random hex, which can spell f201 alone.
	if n := strings.Count(boardBody, "signup-b"); n != 1 || strings.Contains(boardBody, "#f201") {
		t.Errorf("version 2 names signup-b %d times, want the comment's link alone, and no frame past 200", n)
	}
	for at, want := range map[string]string{
		deckRef.Hash + "#s1":        "in none of its versions",
		boardV2.Hash + "#signup-b":  "no slide or frame that version 2",
		boardV2.Hash + "#<b>no</b>": "&lt;b&gt;no",
	} {
		if r := comment(at); r.status != 200 || !strings.Contains(r.body, want) || strings.Contains(r.body, "<b>no") {
			t.Errorf("a comment at %q = %d, want the page with %q", at, r.status, want)
		}
	}
	var boardJSON web.PageViewer
	ada.getJSON(boardPath, &boardJSON)
	if len(boardJSON.Comments) != 2 || boardJSON.Comments[1].On == nil || boardJSON.Comments[1].On.Version != 1 || boardJSON.Comments[1].OnURL != opens ||
		len(boardJSON.Current.Files[0].Anchors) != 200 || boardJSON.Current.Files[0].AnchorsTotal != 205 {
		t.Errorf("%s JSON = %+v, want the second comment on version 1's frame and 200 anchors of 205", boardPath, boardJSON.Comments)
	}

	// 4. /beads/<id>: private page 404 for bob and anonymous with zero leak; 200 for ada with no run link.
	for _, r := range []resp{
		pf.get("/beads/" + priv1.Bead.ID),
		bob.get("/beads/" + priv1.Bead.ID),
	} {
		if r.status != http.StatusNotFound {
			t.Errorf("/beads/priv status = %d, want 404", r.status)
		}
		for _, leak := range []string{"Private October numbers", "first secret draft", "please check Q4", privRef1.Hash} {
			if strings.Contains(r.body, leak) {
				t.Errorf("/beads/priv leaked %q", leak)
			}
		}
	}
	if body := ada.get("/beads/" + priv1.Bead.ID).body; !strings.Contains(body, "Private October numbers") || strings.Contains(body, ":8789/") {
		t.Errorf("ada /beads/priv should render without run links")
	}
	if body := ada.get("/beads").body; !strings.Contains(body, "Website pricing page") || strings.Contains(body, "Private October numbers") {
		t.Errorf("/beads should list work bead of type page and omit kept pages")
	}
	if body := ada.get("/beads/" + workPage.ID).body; !strings.Contains(body, "Website pricing page") || !strings.Contains(body, ":8789/") {
		t.Errorf("/beads/workPage should render with run link for its attached page")
	}

	// 5. Pointer notes on /beads/<work>: hidden from bob and anonymous (notes + history), visible to ada.
	for _, r := range []resp{pf.get("/beads/" + work.ID), bob.get("/beads/" + work.ID)} {
		if r.status != 200 {
			t.Fatalf("/beads/work status = %d", r.status)
		}
		for _, leak := range []string{"published version", "a comment arrived on a page", priv1.Bead.ID} {
			if strings.Contains(r.body, leak) {
				t.Errorf("/beads/work leaked pointer %q to non-leg-holder", leak)
			}
		}
	}
	if body := ada.get("/beads/" + work.ID).body; !strings.Contains(body, "published version 1 of a page") || !strings.Contains(body, "a comment arrived on a page") {
		t.Errorf("ada /beads/work missing pointer notes")
	}

	// 6. Blobs: page-only hashes gated on view (/blobs/<hash>, /blobs/note/<seq>/<n>), open on sandbox origin;
	// dual hash and generic note page keep today's policies and no serve-time dressing.
	for _, path := range []string{
		"/blobs/" + privRef2.Hash,
		fmt.Sprintf("/blobs/note/%d/1", priv2.Note.Seq),
	} {
		if r := pf.get(path); r.status != http.StatusNotFound {
			t.Errorf("anonymous GET %s = %d, want 404", path, r.status)
		}
		if r := bob.get(path); r.status != http.StatusNotFound {
			t.Errorf("bob GET %s = %d, want 404", path, r.status)
		}
		r := ada.get(path)
		if r.status != 200 || r.body != string(privV2HTML) || !strings.Contains(r.header.Get("Content-Security-Policy"), "script-src 'none'") {
			t.Errorf("ada GET %s = %d csp=%q body=%q", path, r.status, r.header.Get("Content-Security-Policy"), r.body)
		}
		// Sandbox origin serves private page under scriptedPolicy with no serve-time dressing.
		sr := pf.getPages(path)
		if sr.status != 200 || sr.body != string(privV2HTML) || !strings.Contains(sr.header.Get("Content-Security-Policy"), "sandbox allow-scripts") {
			t.Errorf("sandbox GET %s = %d csp=%q", path, sr.status, sr.header.Get("Content-Security-Policy"))
		}
	}
	// Dual hash and generic note page stay accessible to anyone under existing policies.
	if r := pf.get("/blobs/" + dualRef.Hash); r.status != 200 || r.body != string(dualHTML) {
		t.Errorf("anonymous GET dual hash = %d", r.status)
	}
	if r := pf.get(fmt.Sprintf("/blobs/note/%d/1", workNote.Seq)); r.status != 200 || r.body != string(dualHTML) {
		t.Errorf("anonymous GET generic note page = %d", r.status)
	}
	// CSV file downloads as attachment.
	if r := ada.get("/blobs/" + csvRef.Hash + "/numbers.csv"); r.status != 200 || !strings.HasPrefix(r.header.Get("Content-Disposition"), "attachment") {
		t.Errorf("CSV download = %d cd=%q", r.status, r.header.Get("Content-Disposition"))
	}

	// 7. Home's feed: first page, paged (?before), JSON, and ?all=1 drop private page & pointers for bob and anonymous.
	head, err := st.Head(ctx)
	must(t, err)
	for _, target := range []string{"/", "/?all=1", fmt.Sprintf("/?before=%d", head)} {
		for _, r := range []resp{
			pf.get(target),
			pf.get(target, "Accept", "application/json"),
			bob.get(target),
			bob.get(target, "Accept", "application/json"),
		} {
			for _, leak := range []string{priv1.Bead.ID, "Private October numbers", "first secret draft", "please check Q4", "published version 1 of a page", "a comment arrived on a page"} {
				if strings.Contains(r.body, leak) {
					t.Errorf("feed %s leaked %q to non-leg-holder", target, leak)
				}
			}
		}
	}
	if body := ada.get("/?all=1").body; !strings.Contains(body, "Private October numbers") || !strings.Contains(body, "published version 1 of a page") {
		t.Errorf("ada /?all=1 should include own page and pointer notes")
	}

	// 8. Web /events stream: bob and anonymous get no data for private page or pointer notes; ada gets them.
	streamBody := func(v *fixture) string {
		t.Helper()
		var hdrs []string
		if v.session != nil {
			hdrs = []string{"Cookie", v.session.Name + "=" + v.session.Value}
		}
		s := v.stream(t, "/events?format=json&after=0", hdrs...)
		defer s.cancel()
		var sb strings.Builder
		for range head {
			fr := s.next(t)
			sb.WriteString(fr.data)
			sb.WriteByte('\n')
		}
		return sb.String()
	}
	bobStream := streamBody(bob)
	for _, line := range strings.Split(bobStream, "\n") {
		if strings.Contains(line, priv1.Bead.ID) {
			t.Errorf("bob /events leaked private page id: %s", line)
		}
		if strings.Contains(line, `"bead":"`+work.ID+`"`) && strings.Contains(line, `"kind":"noted"`) {
			t.Errorf("bob /events leaked pointer noted event: %s", line)
		}
	}
	adaStream := streamBody(ada)
	if !strings.Contains(adaStream, priv1.Bead.ID) {
		t.Errorf("ada /events missing own private page")
	}

	// 9. The page's own address, which the supervisor answers for the edge: the
	// current version's page and each version's, under the sandbox origin's
	// policy, with no viewer asked for, and nothing else.
	sup := preview.New(pf.st.(*store.Store), pf.home, nil).WithPages(web.KeptPageHandler(st, pf.home, nil))
	endpoint := httptest.NewServer(sup.Handler())
	defer shut(endpoint)
	at := func(method, rest string) (*http.Response, string) {
		t.Helper()
		req, err := http.NewRequest(method, endpoint.URL+"/preview/"+store.WatchApp(priv1.Bead.ID)+"/"+rest, nil)
		must(t, err)
		res, err := pf.client.Do(req)
		must(t, err)
		defer res.Body.Close()
		body, err := io.ReadAll(res.Body)
		must(t, err)
		return res, string(body)
	}
	walls := func(what string, h http.Header) {
		t.Helper()
		assertScriptedPolicy(t, h.Get("Content-Security-Policy"))
		for name, want := range map[string]string{
			"Connection-Allowlist": "(response-origin)", "Cache-Control": "no-store", "X-Robots-Tag": "noindex",
			"Referrer-Policy": "no-referrer", "X-Content-Type-Options": "nosniff",
		} {
			if got := h.Get(name); got != want {
				t.Errorf("%s: %s = %q, want %q", what, name, got, want)
			}
		}
	}
	for rest, want := range map[string][]byte{"": privV2HTML, "v/2/": privV2HTML, "v/1/": privHTML} {
		res, body := at(http.MethodGet, rest)
		if res.StatusCode != http.StatusOK || body != string(want) || res.Header.Get("Content-Type") != privRef1.Type {
			t.Errorf("the page's address + %q = %d %q %q, want that version's page", rest, res.StatusCode, res.Header.Get("Content-Type"), body)
		}
		walls(rest, res.Header)
	}
	headResponse := httptest.NewRecorder()
	web.KeptPageHandler(st, pf.home, nil)(headResponse, httptest.NewRequest(http.MethodHead, "/", nil), priv1.Bead.ID, "", false)
	if headResponse.Code != http.StatusOK || headResponse.Body.Len() != 0 {
		t.Errorf("HEAD of a page's address = %d with %d body bytes, want 200 and no body", headResponse.Code, headResponse.Body.Len())
	}
	walls("HEAD", headResponse.Header())
	// A member's read, which the supervisor asks inert, is answered under the
	// page policy, as a device shows the page: no script runs, so no
	// Connection-Allowlist takes its links. A version that does not exist is
	// 404 under the same walls.
	for _, read := range []struct{ method, rest, want string }{
		{http.MethodGet, "", string(privV2HTML)}, {http.MethodGet, "v/1/", string(privHTML)},
		{http.MethodHead, "", ""}, {http.MethodGet, "v/9/", "404 page not found\n"},
	} {
		rec := httptest.NewRecorder()
		web.KeptPageHandler(st, pf.home, nil)(rec, httptest.NewRequest(read.method, "/", nil), priv1.Bead.ID, read.rest, true)
		what := "a member's " + read.method + " of + " + read.rest
		if want := map[bool]int{true: http.StatusNotFound, false: http.StatusOK}[read.rest == "v/9/"]; rec.Code != want || rec.Body.String() != read.want {
			t.Errorf("%s = %d %q, want %d %q", what, rec.Code, rec.Body.String(), want, read.want)
		}
		h := rec.Header()
		assertPagePolicy(t, h.Get("Content-Security-Policy"))
		for name, want := range map[string]string{
			"Connection-Allowlist": "", "Cache-Control": "no-store", "X-Robots-Tag": "noindex",
			"Referrer-Policy": "no-referrer", "X-Content-Type-Options": "nosniff", "Cross-Origin-Resource-Policy": "same-origin",
		} {
			if got := h.Get(name); got != want {
				t.Errorf("%s: %s = %q, want %q", what, name, got, want)
			}
		}
	}
	// Whoever holds a link's address reads the page the same way, over a real
	// link: the current version, or the one the link names, with no script. After
	// the token is a path of nobody's, and a link taken back is one too.
	followed, err := st.LinkPage(ctx, priv1.Bead.ID, 0, 7, "ada")
	must(t, err)
	pinned, err := st.LinkPage(ctx, priv1.Bead.ID, 1, 7, "ada")
	must(t, err)
	opened := func(token string) (*http.Response, string) {
		t.Helper()
		res, err := pf.client.Get(endpoint.URL + "/shared/" + store.WatchApp(priv1.Bead.ID) + "/" + token)
		must(t, err)
		defer res.Body.Close()
		body, err := io.ReadAll(res.Body)
		must(t, err)
		return res, string(body)
	}
	for token, want := range map[string][]byte{followed.Token: privV2HTML, pinned.Token: privHTML} {
		res, body := opened(token)
		if res.StatusCode != http.StatusOK || body != string(want) {
			t.Errorf("a link's address = %d %q, want its version's page", res.StatusCode, body)
		}
		assertPagePolicy(t, res.Header.Get("Content-Security-Policy"))
		if policy := res.Header.Get("Content-Security-Policy"); !strings.Contains(policy, "sandbox") || strings.Contains(policy, "allow-scripts") || res.Header.Get("Referrer-Policy") != "no-referrer" {
			t.Errorf("a link's page is answered with %v", res.Header)
		}
	}
	_, err = st.UnlinkPage(ctx, priv1.Bead.ID, pinned.ID, "bob")
	must(t, err)
	for _, token := range []string{pinned.Token, followed.Token + "/", followed.Token + "/v/1/", "nope"} {
		if res, body := opened(token); res.StatusCode != http.StatusNotFound || body != "404 page not found\n" {
			t.Errorf("a token that opens nothing = %d %q, want 404", res.StatusCode, body)
		}
	}
	for _, rest := range []string{"v/3/", "v/0/", "v/01/", "v/+1/", "v/1", "v//", "/", "report.html", "v/2/chart.png", "blobs/" + imgRef.Hash} {
		res, body := at(http.MethodGet, rest)
		if res.StatusCode != http.StatusNotFound || strings.Contains(body, "Private Report") {
			t.Errorf("the page's address + %q = %d %q, want 404", rest, res.StatusCode, body)
		}
		walls(rest, res.Header)
	}
	if res, _ := at(http.MethodPost, ""); res.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("POST of a page's address = %d, want 405", res.StatusCode)
	}

	// 9b. The address on /pages/<id>: an operator is shown the host the edge gave
	// the page's row beside Open, or why there is none. A named reader of a shared
	// page is shown the same host with the members wording; private pages hide it
	// from everyone but an operator.
	rows := pf.st.(*store.Store)
	host, refusal := "p-41.preview.example.net", "the edge refused the report: no room (503)"
	link := `<a class="wv-page-link" href="https://` + host + `/" hx-boost="false">` + host + `</a>`
	// One page's content under two names, which the address must tell apart.
	two, err := st.PublishPage(ctx, store.NewPage{Title: "Two pages", For: "ada", Files: []store.BlobFile{
		{Hash: sharedRef.Hash, Name: "a.html"}, {Hash: sharedRef.Hash, Name: "b.html"},
	}}, "ada")
	must(t, err)
	_, key, err := ed25519.GenerateKey(nil)
	must(t, err)
	edge := store.Edge{URL: "https://edge.example.net", Key: store.Public(key), Handle: "op", Name: "mac"}
	for _, tc := range []struct {
		edge               bool
		detail, host, want string
	}{
		{false, "", "", "This yard is connected to no edge"},
		{true, "", "", "No address from the edge yet"},
		{true, refusal, "", "No address from the edge yet; " + refusal},
		{true, "", host, link},
	} {
		if tc.edge {
			must(t, st.SetSetting(ctx, store.EdgeSetting, edge.String(), "op"))
		}
		for _, id := range []string{priv1.Bead.ID, shared.Bead.ID, two.Bead.ID} {
			_, err := rows.UpdatePreview(ctx, store.WatchApp(id), store.PreviewUpdate{StateDetail: &tc.detail, Host: &tc.host})
			must(t, err)
		}
		if body := op.get("/pages/" + priv1.Bead.ID).body; !strings.Contains(body, tc.want) {
			t.Errorf("an operator's /pages/<id> with host %q and detail %q lacks %q:\n%.600s", tc.host, tc.detail, tc.want, body)
		}
		if tc.host != "" {
			if body := op.get("/pages/" + priv1.Bead.ID).body; !strings.Contains(body, "(you alone)") {
				t.Errorf("an operator's private /pages/<id> lacks the private address wording:\n%.600s", body)
			}
		}
		if tc.host == "" {
			for _, r := range []resp{ada.get("/pages/" + priv1.Bead.ID), ada.get("/pages/" + shared.Bead.ID), bob.get("/pages/" + shared.Bead.ID)} {
				if r.status != http.StatusOK {
					t.Errorf("a named reader's shared/private page status = %d, want 200/404 as its leg allows", r.status)
				}
			}
		} else {
			for _, r := range []resp{ada.get("/pages/" + priv1.Bead.ID), ada.get("/pages/" + shared.Bead.ID), bob.get("/pages/" + shared.Bead.ID)} {
				if r.status != http.StatusOK {
					t.Errorf("a named reader's shared/private page status = %d", r.status)
				}
			}
			if body := ada.get("/pages/" + shared.Bead.ID).body; !strings.Contains(body, host) || !strings.Contains(body, "the yard's members open it too") {
				t.Errorf("ada's shared /pages/<id> does not show the address and members wording:\n%.600s", body)
			}
			if body := bob.get("/pages/" + shared.Bead.ID).body; !strings.Contains(body, host) || !strings.Contains(body, "the yard's members open it too") {
				t.Errorf("bob's shared /pages/<id> does not show the address and members wording:\n%.600s", body)
			}
			if body := ada.get("/pages/" + priv1.Bead.ID).body; strings.Contains(body, host) || strings.Contains(body, "you alone") {
				t.Errorf("ada's private /pages/<id> shows the address:\n%.600s", body)
			}
		}
	}
	var opJSON, adaJSON, adaSharedJSON, bobJSON web.PageViewer
	op.getJSON("/pages/"+priv1.Bead.ID, &opJSON)
	ada.getJSON("/pages/"+priv1.Bead.ID, &adaJSON)
	ada.getJSON("/pages/"+shared.Bead.ID, &adaSharedJSON)
	bob.getJSON("/pages/"+shared.Bead.ID, &bobJSON)
	if opJSON.Host != host || adaJSON.Host != "" || adaSharedJSON.Host != host || bobJSON.Host != host {
		t.Errorf("the host of /pages/<id> in JSON: operator %q, ada private %q, ada shared %q, bob shared %q; want %q and none/private", opJSON.Host, adaJSON.Host, adaSharedJSON.Host, bobJSON.Host, host)
	}
	// The rows of the list carry it on the same terms, for they are Pages' own.
	var opRows, adaRows, bobRows web.PagesList
	op.getJSON("/pages", &opRows)
	ada.getJSON("/pages", &adaRows)
	bob.getJSON("/pages", &bobRows)
	for _, r := range opRows.Pages {
		if r.Host != host && (r.ID == priv1.Bead.ID || r.ID == shared.Bead.ID || r.ID == two.Bead.ID) {
			t.Errorf("the operator's /pages row of %s has host %q, want %q", r.ID, r.Host, host)
		}
	}
	for name, rows := range map[string]web.PagesList{"ada": adaRows, "bob": bobRows} {
		for _, r := range rows.Pages {
			if r.Shared && r.Host != host {
				t.Errorf("%s's shared /pages row of %s has host %q, want %q", name, r.ID, r.Host, host)
			}
			if !r.Shared && r.Host != "" {
				t.Errorf("%s's private /pages row of %s has host %q, want none", name, r.ID, r.Host)
			}
		}
	}
	if len(opRows.Pages) == 0 || len(adaRows.Pages) == 0 || len(bobRows.Pages) == 0 {
		t.Errorf("/pages lists %d, %d and %d rows for the operator, ada and bob, want some of each", len(opRows.Pages), len(adaRows.Pages), len(bobRows.Pages))
	}
	// The address serves the first page of the current version, so the link
	// stands beside that file's Open and no other's.
	body := op.get("/pages/" + two.Bead.ID).body
	if at := strings.Index(body, link); strings.Count(body, link) != 1 || at < strings.Index(body, "a.html") || at > strings.Index(body, "b.html") {
		t.Errorf("a page of two files has the address link at %d of %d times, a.html at %d, b.html at %d", at, strings.Count(body, link), strings.Index(body, "a.html"), strings.Index(body, "b.html"))
	}

	// A view with --as lists a page's links to its originator and takes one
	// back, and makes none: an agent on the machine could read its token file
	// and act as them (pagelink.go). Its plain form carries the CSRF value.
	made, err := st.LinkPage(ctx, shared.Bead.ID, 0, 7, "ada")
	must(t, err)
	sharedPath := "/pages/" + shared.Bead.ID
	linked := ada.get(sharedPath).body
	for _, want := range []string{
		"the current version · made by ada · ends ",
		"<code>yardr page link</code>, or on a card.",
	} {
		if !strings.Contains(linked, want) {
			t.Errorf("a --as view's links lack %q:\n%s", want, linked)
		}
	}
	takeBack := regexp.MustCompile(`action="` + sharedPath + `" hx-boost="false">\s*<input type="hidden" name="csrf" value="[^"]+"><input type="hidden" name="link" value="` + made.ID + `">`)
	if !takeBack.MatchString(linked) || strings.Contains(linked, "Make a link</button>") || strings.Contains(linked, `name="days"`) {
		t.Errorf("a --as view draws no Take back with the CSRF value, or a form to make a link:\n%s", linked)
	}
	if r := ada.postForm(sharedPath, url.Values{"action": {"link"}, "version": {"0"}, "days": {"7"}}, "Origin", ada.ts.URL); r.status != 200 || !strings.Contains(r.body, "this view makes no link") {
		t.Errorf("a posted link on a --as view = %d: %.400s", r.status, r.body)
	}
	// The view checks both link writes as it does any other: one without its
	// cookie, or with a CSRF value that is not its own, is not taken.
	for _, form := range []url.Values{
		{"action": {"link"}, "version": {"0"}, "days": {"7"}},
		{"action": {"unlink"}, "link": {made.ID}},
	} {
		if r := ada.bare().postForm(sharedPath, form, "Origin", ada.ts.URL); r.status != http.StatusForbidden {
			t.Errorf("%s with no cookie = %d: %.400s", form.Get("action"), r.status, r.body)
		}
		if r := ada.postForm(sharedPath, form, "Origin", ada.ts.URL, "X-CSRF-Token", "wrong"); r.status != http.StatusForbidden {
			t.Errorf("%s with a wrong CSRF value = %d: %.400s", form.Get("action"), r.status, r.body)
		}
	}
	if links, err := st.PageLinks(ctx, shared.Bead.ID); err != nil || len(links) != 1 {
		t.Errorf("links after the refused writes on a --as view = %+v, %v", links, err)
	}
	if r := ada.postForm(sharedPath, url.Values{"action": {"unlink"}, "link": {made.ID}}, "Origin", ada.ts.URL); r.status != http.StatusSeeOther || r.header.Get("Location") != sharedPath {
		t.Errorf("Take back on a --as view = %d (%q): %.400s", r.status, r.header.Get("Location"), r.body)
	}
	if body := ada.get(sharedPath).body; !strings.Contains(body, "No link stands.") || strings.Contains(body, made.ID) {
		t.Errorf("the links after Take back:\n%s", body)
	}

	// 10. Erased page: retained events reach no user on /events or home feed while tombstone stands.
	must(t, st.ErasePage(ctx, priv1.Bead.ID, "ada"))
	if res, _ := at(http.MethodGet, ""); res.StatusCode != http.StatusNotFound {
		t.Errorf("an erased page's address = %d, want 404", res.StatusCode)
	}
	headAfter, err := st.Head(ctx)
	must(t, err)
	for _, v := range []*fixture{ada, op, bob} {
		for _, target := range []string{"/", "/?all=1"} {
			r := v.get(target, "Accept", "application/json")
			for _, leak := range []string{priv1.Bead.ID, priv1.Bead.UUID, "Private October numbers", "published version 1 of a page"} {
				if strings.Contains(r.body, leak) {
					t.Errorf("erased page leaked %q in feed %s", leak, target)
				}
			}
		}
		var hdrs []string
		if v.session != nil {
			hdrs = []string{"Cookie", v.session.Name + "=" + v.session.Value}
		}
		s := v.stream(t, "/events?format=json&after=0", hdrs...)
		for range headAfter {
			fr := s.next(t)
			if strings.Contains(fr.data, priv1.Bead.ID) || strings.Contains(fr.data, priv1.Bead.UUID) {
				t.Errorf("erased page leaked in /events: %s", fr.data)
			}
		}
		s.cancel()
	}
}
