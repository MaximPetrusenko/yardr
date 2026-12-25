package cli

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"yardr.dev/yardr/internal/pack"
	"yardr.dev/yardr/internal/source"
	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/packs"
)

func TestKeptPageCLILifecycleAndJSON(t *testing.T) {
	a, s := pageYard(t)
	t.Chdir(t.TempDir())
	ctx := context.Background()
	if _, err := a.st.AddUser(ctx, "ada", "me"); err != nil {
		t.Fatal(err)
	}
	if err := a.st.SetSetting(ctx, store.WebAddrSetting, "127.0.0.1:9123", "me"); err != nil {
		t.Fatal(err)
	}
	a.installFrame(t, "webbrand", brandFrame("Classes: .web"), "web")

	dir := t.TempDir()
	htmlFile := filepath.Join(dir, "report.html")
	if err := os.WriteFile(htmlFile, []byte("<!DOCTYPE html><html><body><h1>V1</h1></body></html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	fragFile := filepath.Join(dir, "frag.html")
	if err := os.WriteFile(fragFile, []byte("<p>dressed fragment</p>"), 0o644); err != nil {
		t.Fatal(err)
	}
	extraFile := filepath.Join(dir, "notes.txt")
	if err := os.WriteFile(extraFile, []byte("plain attachment"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Publish version 1 from a bead session in depot web.
	maker, err := a.st.CreateBead(ctx, store.NewBead{Title: "maker work", Depot: "web"}, "me")
	if err != nil {
		t.Fatal(err)
	}
	a.env["YARDR_BEAD"] = maker.ID
	out, err := run(t, a.pageCmd(), "publish", htmlFile, "--file", extraFile, "--title", "Sept report", "--note", "first draft", "--for", "ada")
	if err != nil {
		t.Fatalf("page publish v1: %v\n%s", err, out)
	}
	if !strings.Contains(out, ", version 1: http://127.0.0.1:9123/pages/") {
		t.Fatalf("unexpected publish output: %s", out)
	}
	if !strings.Contains(out, "\n  address: none (this yard is connected to no edge)\n") {
		t.Errorf("publish on a yard connected to no edge says nothing of why there is no address:\n%s", out)
	}
	id := strings.TrimSuffix(strings.Fields(out)[1], ",")
	// The publish gave the page a preview row, listed by its kind with no
	// commit or port.
	row := regexp.MustCompile(`(?m)^` + store.WatchApp(id) + `\s+running\s+-\s+-\s+-\s+page\s+-$`)
	if list, err := run(t, a.previewCmd(), "list"); err != nil || !row.MatchString(list) {
		t.Errorf("preview list after a publish = %v\n%s", err, list)
	}

	// Publish version 2 with --page --title (dressed in depot web's frame) and --json.
	a.json = true
	jout, err := run(t, a.pageCmd(), "publish", "--id", id, "--page", fragFile, "--title", "Sept report v2", "--note", "dressed")
	a.json = false
	if err != nil {
		t.Fatalf("page publish --page v2: %v\n%s", err, jout)
	}
	var pubOut pagePublishOut
	if err := json.Unmarshal([]byte(jout), &pubOut); err != nil || pubOut.ID != id || pubOut.Version != 2 || len(pubOut.Files) != 1 || pubOut.Files[0].Framed == nil {
		t.Fatalf("publish --json = %+v, %v (raw=%s)", pubOut, err, jout)
	}
	if pubOut.Files[0].Framed.Title != "Sept report v2" || pubOut.Files[0].Framed.Pack != "webbrand" {
		t.Errorf("framed record = %+v, want title+webbrand", pubOut.Files[0].Framed)
	}

	// bead note --replace on a page version refuses.
	if _, err := run(t, a.beadCmd(), "note", id, "--replace", json.Number(strings.TrimSpace(strconvFormatUint(pubOut.Note))).String(), "--file", htmlFile); err == nil ||
		!strings.Contains(err.Error(), "a page's version is kept") {
		t.Errorf("bead note --replace on page = %v, want version-kept refusal", err)
	}

	// Comment on the page, then verify page show <id> (human and JSON) and page list (human and JSON).
	if _, err := run(t, a.beadCmd(), "note", id, "great numbers"); err != nil {
		t.Fatalf("comment via bead note: %v", err)
	}
	showOut, err := run(t, a.pageCmd(), "show", id)
	if err != nil {
		t.Fatalf("page show <id>: %v\n%s", err, showOut)
	}
	for _, want := range []string{id, "Sept report", "depot: web", "page_from: " + maker.ID, "http://127.0.0.1:9123/pages/" + id, "yardr web start", "v1", "v2", "great numbers"} {
		if !strings.Contains(showOut, want) {
			t.Errorf("page show <id> missing %q:\n%s", want, showOut)
		}
	}
	a.json = true
	showJSONOut, err := run(t, a.pageCmd(), "show", id)
	a.json = false
	if err != nil {
		t.Fatalf("page show <id> --json: %v", err)
	}
	var shown keptPageShow
	if err := json.Unmarshal([]byte(showJSONOut), &shown); err != nil || shown.ID != id || shown.Version != 2 || shown.PageFrom != maker.ID || len(shown.Comments) != 1 {
		t.Fatalf("page show --json = %+v, %v", shown, err)
	}

	// page show with no id still prints the frame as before.
	frameOut, err := run(t, a.pageCmd(), "show")
	if err != nil || !strings.Contains(frameOut, "frame for depot web") {
		t.Fatalf("page show (no id) = %v\n%s", err, frameOut)
	}

	// page list human & JSON.
	listOut, err := run(t, a.pageCmd(), "list")
	if err != nil || !strings.Contains(listOut, id) || !strings.Contains(listOut, "v2") {
		t.Fatalf("page list = %v\n%s", err, listOut)
	}
	a.json = true
	listJSON, err := run(t, a.pageCmd(), "list")
	a.json = false
	var rows []keptPageRow
	if err != nil || json.Unmarshal([]byte(listJSON), &rows) != nil || len(rows) != 1 || rows[0].ID != id {
		t.Fatalf("page list --json = %s, %v", listJSON, err)
	}
	unsafeTitle := "Sept report\x1b\nforged heading"
	if _, err := a.st.UpdateBead(ctx, id, store.BeadPatch{Title: &unsafeTitle}, store.Expect{}, "me"); err != nil {
		t.Fatal(err)
	}
	if err := a.st.AddNote(ctx, id, "visible\x1b[31m text\nforged heading", "ada"); err != nil {
		t.Fatal(err)
	}
	safeShow, err := run(t, a.pageCmd(), "show", id)
	if err != nil || strings.ContainsRune(safeShow, '\x1b') || !strings.Contains(safeShow, "Sept report forged heading") || !strings.Contains(safeShow, "\n    forged heading") {
		t.Errorf("page show output is not terminal-safe: %v\n%s", err, safeShow)
	}
	safeList, err := run(t, a.pageCmd(), "list")
	if err != nil || strings.ContainsRune(safeList, '\x1b') || !strings.Contains(safeList, "Sept report forged heading") {
		t.Errorf("page list output is not terminal-safe: %v\n%s", err, safeList)
	}

	// share & unshare human & JSON.
	shareOut, err := run(t, a.pageCmd(), "share", id)
	if err != nil || !strings.Contains(shareOut, "page "+id+": shared with the yard's users on their devices and at its address") {
		t.Fatalf("page share = %v\n%s", err, shareOut)
	}
	unshareOut, err := run(t, a.pageCmd(), "unshare", id)
	if err != nil || unshareOut != "page "+id+": the address is the owner's alone again\n" {
		t.Fatalf("page unshare = %v\n%s", err, unshareOut)
	}
	a.json = true
	unshareJSON, err := run(t, a.pageCmd(), "unshare", id)
	a.json = false
	var shMap map[string]any
	if err != nil || json.Unmarshal([]byte(unshareJSON), &shMap) != nil || shMap["shared"] != false {
		t.Fatalf("page unshare --json = %s, %v", unshareJSON, err)
	}

	// publish --from-note reuses a note's page hash and leaves the note's --replace intact.
	a.env["YARDR_BEAD"] = ""
	if _, err := run(t, a.beadCmd(), "note", maker.ID, "note with html", "--file", htmlFile, "--file", extraFile); err != nil {
		t.Fatalf("bead note --file: %v", err)
	}
	makerNotes, _ := a.st.Notes(ctx, maker.ID)
	var srcNote store.Note
	for _, n := range makerNotes {
		if len(n.Files) == 2 {
			srcNote = n
		}
	}
	a.json = true
	fromNoteJSON, err := run(t, a.pageCmd(), "publish", "--from-note", strconvFormatUint(srcNote.Seq))
	a.json = false
	if err != nil {
		t.Fatalf("publish --from-note: %v\n%s", err, fromNoteJSON)
	}
	var fnOut pagePublishOut
	if err := json.Unmarshal([]byte(fromNoteJSON), &fnOut); err != nil || fnOut.Files[0].Hash != srcNote.Files[0].Hash {
		t.Fatalf("publish --from-note --json = %+v, %v", fnOut, err)
	}
	// Refuses non-page file via --file-n.
	if _, err := run(t, a.pageCmd(), "publish", "--from-note", strconvFormatUint(srcNote.Seq), "--file-n", "2"); err == nil || !strings.Contains(err.Error(), "not a page") {
		t.Errorf("publish --from-note non-page = %v, want refusal", err)
	}
	// Source note still replaceable.
	htmlFile2 := filepath.Join(dir, "report2.html")
	if err := os.WriteFile(htmlFile2, []byte("<!DOCTYPE html><html><body><h1>Replaced</h1></body></html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := run(t, a.beadCmd(), "note", maker.ID, "--replace", strconvFormatUint(srcNote.Seq), "--file", htmlFile2); err != nil {
		t.Errorf("bead note --replace on source note after --from-note: %v", err)
	}

	// delete human & JSON.
	a.json = true
	delJSON, err := run(t, a.pageCmd(), "delete", id)
	a.json = false
	var delMap map[string]any
	if err != nil || json.Unmarshal([]byte(delJSON), &delMap) != nil || delMap["erased"] != true {
		t.Fatalf("page delete --json = %s, %v", delJSON, err)
	}
	if _, err := run(t, a.pageCmd(), "delete", fnOut.ID); err != nil {
		t.Fatalf("page delete: %v", err)
	}
	if list, err := run(t, a.previewCmd(), "list"); err != nil || row.MatchString(list) {
		t.Errorf("preview list after the page is deleted = %v\n%s", err, list)
	}
	// Confirm blobs still exist until pruned.
	if _, err := s.Blob(fnOut.Files[0].Hash); err != nil {
		t.Errorf("blob vanished before prune: %v", err)
	}

	// Verify 101st version refusal through both `page publish` and `bead note --file`,
	// while a fileless comment still stands on a full page.
	ref, err := a.st.PutBlob(ctx, []byte("<!DOCTYPE html><html><body>cap</body></html>"))
	if err != nil {
		t.Fatal(err)
	}
	full, err := a.st.PublishPage(ctx, store.NewPage{Title: "Full", Files: []store.BlobFile{{Hash: ref.Hash, Name: "p.html"}}}, "me")
	if err != nil {
		t.Fatal(err)
	}
	for v := 2; v <= store.MaxPageVersions; v++ {
		if _, err := a.st.PublishPage(ctx, store.NewPage{ID: full.Bead.ID, Files: []store.BlobFile{{Hash: ref.Hash, Name: "p.html"}}}, "me"); err != nil {
			t.Fatalf("v%d: %v", v, err)
		}
	}
	wantCap := "page " + full.Bead.ID + " holds 100 versions, the most it may"
	if _, err := run(t, a.pageCmd(), "publish", "--id", full.Bead.ID, htmlFile); err == nil || !strings.Contains(err.Error(), wantCap) {
		t.Errorf("101st page publish = %v, want %q", err, wantCap)
	}
	if _, err := run(t, a.beadCmd(), "note", full.Bead.ID, "extra file", "--file", htmlFile); err == nil || !strings.Contains(err.Error(), wantCap) {
		t.Errorf("101st bead note --file = %v, want %q", err, wantCap)
	}
	if _, err := run(t, a.beadCmd(), "note", full.Bead.ID, "comment still works"); err != nil {
		t.Errorf("comment on full page via CLI = %v", err)
	}

	// --kind picks the frame by the kind of page, each resolved on its own: the
	// maker's depot has a page frame alone, so a deck is dressed in the deck
	// frame of the yard's line, and its record says it is one.
	yard := a.installFrames(t, "yarddeck", "", map[string]string{"page": brandFrame("Classes: .doc"), "deck": kindFrame("deck", "Classes: .slide")})
	a.env["YARDR_BEAD"] = maker.ID
	a.json = true
	deckOut, err := run(t, a.pageCmd(), "publish", "--page", fragFile, "--title", "A deck", "--kind", "deck")
	a.json = false
	var deckPub pagePublishOut
	if err != nil || json.Unmarshal([]byte(deckOut), &deckPub) != nil || len(deckPub.Files) != 1 || deckPub.Files[0].Framed == nil {
		t.Fatalf("page publish --kind deck = %v\n%s", err, deckOut)
	}
	deckText, err := os.ReadFile(yard["deck"])
	if got := *deckPub.Files[0].Framed; err != nil || got.Pack != "yarddeck" || got.Frame != "frames/deck.html" || got.Kind != "deck" || got.FrameSHA256 != sum256(deckText) || got.Title != "A deck" {
		t.Errorf("the deck's record = %+v, %v, want the yard's deck frame, kind deck", got, err)
	}
	if page, err := os.ReadFile(s.BlobPath(deckPub.Files[0].Hash)); err != nil || source.PageKindOf(page) != "deck" {
		t.Errorf("the published deck reads as a %q, %v", source.PageKindOf(page), err)
	}
	// A deck is refused a slide with no id, named by its place in the file, and
	// a page is not: it has no slides.
	bareFile := filepath.Join(t.TempDir(), "bare.html")
	if err := os.WriteFile(bareFile, []byte("<section class=\"slide\" id=\"s1\"><h2>One</h2></section>\n<section class=\"slide\"><h2>Two</h2></section>\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := run(t, a.pageCmd(), "publish", "--page", bareFile, "--title", "A deck", "--kind", "deck"); err == nil || !strings.Contains(err.Error(), `a slide with no id, slide 2 at line 2 (<section class="slide">)`) {
		t.Errorf("page publish --kind deck of a slide with no id = %v, want slide 2 named\n%s", err, out)
	}
	if out, err := run(t, a.pageCmd(), "publish", "--page", bareFile, "--title", "A page", "--kind", "page"); err != nil {
		t.Errorf("page publish --kind page of the same words = %v\n%s", err, out)
	}
	// Neither line carries a board frame, so a board is dressed in yardr's own,
	// which refuses a lane with no id.
	boardFile := filepath.Join(t.TempDir(), "board.html")
	lane := `<section class="lane" id="a"><h2>One lane</h2><section class="frame phone" id="a-1"><h3>A</h3></section></section>`
	if err := os.WriteFile(boardFile, []byte(lane), 0o644); err != nil {
		t.Fatal(err)
	}
	a.json = true
	boardOut, err := run(t, a.pageCmd(), "publish", "--page", boardFile, "--title", "A board", "--kind", "board")
	a.json = false
	var boardPub pagePublishOut
	if err != nil || json.Unmarshal([]byte(boardOut), &boardPub) != nil || len(boardPub.Files) != 1 || boardPub.Files[0].Framed == nil {
		t.Fatalf("page publish --kind board = %v\n%s", err, boardOut)
	}
	if got := *boardPub.Files[0].Framed; got.Pack != packs.PageFrame || got.Frame != "frames/board.html" || got.Kind != "board" || boardPub.Files[0].PageKind != "board" {
		t.Errorf("the board's record = %+v, kind %q, want yardr's own board frame", got, boardPub.Files[0].PageKind)
	}
	if err := os.WriteFile(boardFile, []byte(strings.Replace(lane, ` id="a"`, "", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := run(t, a.pageCmd(), "publish", "--page", boardFile, "--title", "A board", "--kind", "board"); err == nil || !strings.Contains(err.Error(), `a lane with no id, lane 1 at line 1 (<section class="lane">)`) {
		t.Errorf("page publish --kind board of a lane with no id = %v, want lane 1 named\n%s", err, out)
	}
	a.json = true
	pageOut, err := run(t, a.pageCmd(), "publish", "--page", fragFile, "--title", "A page", "--kind", "page")
	a.json = false
	var pagePub pagePublishOut
	if err != nil || json.Unmarshal([]byte(pageOut), &pagePub) != nil || len(pagePub.Files) != 1 || pagePub.Files[0].Framed == nil ||
		pagePub.Files[0].Framed.Kind != "page" || pagePub.Files[0].Framed.Pack != "webbrand" {
		t.Errorf("page publish --kind page = %v\n%s: want the depot's own page frame, kind page", err, pageOut)
	}
	for _, c := range []struct {
		want string
		args []string
	}{
		{"--kind is the kind of the page --page dresses: give --page with it", []string{"publish", htmlFile, "--kind", "deck"}},
		{`--kind is one of page, deck, board, not "slides"`, []string{"publish", "--page", fragFile, "--title", "T", "--kind", "slides"}},
	} {
		if out, err := run(t, a.pageCmd(), c.args...); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("page %v = %v, want %q\n%s", c.args, err, c.want, out)
		}
	}

	// A comment names one frame of one version, as page show lists them, and
	// keeps its heading and version past a version 2 that drops the frame.
	commentedFile := filepath.Join(t.TempDir(), "board.html")
	board := func(frames string) {
		t.Helper()
		if err := os.WriteFile(commentedFile, []byte(`<!doctype html><head><meta name="yardr:kind" content="board"></head><body>`+frames+`</body>`), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	fileHash := func(path string) string {
		t.Helper()
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return sum256(b)
	}
	pageCLI := func(args ...string) string {
		t.Helper()
		out, err := run(t, a.pageCmd(), args...)
		if err != nil {
			t.Fatalf("page %v = %v\n%s", args, err, out)
		}
		return out
	}
	board(`<section class="frame" id="signup-b"><h3>B: two steps</h3></section>`)
	boardID := strings.TrimSuffix(strings.Fields(pageCLI("publish", commentedFile, "--title", "Sign-up"))[1], ",")
	v1Hash := fileHash(commentedFile)
	for _, want := range []string{"Comment on version 1 (yardr bead note " + boardID + " <text> --at <file hash>#<id>):\n  " + v1Hash + "\n", "    #signup-b  B: two steps\n"} {
		if out := pageCLI("show", boardID); !strings.Contains(out, want) {
			t.Errorf("page show of a board lacks %q:\n%s", want, out)
		}
	}
	if out, err := run(t, a.beadCmd(), "note", boardID, "keep this", "--at", v1Hash+"#signup-b"); err != nil || out != "note on "+boardID+", on B: two steps, version 1\n" {
		t.Errorf("bead note --at = %v\n%s", err, out)
	}
	frames205 := ""
	for i := 1; i <= 205; i++ {
		frames205 += fmt.Sprintf(`<section class="frame" id="f%d"><h3>Frame %d</h3></section>`, i, i)
	}
	board(frames205)
	pageCLI("publish", commentedFile, "--id", boardID)
	shownBoard := pageCLI("show", boardID)
	for _, want := range []string{" on B: two steps, version 1\n    keep this\n", fileHash(commentedFile) + "  first 200 of 205\n", "    #f200  Frame 200\n"} {
		if !strings.Contains(shownBoard, want) {
			t.Errorf("page show of version 2 lacks %q:\n%s", want, shownBoard)
		}
	}
	if strings.Contains(shownBoard, "#f201") || strings.Contains(shownBoard, "#signup-b") {
		t.Errorf("page show of version 2 lists frame 201, or a frame of version 1:\n%s", shownBoard)
	}
	if out, err := run(t, a.beadCmd(), "show", boardID); err != nil || !strings.Contains(out, " on B: two steps, version 1") {
		t.Errorf("bead show of the page does not say what the comment is on: %v\n%s", err, out)
	}
	for _, c := range []struct {
		want string
		args []string
	}{
		{"which is no slide or frame that version 2's file lists", []string{boardID, "x", "--at", fileHash(commentedFile) + "#f201"}},
		{"is in none of its versions", []string{boardID, "x", "--at", deckPub.Files[0].Hash + "#s1"}},
		{"it takes no --file", []string{boardID, "x", "--at", v1Hash + "#signup-b", "--file", htmlFile}},
		{"it takes no --ack", []string{boardID, "--at", v1Hash + "#signup-b", "--ack", "1"}},
	} {
		if out, err := run(t, a.beadCmd(), append([]string{"note"}, c.args...)...); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("bead note %v = %v, want %q\n%s", c.args, err, c.want, out)
		}
	}

	// A page's address is the host the edge gave its row, or why there is none: on
	// a yard connected to an edge, that the edge has not answered yet, with its
	// refusal where it refused, and once it answers, where the page opens.
	_, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	edge := store.Edge{URL: "https://edge.example.net", Key: store.Public(key), Handle: "me", Name: "mac"}
	if err := a.st.SetSetting(ctx, store.EdgeSetting, edge.String(), "me"); err != nil {
		t.Fatal(err)
	}
	addrOut, err := run(t, a.pageCmd(), "publish", htmlFile, "--title", "Addressed")
	if err != nil || !strings.Contains(addrOut, "\n  address: none (no address from the edge yet)\n") {
		t.Fatalf("publish on a yard connected to an edge that has not answered = %v\n%s", err, addrOut)
	}
	addrID := strings.TrimSuffix(strings.Fields(addrOut)[1], ",")
	refusal, host := "the edge refused the report: no room (503)", "p-7.preview.example.net"
	for _, tc := range []struct{ detail, host, want string }{
		{refusal, "", "none (no address from the edge yet; " + refusal + ")"},
		{"", host, "https://" + host + "/"},
	} {
		if _, err := s.UpdatePreview(ctx, store.WatchApp(addrID), store.PreviewUpdate{StateDetail: &tc.detail, Host: &tc.host}); err != nil {
			t.Fatal(err)
		}
		want := "  url: http://127.0.0.1:9123/pages/" + addrID + "\n  address: " + tc.want + "\n"
		if tc.host != "" {
			want = "  url: http://127.0.0.1:9123/pages/" + addrID + "\n  address: " + tc.want + " (you alone)\n"
		}
		if got, err := run(t, a.pageCmd(), "show", addrID); err != nil || !strings.Contains(got, want) {
			t.Errorf("page show with row host %q and detail %q = %v, want %q in:\n%s", tc.host, tc.detail, err, want, got)
		}
	}
	// A publish of the next version, and both commands' JSON, carry the host.
	if got, err := run(t, a.pageCmd(), "publish", "--id", addrID, htmlFile); err != nil || !strings.Contains(got, ", version 2: http://127.0.0.1:9123/pages/"+addrID+"\n  address: https://"+host+"/ (you alone)\n") {
		t.Errorf("publish of a page whose row has a host = %v\n%s", err, got)
	}
	if _, err := run(t, a.pageCmd(), "share", addrID); err != nil {
		t.Fatalf("share addressed page: %v", err)
	}
	if got, err := run(t, a.pageCmd(), "show", addrID); err != nil || !strings.Contains(got, "address: https://"+host+"/ (the yard's members open it too)") {
		t.Errorf("shared page show address words = %v\n%s", err, got)
	}
	if got, err := run(t, a.pageCmd(), "publish", "--id", addrID, htmlFile); err != nil || !strings.Contains(got, ", version 3: http://127.0.0.1:9123/pages/"+addrID+"\n  address: https://"+host+"/ (the yard's members open it too)\n") {
		t.Errorf("publish of a shared page's address words = %v\n%s", err, got)
	}
	a.json = true
	pubJSON, pubErr := run(t, a.pageCmd(), "publish", "--id", addrID, htmlFile)
	showJSON, showErr := run(t, a.pageCmd(), "show", addrID)
	a.json = false
	var addrPub pagePublishOut
	var addrShow keptPageShow
	if pubErr != nil || json.Unmarshal([]byte(pubJSON), &addrPub) != nil || addrPub.Host != host ||
		showErr != nil || json.Unmarshal([]byte(showJSON), &addrShow) != nil || addrShow.Host != host {
		t.Errorf("host in the JSON of publish = %q (%v) and of show = %q (%v)\n%s\n%s", addrPub.Host, pubErr, addrShow.Host, showErr, pubJSON, showJSON)
	}
	// A link is printed whole, with what it opens and how to take it back. The
	// one made first keeps the page linked, so the host given here is the
	// address of the ones after it.
	first, err := a.st.LinkPage(ctx, addrID, 0, 2, "me")
	if err != nil {
		t.Fatal(err)
	}
	linkHost := "s-3.preview.example.net"
	if _, err := s.UpdatePreview(ctx, store.WatchApp(addrID), store.PreviewUpdate{LinkHost: &linkHost}); err != nil {
		t.Fatal(err)
	}
	linkOut := pageCLI("link", addrID)
	links, err := a.st.PageLinks(ctx, addrID)
	if err != nil || len(links) != 2 {
		t.Fatalf("links = %+v, %v", links, err)
	}
	made, day := links[1], time.Now().AddDate(0, 0, 7).Format("2 Jan 2006")
	address, rest, _ := strings.Cut(linkOut, "\n")
	if !regexp.MustCompile(`^https://s-3\.preview\.example\.net/[A-Za-z0-9_-]{43}$`).MatchString(address) ||
		rest != "Anyone who has this address can read page "+addrID+" until "+day+", and can keep a copy.\n"+
			"It is shown this once. Take it back with: yardr page unlink "+addrID+" "+made.ID+"\n" {
		t.Errorf("page link printed:\n%s", linkOut)
	}
	if out := pageCLI("link", addrID, "--version", "2", "--for", "30"); !strings.Contains(out, "can read version 2 of page "+addrID+" until ") {
		t.Errorf("page link --version printed:\n%s", out)
	}
	if out := pageCLI("show", addrID); !strings.Contains(out, "\n  links: 3 (yardr page links "+addrID+")\n") {
		t.Errorf("page show does not say its links:\n%s", out)
	}
	token := address[strings.LastIndex(address, "/")+1:]
	for _, args := range [][]string{{"links"}, {"links", addrID}} {
		if out := pageCLI(args...); strings.Count(out, "\n") != 3 || !strings.Contains(out, first.ID+"  "+addrID+"  current version  by me  until ") ||
			!strings.Contains(out, "  version 2 ") || strings.Contains(out, token) {
			t.Errorf("page %v printed:\n%s", args, out)
		}
	}
	for _, c := range []struct {
		want string
		args []string
	}{
		{"a link to a page stands for 1 to 30 days, not 31", []string{"link", addrID, "--for", "31"}},
		{"has no version 9", []string{"link", addrID, "--version", "9"}},
		{"--version is a version of the page, from 1, not 0", []string{"link", addrID, "--version", "0"}},
		{"the link's id is empty", []string{"unlink", addrID, ""}},
		{"has no link nope that stands", []string{"unlink", addrID, "nope"}},
	} {
		if out, err := run(t, a.pageCmd(), c.args...); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("page %v = %v, want %q\n%s", c.args, err, c.want, out)
		}
	}
	if out := pageCLI("unlink", addrID, made.ID); out != "link "+made.ID+" to page "+addrID+" is taken back\n" {
		t.Errorf("page unlink printed:\n%s", out)
	}
	if out := pageCLI("unlink", addrID); strings.Count(out, "is taken back") != 2 {
		t.Errorf("page unlink of every link printed:\n%s", out)
	}
	if out := pageCLI("links"); out != "no links\n" || strings.Contains(pageCLI("show", addrID), "links:") {
		t.Errorf("page links after the last went printed:\n%s", out)
	}
	// A name an app preview holds is no address of the page that folds to it,
	// whatever host that preview has.
	held, err := a.st.CreateBead(ctx, store.NewBead{Title: "Held", Type: store.TypePage, Stage: store.StagePage}, "me")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.st.AddNotedAs(ctx, held.ID, "version 1", "me", "", store.BlobFile{Hash: ref.Hash, Name: "p.html"}); err != nil {
		t.Fatal(err)
	}
	heldApp := store.WatchApp(held.ID)
	if _, err := a.st.ProposePreview(ctx, store.NewPreview{App: heldApp, Command: "serve", Dir: t.TempDir(), Port: 8080}, "me"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdatePreview(ctx, heldApp, store.PreviewUpdate{Host: &host}); err != nil {
		t.Fatal(err)
	}
	if got, err := run(t, a.pageCmd(), "show", held.ID); err != nil || strings.Contains(got, host) || !strings.Contains(got, "\n  address: none (no address from the edge yet)\n") {
		t.Errorf("page show of a page whose name an app preview holds = %v, want no address in:\n%s", err, got)
	}

	// A page loads nothing from outside itself, so the pictures it names among
	// the files given with it are written into it: a fragment's before it is
	// dressed, so that the kept fragment makes the same page again, and a whole
	// page's before it is put. The files are attached as they are.
	pics := t.TempDir()
	write := func(name, content string) string {
		t.Helper()
		path := filepath.Join(pics, name)
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	blob := func(hash string) string {
		t.Helper()
		b, err := os.ReadFile(s.BlobPath(hash))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	// publish is page publish --json, with what it said on stderr.
	publish := func(args ...string) (pagePublishOut, string) {
		t.Helper()
		cmd := a.pageCmd()
		var warned bytes.Buffer
		cmd.SetErr(&warned)
		a.json = true
		out, err := run(t, cmd, append([]string{"publish"}, args...)...)
		a.json = false
		var res pagePublishOut
		if err != nil || json.Unmarshal([]byte(out), &res) != nil {
			t.Fatalf("page publish %v = %v\n%s", args, err, out)
		}
		return res, warned.String()
	}
	const png, svg = "\x89PNG\r\n\x1a\n a shot", `<svg xmlns="http://www.w3.org/2000/svg" width="8" height="8"/>`
	shot, chart := write("shot.png", png), write("chart.svg", svg)
	pngURI := "data:image/png;base64," + base64.StdEncoding.EncodeToString([]byte(png))
	svgURI := "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte(svg))

	named := write("pictured.html", `<p><img src="shot.png" alt="a shot"></p>`)
	res, warned := publish("--page", named, "--file", shot, "--title", "Pictured")
	if warned != "" || len(res.Files) != 2 || res.Files[0].Framed == nil || res.Files[1].Name != "shot.png" || res.Files[1].Hash != sum256([]byte(png)) {
		t.Fatalf("publish --page with a picture = %+v, warned %q", res.Files, warned)
	}
	page, fragment := blob(res.Files[0].Hash), blob(res.Files[0].Framed.Fragment)
	if !strings.Contains(page, pngURI) || strings.Contains(page, `src="shot.png"`) || fragment != `<p><img src="`+pngURI+`" alt="a shot"></p>` {
		t.Errorf("the dressed page does not hold its picture:\n%s\nfragment: %s", page, fragment)
	}
	frame, err := pack.FrameFor(ctx, a.st, a.cfg.Home, "web", pack.FrameKindPage)
	if err != nil {
		t.Fatal(err)
	}
	if again, err := pack.Dress(frame, []byte(fragment), "Pictured"); err != nil || sum256(again) != res.Files[0].Hash {
		t.Errorf("dressing the kept fragment again made %s, %v; the page is %s", sum256(again), err, res.Files[0].Hash)
	}

	res, warned = publish(write("whole.html", `<!DOCTYPE html><html><body><img src=chart.svg></body></html>`), "--file", chart, "--title", "Whole")
	if warned != "" || len(res.Files) != 2 || res.Files[0].Name != "whole.html" || res.Files[1].Name != "chart.svg" ||
		blob(res.Files[0].Hash) != `<!DOCTYPE html><html><body><img src="`+svgURI+`"></body></html>` {
		t.Errorf("publish of a whole page with a picture = %+v, warned %q", res.Files, warned)
	}

	// A picture no file answers is named, at most five, and the page stands.
	res, warned = publish(write("many.html", `<!DOCTYPE html><html><body><img src="a&#27;b.png"><img src="two.png"><img src="three.png"><img src="four.png"><img src="five.png"><img src="six.png"><img src="https://example.com/shot.png"><img src="shot.png"></body></html>`), "--file", shot, "--title", "Many")
	const many = `7 pictures will not show, since a page loads nothing from outside itself: a\x1bb.png, two.png, three.png, four.png, five.png, and 2 more. Give each with --file.` + "\n"
	if warned != many || res.Version != 1 || !strings.Contains(blob(res.Files[0].Hash), pngURI) {
		t.Errorf("publish with pictures not given warned %q, want %q", warned, many)
	}
	if _, warned = publish(write("one.html", `<!DOCTYPE html><html><body><img src="shot.png"></body></html>`), "--title", "One"); warned != "1 picture will not show, since a page loads nothing from outside itself: shot.png. Give it with --file.\n" {
		t.Errorf("publish with one picture not given warned %q", warned)
	}

	// Two files of one name that the page names are refused, before anything
	// is put: it cannot say which it means.
	other := filepath.Join(t.TempDir(), "shot.png")
	if err := os.WriteFile(other, []byte("\x89PNG\r\n\x1a\n another"), 0o600); err != nil {
		t.Fatal(err)
	}
	kept := len(blobNames(t, s))
	want := "the page names shot.png, and 2 of the files given are called shot.png (" + shot + ", " + other + ")"
	for _, args := range [][]string{
		{"publish", "--page", named, "--title", "Twice", "--file", shot, "--file", other},
		{"publish", write("twice.html", `<!DOCTYPE html><html><body><img src="shot.png"></body></html>`), "--file", shot, "--file", other},
	} {
		if out, err := run(t, a.pageCmd(), args...); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("page %v = %v, want %q\n%s", args, err, want, out)
		}
	}
	if got := len(blobNames(t, s)); got != kept {
		t.Errorf("a refused publish left %d blobs, were %d", got, kept)
	}
	// A page that names neither takes both.
	if res, _ := publish(htmlFile, "--file", shot, "--file", other, "--title", "Both"); len(res.Files) != 3 {
		t.Errorf("publish of two files of one name no page names = %+v", res.Files)
	}

	// Help says both forms of yardr page show.
	helpOut, err := run(t, a.pageCmd(), "--help")
	if err != nil || !strings.Contains(helpOut, "yardr page show") || !strings.Contains(helpOut, "frame") || !strings.Contains(helpOut, "<id>") {
		t.Errorf("page --help missing show forms:\n%s (%v)", helpOut, err)
	}
}

func strconvFormatUint(n uint64) string {
	b, _ := json.Marshal(n)
	return string(b)
}
