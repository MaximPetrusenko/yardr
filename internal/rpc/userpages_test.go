package rpc

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"yardr.dev/yardr/internal/agents"
	"yardr.dev/yardr/internal/store"
)

func pageDeviceYard(t *testing.T) (*store.Store, *UserServer, http.Handler, map[string]string) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "yard.db"), agents.Catalogue())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close(context.Background()) })
	ctx := context.Background()
	tokens := map[string]string{}
	add := func(name string) {
		t.Helper()
		if _, err := st.AddUser(ctx, name, "op"); err != nil {
			t.Fatal(err)
		}
		dev, err := st.AddDevice(ctx, name, name+"-mac", "op")
		if err != nil {
			t.Fatal(err)
		}
		tokens[name] = dev.Token
	}
	add("op")
	if err := st.SetSetting(ctx, store.OperatorSetting, "op", "op"); err != nil {
		t.Fatal(err)
	}
	add("ada")
	add("bob")
	u := NewUserServer(st, func(context.Context) string { return "yard" }, nil)
	return st, u, u.Handler(), tokens
}

func userReq(t *testing.T, h http.Handler, method, path, token, body, remoteAddr string) *httptest.ResponseRecorder {
	t.Helper()
	var rdr io.Reader
	if body != "" {
		rdr = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, rdr)
	req.Header.Set("Authorization", "Bearer "+token)
	if remoteAddr != "" {
		req.RemoteAddr = remoteAddr
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func readUserEvents(t *testing.T, h http.Handler, token, remoteAddr string) []store.Event {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req := httptest.NewRequest(http.MethodGet, "/user/events?after=0", nil).WithContext(ctx)
	req.Header.Set("Authorization", "Bearer "+token)
	if remoteAddr != "" {
		req.RemoteAddr = remoteAddr
	}
	pr, pw := io.Pipe()
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer pw.Close()
		w := &pipeResponseWriter{h: http.Header{}, w: pw}
		h.ServeHTTP(w, req)
	}()
	// Wait until the stream drains up to a sentinel event written right before reading.
	sc := bufio.NewScanner(pr)
	var out []store.Event
	for sc.Scan() {
		var e store.Event
		if err := json.Unmarshal(sc.Bytes(), &e); err != nil {
			t.Fatalf("event JSON %q: %v", sc.Text(), err)
		}
		out = append(out, e)
		if e.Kind == "setting_changed" && e.Data["key"] == store.StyleSetting {
			cancel()
			break
		}
	}
	_ = pr.Close()
	<-done
	return out
}

type pipeResponseWriter struct {
	h      http.Header
	w      io.Writer
	status int
}

func (p *pipeResponseWriter) Header() http.Header         { return p.h }
func (p *pipeResponseWriter) WriteHeader(code int)        { p.status = code }
func (p *pipeResponseWriter) Write(b []byte) (int, error) { return p.w.Write(b) }
func (p *pipeResponseWriter) Flush()                      {}

func TestUserPagesBoundaryOnEveryRoute(t *testing.T) {
	t.Parallel()
	st, _, h, tok := pageDeviceYard(t)
	ctx := context.Background()

	work, err := st.CreateBead(ctx, store.NewBead{Title: "work bead", Type: "task", For: "ada"}, "ada")
	if err != nil {
		t.Fatal(err)
	}
	privateHTML := []byte(`<!doctype html><head><meta name="yardr:kind" content="deck"><title>Secret</title></head><h1>Secret</h1>`)
	put := userReq(t, h, http.MethodPost, "/user/call/PutBlob", tok["ada"],
		fmt.Sprintf(`{"data":%q}`, base64.StdEncoding.EncodeToString(privateHTML)), "")
	if put.Code != http.StatusOK {
		t.Fatalf("Ada PutBlob = %d: %s", put.Code, put.Body.String())
	}
	var uploaded struct {
		Result store.BlobRef `json:"result"`
		Error  *wireError    `json:"error"`
	}
	if err := json.Unmarshal(put.Body.Bytes(), &uploaded); err != nil || uploaded.Error != nil {
		t.Fatalf("Ada PutBlob reply = %s (%v)", put.Body.String(), err)
	}
	privBlob := &uploaded.Result
	if privBlob.PageKind != "deck" {
		t.Fatalf("Ada PutBlob page_kind = %q, want deck", privBlob.PageKind)
	}
	boardBlob, err := st.PutBlob(ctx, []byte(`<!doctype html><head><meta name="yardr:kind" content="board"><title>Board</title></head><h1>Board</h1>`))
	if err != nil {
		t.Fatal(err)
	}
	sharedBlob, err := st.PutBlob(ctx, []byte("<!doctype html><title>Shared</title><h1>Shared</h1>"))
	if err != nil {
		t.Fatal(err)
	}
	priv, err := st.PublishPage(ctx, store.NewPage{
		Title: "Secret report", For: "ada", FromBead: work.ID, Note: "secret v1",
		Files: []store.BlobFile{{Hash: privBlob.Hash, Name: "secret.html"}, {Hash: boardBlob.Hash, Name: "board.html"}},
	}, "ada")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.AddNote(ctx, priv.Bead.ID, "private comment words", "ada"); err != nil {
		t.Fatal(err)
	}
	shared, err := st.PublishPage(ctx, store.NewPage{
		Title: "Shared brief", For: "ada", Note: "shared v1",
		Files: []store.BlobFile{{Hash: sharedBlob.Hash, Name: "shared.html"}},
	}, "ada")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.SharePage(ctx, shared.Bead.ID, true, "ada"); err != nil {
		t.Fatal(err)
	}
	// The edge has given both pages a host, which it opens for the yard's owner
	// alone: the operator's device is told it on every route, and no other is.
	host := "p-41.preview.example.net"
	for _, id := range []string{priv.Bead.ID, shared.Bead.ID} {
		if _, err := st.UpdatePreview(ctx, store.WatchApp(id), store.PreviewUpdate{Host: &host}); err != nil {
			t.Fatal(err)
		}
	}

	for _, remote := range []string{"", linkRemoteAddr} {
		t.Run("route="+remote, func(t *testing.T) {
			// Pages call: originator sees both, bob sees only shared, op sees both; naming another viewer refused.
			decodePages := func(token, remote string) []store.PageRow {
				t.Helper()
				rec := userReq(t, h, http.MethodPost, "/user/call/Pages", token, `{}`, remote)
				if rec.Code != http.StatusOK {
					t.Fatalf("Pages HTTP %d: %s", rec.Code, rec.Body.String())
				}
				if strings.Contains(rec.Body.String(), `"page_from"`) {
					t.Fatalf("Pages reply unexpectedly carries page_from: %s", rec.Body.String())
				}
				var rep struct {
					Result []store.PageRow `json:"result"`
					Error  *wireError      `json:"error"`
				}
				if err := json.Unmarshal(rec.Body.Bytes(), &rep); err != nil || rep.Error != nil {
					t.Fatalf("Pages reply = %s (%v)", rec.Body.String(), err)
				}
				return rep.Result
			}
			if rows := decodePages(tok["ada"], remote); len(rows) != 2 || rows[0].ID == rows[1].ID ||
				(rows[0].ID != priv.Bead.ID && rows[1].ID != priv.Bead.ID) ||
				(rows[0].ID != shared.Bead.ID && rows[1].ID != shared.Bead.ID) {
				t.Errorf("ada Pages = %+v, want 2", rows)
			}
			if rows := decodePages(tok["op"], remote); len(rows) != 2 || rows[0].ID == rows[1].ID ||
				(rows[0].ID != priv.Bead.ID && rows[1].ID != priv.Bead.ID) ||
				(rows[0].ID != shared.Bead.ID && rows[1].ID != shared.Bead.ID) {
				t.Errorf("op Pages = %+v, want 2", rows)
			}
			if rows := decodePages(tok["bob"], remote); len(rows) != 1 || rows[0].ID != shared.Bead.ID {
				t.Errorf("bob Pages = %+v, want only shared %s", rows, shared.Bead.ID)
			}
			for name, rows := range map[string][]store.PageRow{"ada": decodePages(tok["ada"], remote), "bob": decodePages(tok["bob"], remote)} {
				for _, row := range rows {
					if row.Shared && row.Host != host {
						t.Errorf("%s's shared Pages row has host %q, want %q", name, row.Host, host)
					}
					if !row.Shared && row.Host != "" {
						t.Errorf("%s's private Pages row has host %q, want none", name, row.Host)
					}
				}
			}
			if rec := userReq(t, h, http.MethodPost, "/user/call/Pages", tok["bob"], `{"viewer":"ada"}`, remote); !strings.Contains(rec.Body.String(), "this device calls as bob") {
				t.Errorf("Pages(other viewer) = %s, want refusal", rec.Body.String())
			}
			for name, want := range map[string]bool{"op": true, "ada": true, "bob": true} {
				rec := userReq(t, h, http.MethodPost, "/user/call/Pages", tok[name], `{}`, remote)
				if got := strings.Contains(rec.Body.String(), `"host":"`+host+`"`); got != want || !want && strings.Contains(rec.Body.String(), `"host"`) {
					t.Errorf("%s's Pages reply carries the host = %v, want %v: %s", name, got, want, rec.Body.String())
				}
			}

			// Bead call: bob gets missing for private page, gets shared page, and sees no pointer notes on work.
			beadCall := func(token, id, remote string) (store.BeadView, *wireError) {
				t.Helper()
				rec := userReq(t, h, http.MethodPost, "/user/call/Bead", token, fmt.Sprintf(`{"bead":%q}`, id), remote)
				var rep struct {
					Result store.BeadView `json:"result"`
					Error  *wireError     `json:"error"`
				}
				if err := json.Unmarshal(rec.Body.Bytes(), &rep); err != nil {
					t.Fatalf("Bead reply %s: %v", rec.Body.String(), err)
				}
				return rep.Result, rep.Error
			}
			if _, err := beadCall(tok["bob"], priv.Bead.ID, remote); err == nil || err.Code != "not-found" {
				t.Errorf("bob Bead(priv) = %+v, want not-found", err)
			}
			if bv, err := beadCall(tok["ada"], priv.Bead.ID, remote); err != nil || bv.PageFrom != work.ID || len(bv.Notes) != 2 {
				t.Errorf("ada Bead(priv) = %+v, %+v", bv, err)
			} else if len(bv.Notes[0].Files) != 2 || bv.Notes[0].Files[0].PageKind != "deck" || bv.Notes[0].Files[1].PageKind != "board" {
				t.Errorf("ada Bead(priv) files = %+v, want [deck, board]", bv.Notes[0].Files)
			}
			if bv, err := beadCall(tok["bob"], shared.Bead.ID, remote); err != nil || len(bv.Notes) != 1 || len(bv.Notes[0].Files) != 1 || bv.Notes[0].Files[0].PageKind != "" {
				t.Errorf("bob Bead(shared) = %+v, %+v, want empty page_kind", bv, err)
			}
			if bv, err := beadCall(tok["ada"], shared.Bead.ID, remote); err != nil || bv.ID != shared.Bead.ID {
				t.Errorf("ada Bead(shared) = %+v, %+v", bv, err)
			}
			if bv, err := beadCall(tok["bob"], shared.Bead.ID, remote); err != nil || bv.ID != shared.Bead.ID {
				t.Errorf("bob Bead(shared) = %+v, %+v", bv, err)
			}
			if bv, err := beadCall(tok["bob"], work.ID, remote); err != nil || len(bv.Notes) != 0 {
				t.Errorf("bob Bead(work) notes = %+v, %+v; want pointer notes dropped", bv.Notes, err)
			}
			if bv, err := beadCall(tok["ada"], work.ID, remote); err != nil || len(bv.Notes) != 2 {
				t.Errorf("ada Bead(work) notes = %+v, %+v; want both pointer notes", bv.Notes, err)
			}

			if _, err := beadCall(tok["ada"], "missing-page", remote); err == nil || err.Code != "not-found" {
				t.Errorf("ada Bead(unknown) = %+v, want not-found", err)
			}

			// Blob routes: hash and note-file routes gate by leg.
			for _, tc := range []struct {
				user, path string
				want       int
			}{
				{"ada", "/user/blobs/" + privBlob.Hash, http.StatusOK},
				{"op", "/user/blobs/" + privBlob.Hash, http.StatusOK},
				{"bob", "/user/blobs/" + privBlob.Hash, http.StatusNotFound},
				{"bob", "/user/blobs/" + sharedBlob.Hash, http.StatusOK},
				{"ada", "/user/blobs/" + sharedBlob.Hash, http.StatusOK},
				{"ada", fmt.Sprintf("/user/blobs/note/%d/1", priv.Note.Seq), http.StatusOK},
				{"bob", fmt.Sprintf("/user/blobs/note/%d/1", priv.Note.Seq), http.StatusNotFound},
				{"bob", fmt.Sprintf("/user/blobs/note/%d/1", shared.Note.Seq), http.StatusOK},
				{"ada", fmt.Sprintf("/user/blobs/note/%d/1", shared.Note.Seq), http.StatusOK},
				{"op", fmt.Sprintf("/user/blobs/note/%d/1", priv.Note.Seq), http.StatusOK},
			} {
				if rec := userReq(t, h, http.MethodGet, tc.path, tok[tc.user], "", remote); rec.Code != tc.want {
					t.Errorf("%s GET %s = %d, want %d", tc.user, tc.path, rec.Code, tc.want)
				}
			}

			// Sentinel event for draining /user/events.
			if err := st.SetSetting(ctx, store.StyleSetting, "guide", "op"); err != nil {
				t.Fatal(err)
			}
			bobEvs := readUserEvents(t, h, tok["bob"], remote)
			for _, e := range bobEvs {
				if e.Bead != nil && *e.Bead == priv.Bead.ID {
					t.Errorf("bob /user/events leaked private page event: %+v", e)
				}
				if e.Bead != nil && *e.Bead == work.ID && e.Kind == "noted" {
					t.Errorf("bob /user/events leaked pointer note event: %+v", e)
				}
			}
			adaEvs := readUserEvents(t, h, tok["ada"], remote)
			sawPriv, sawPtr := false, false
			for _, e := range adaEvs {
				if e.Bead != nil && *e.Bead == priv.Bead.ID {
					sawPriv = true
				}
				if e.Bead != nil && *e.Bead == work.ID && e.Kind == "noted" {
					sawPtr = true
				}
			}
			if !sawPriv || !sawPtr {
				t.Errorf("ada /user/events sawPriv=%v sawPtr=%v, want both true", sawPriv, sawPtr)
			}
		})
	}

	// Erase priv: retained events reach no user on /user/events.
	if err := st.ErasePage(ctx, priv.Bead.ID, "ada"); err != nil {
		t.Fatal(err)
	}
	if err := st.SetSetting(ctx, store.StyleSetting, "show", "op"); err != nil {
		t.Fatal(err)
	}
	for _, remote := range []string{"", linkRemoteAddr} {
		for _, user := range []string{"ada", "op", "bob"} {
			for _, e := range readUserEvents(t, h, tok[user], remote) {
				if e.Bead != nil && (*e.Bead == priv.Bead.ID || *e.Bead == priv.Bead.UUID) {
					t.Errorf("%s /user/events leaked erased page event: %+v", user, e)
				}
				if e.Bead != nil && *e.Bead == work.ID && e.Kind == "noted" {
					t.Errorf("%s /user/events leaked erased page pointer event: %+v", user, e)
				}
			}
		}
	}

	// Socket reads inside the yard stay open: Notes on work still keeps the pointer tombstone.
	sockNotes, err := st.Notes(ctx, work.ID)
	if err != nil || len(sockNotes) != 2 {
		t.Errorf("inside-yard Notes(work) = %+v, %v; want 2 pointer notes intact", sockNotes, err)
	}
}

// A device with no leg to a page cannot comment on it, on the whole page or on
// one slide: the call answers as it does for an id that is no bead, and nothing
// is written; the originator's comment lands on every route.
func TestUserAddNoteGatedByPageLeg(t *testing.T) {
	t.Parallel()
	st, _, h, tok := pageDeviceYard(t)
	ctx := context.Background()
	blob, err := st.PutBlob(ctx, []byte(`<!doctype html><head><meta name="yardr:kind" content="deck"></head><p class="slide" id="s1"><h2>Secret total</h2></p>`))
	if err != nil {
		t.Fatal(err)
	}
	priv, err := st.PublishPage(ctx, store.NewPage{Title: "Secret report", For: "ada", Note: "v1",
		Files: []store.BlobFile{{Hash: blob.Hash, Name: "s.html"}}}, "ada")
	if err != nil {
		t.Fatal(err)
	}
	id := priv.Bead.ID
	call := func(token, remote string) string {
		return userReq(t, h, http.MethodPost, "/user/call/AddNote", token, fmt.Sprintf(`{"bead":%q,"text":"words from a caller"}`, id), remote).Body.String()
	}
	noteCount := func() int { n, _ := st.Notes(ctx, id); return len(n) }
	before := noteCount()
	if got := call(tok["bob"], ""); !strings.Contains(got, "not-found") {
		t.Errorf("bob AddNote(private page) = %s, want not-found", got)
	}
	if got := call(tok["bob"], linkRemoteAddr); !strings.Contains(got, "not-found") {
		t.Errorf("bob AddNote(page, over the edge) = %s, want not-found", got)
	}
	if noteCount() != before {
		t.Fatalf("notes after refused calls = %d, want %d", noteCount(), before)
	}
	for i, remote := range []string{"", linkRemoteAddr} {
		if got := call(tok["ada"], remote); strings.Contains(got, "error") {
			t.Errorf("ada AddNote(own page, route=%q) = %s", remote, got)
		}
		if noteCount() != before+i+1 {
			t.Errorf("notes after ada's comment = %d, want %d", noteCount(), before+i+1)
		}
	}

	on := func(token, bead, at, remote string) string {
		return userReq(t, h, http.MethodPost, "/user/call/CommentPage", token, fmt.Sprintf(`{"bead":%q,"text":"on this one","at":%q}`, bead, at), remote).Body.String()
	}
	at := blob.Hash + "#s1"
	before = noteCount()
	for i, remote := range []string{"", linkRemoteAddr} {
		none, hidden := on(tok["bob"], "yd-none", at, remote), on(tok["bob"], id, at, remote)
		if !strings.Contains(hidden, "not-found") || strings.ReplaceAll(hidden, id, "yd-none") != none {
			t.Errorf("bob CommentPage(private page, route=%q) = %s, want the answer of a bead that is not there, %s", remote, hidden, none)
		}
		// The answer names the bead, and a random handle can spell "s2": the
		// slide asked for has an l and an i, which no handle holds.
		if got := on(tok["bob"], id, blob.Hash+"#slide2", remote); !strings.Contains(got, "not-found") || strings.Contains(got, "slide2") {
			t.Errorf("bob CommentPage(private page, a slide it lacks, route=%q) = %s, want not-found alone", remote, got)
		}
		if got := on(tok["ada"], id, at, remote); !strings.Contains(got, `"heading":"Secret total","version":1`) {
			t.Errorf("ada CommentPage(own page, route=%q) = %s", remote, got)
		}
		if noteCount() != before+i+1 {
			t.Errorf("notes after CommentPage on route %q = %d, want ada's alone, %d", remote, noteCount(), before+i+1)
		}
	}
	if view := userReq(t, h, http.MethodPost, "/user/call/Bead", tok["ada"], fmt.Sprintf(`{"bead":%q}`, id), "").Body.String(); !strings.Contains(view, `"anchors":[{"id":"s1","heading":"Secret total"}]`) || !strings.Contains(view, `"on":{"hash":"`+blob.Hash+`","id":"s1","heading":"Secret total","version":1}`) {
		t.Errorf("ada Bead(own page) has no anchors, or no comment on one: %s", view)
	}
}
