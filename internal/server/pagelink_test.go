package server

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"yardr.dev/yardr/internal/agents"
	"yardr.dev/yardr/internal/config"
	"yardr.dev/yardr/internal/edgelink"
	"yardr.dev/yardr/internal/preview"
	"yardr.dev/yardr/internal/rpc"
	"yardr.dev/yardr/internal/standin"
	"yardr.dev/yardr/internal/store"
)

type logBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *logBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *logBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// versionPages stands in for internal/web's page handler, which this package
// cannot import: it says which version it is asked for and whether inert. The
// headers a link's page has are held in internal/web's own test.
func versionPages(st store.API, _ string, _ *slog.Logger) preview.PageServer {
	return func(w http.ResponseWriter, r *http.Request, page, rest string, inert bool) {
		notes, err := st.Notes(r.Context(), page)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		fmt.Fprintf(w, "inert %v, of %d versions: %q", inert, len(notes), rest)
	}
}

// pageLinkYard is a running server connected to a stand-in edge, with the
// operator jo, the user ada, the yardmaster, a bead of work and a page.
type pageLinkYard struct {
	c          *config.Config
	cl         *rpc.Client
	edge       *standin.Edge
	link       *standin.EdgeLink
	log        *logBuffer
	stop       func()
	work, page string
}

func newPageLinkYard(t *testing.T) *pageLinkYard {
	t.Helper()
	edge, err := standin.NewEdge()
	if err != nil {
		t.Fatal(err)
	}
	// Plain http on loopback, which the supervisor's client needs no
	// certificate for.
	srv := httptest.NewServer(edge)
	t.Cleanup(srv.Close)
	linkTest = func(l *edgelink.Link) { l.Backoff, l.BackoffMax = 10*time.Millisecond, 20*time.Millisecond }
	t.Cleanup(func() { linkTest = nil })
	y := &pageLinkYard{c: home(t), edge: edge, log: &logBuffer{}}
	edgeYard(t, y.c, edge, srv, true)
	y.start(t)
	ctx := context.Background()
	if _, err := y.cl.AddUser(ctx, "ada", "jo"); err != nil {
		t.Fatal(err)
	}
	if _, err := y.cl.PutCrew(ctx, store.CrewMember{Name: "yardmaster", Runner: "herdr", Dir: t.TempDir()}, "jo"); err != nil {
		t.Fatal(err)
	}
	b, err := y.cl.CreateBead(ctx, store.NewBead{Title: "the work"}, "yardmaster")
	if err != nil {
		t.Fatal(err)
	}
	y.work = b.ID
	y.page = y.publish(t, "", "version one")
	return y
}

// start runs the server, and waits for its preview link at the edge.
func (y *pageLinkYard) start(t *testing.T) {
	t.Helper()
	done, cancel := startStoppable(t, &runner{c: y.c, pages: versionPages, log: slog.New(slog.NewTextHandler(y.log, &slog.HandlerOptions{Level: slog.LevelDebug}))})
	y.cl = rpc.NewClient(y.c.Socket())
	y.stop = func() {
		y.cl.Close(context.Background())
		cancel()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Fatal("the server did not stop")
		}
	}
	for deadline := time.After(10 * time.Second); ; {
		select {
		case l := <-y.edge.Links():
			if l.Header.Get("Yardr-Link-Role") == "preview" {
				y.link = l
				return
			}
		case <-deadline:
			t.Fatal("the server's preview link never came up at the edge")
		}
	}
}

func (y *pageLinkYard) publish(t *testing.T, id, text string) string {
	t.Helper()
	ctx := context.Background()
	ref, err := y.cl.PutBlob(ctx, []byte("<!DOCTYPE html><p>"+text+"</p>"))
	if err != nil {
		t.Fatal(err)
	}
	p := store.NewPage{ID: id, Files: []store.BlobFile{{Hash: ref.Hash, Name: "p.html"}}}
	if id == "" {
		p.Title = "September"
	}
	pub, err := y.cl.PublishPage(ctx, p, "jo")
	if err != nil {
		t.Fatal(err)
	}
	return pub.Bead.ID
}

var linkAddress = regexp.MustCompile(`^https://s-\d+\.` + regexp.QuoteMeta(standin.PreviewBaseDefault) + `/([A-Za-z0-9_-]{43})$`)

// open is a GET of address as the edge sends it down the preview link.
func (y *pageLinkYard) open(t *testing.T, address string) standin.EdgeAnswer {
	t.Helper()
	m := linkAddress.FindStringSubmatch(address)
	if m == nil {
		t.Fatalf("the address %q is no host of the edge's and a token it passes on", address)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	a, err := y.link.Deliver(ctx, y.link.SharedFrame(http.MethodGet, store.WatchApp(y.page), m[1], nil))
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// shows checks that address answers the page inert, as text says it.
func (y *pageLinkYard) shows(t *testing.T, address, text string) {
	t.Helper()
	if a := y.open(t, address); a.Status != http.StatusOK || string(a.Body) != "inert true, "+text {
		t.Errorf("the link answered %d %s, want the inert page %s", a.Status, a.Body, text)
	}
}

// keepsNo stops the server and reads its whole store, free pages and all, its
// other files and its log for each address's token.
func (y *pageLinkYard) keepsNo(t *testing.T, addresses ...string) {
	t.Helper()
	y.stop()
	held := map[string][]byte{"the server's log": []byte(y.log.String())}
	err := filepath.WalkDir(y.c.Home, func(path string, d os.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		held[path], err = os.ReadFile(path)
		return err
	})
	if err != nil || len(held[y.c.DBPath()]) == 0 {
		t.Fatalf("the store was not read: %v", err)
	}
	for _, address := range addresses {
		token := linkAddress.FindStringSubmatch(address)[1]
		for where, b := range held {
			if bytes.Contains(b, []byte(token)) {
				t.Errorf("the token of an address is in %s", where)
			}
		}
	}
}

// A link made as the command makes it opens its page over the edge's link,
// inert: the current version, or the one it names whatever is
// published after. Taken back, it is a 404 at once, and so is the last one once
// the page is erased. Its token is in no store, event or log.
func TestPageLinkOverTheEdge(t *testing.T) {
	y := newPageLinkYard(t)
	ctx := context.Background()
	link := func(version int) (*store.PageLink, string) {
		t.Helper()
		l, address, err := preview.MakePageLink(ctx, y.cl, y.page, version, 7, "jo")
		if err != nil {
			t.Fatal(err)
		}
		return l, address
	}
	_, current := link(0)
	pinned, one := link(1)
	y.shows(t, current, `of 1 versions: ""`)
	y.publish(t, y.page, "version two")
	y.shows(t, current, `of 2 versions: ""`)
	y.shows(t, one, `of 2 versions: "v/1/"`)
	if _, err := y.cl.UnlinkPage(ctx, y.page, pinned.ID, "ada"); err != nil {
		t.Fatal(err)
	}
	if a := y.open(t, one); a.Status != http.StatusNotFound {
		t.Errorf("a link taken back answered %d", a.Status)
	}
	if err := y.cl.ErasePage(ctx, y.page, "jo"); err != nil {
		t.Fatal(err)
	}
	if a := y.open(t, current); a.Status != http.StatusNotFound {
		t.Errorf("a link of an erased page answered %d", a.Status)
	}
	y.keepsNo(t, current, one)
}

// asks are the asks on the work, by seq.
func (y *pageLinkYard) asks(t *testing.T) []store.ResolvedAsk {
	t.Helper()
	notes, err := y.cl.Notes(context.Background(), y.work)
	if err != nil {
		t.Fatal(err)
	}
	return store.ResolveAsks(notes, time.Now())
}

// approve has the yardmaster propose a link and jo approve it, and returns what
// the run card reads once the server carried it out.
func (y *pageLinkYard) approve(t *testing.T) string {
	t.Helper()
	ctx := context.Background()
	seq, err := y.cl.AddAsk(ctx, y.work, store.Ask{Question: "Link the page?", To: "jo", Context: []string{"a reader outside asked"},
		Run: &store.AskRun{Argv: []string{"page link " + y.page + " --for 3"}}}, "yardmaster")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := y.cl.ApproveAsk(ctx, y.work, seq, "jo", true, nil, 0); err != nil {
		t.Fatal(err)
	}
	var lines string
	waitFor(t, "the approved link to be carried out", func() bool {
		for _, r := range y.asks(t) {
			if r.Note.Seq == seq {
				lines = strings.Join(r.Lines(agents.Catalogue()), "\n")
			}
		}
		return !strings.Contains(lines, "being carried out") && !strings.Contains(lines, "to be carried out")
	})
	return lines
}

// codeCard is the newest code card on the work and the address it shows jo.
func (y *pageLinkYard) codeCard(t *testing.T) (store.ResolvedAsk, string) {
	t.Helper()
	var card store.ResolvedAsk
	for _, r := range y.asks(t) {
		if r.Ask.ShowsCode {
			card = r
		}
	}
	var address string
	waitFor(t, "the code card to show the address", func() bool {
		code, err := y.cl.LoginCode(context.Background(), y.work, card.Note.Seq, "jo")
		if err == nil {
			address = code.Code
		}
		return err == nil
	})
	return card, address
}

// A link a crew member proposes is made once the operator approves it, and its
// address stands on a code card for them alone: not for another user, not after
// Done, and not after the server started again, while the link stands. The run
// card names the link and never the address, whose token the yard keeps nowhere.
func TestPageLinkOnACard(t *testing.T) {
	y := newPageLinkYard(t)
	ctx := context.Background()
	gone := func(what string, seq uint64, who string) {
		t.Helper()
		if code, err := y.cl.LoginCode(ctx, y.work, seq, who); err == nil || !strings.Contains(err.Error(), "The yard no longer holds what this card showed.") {
			t.Errorf("LoginCode %s = %+v, %v", what, code, err)
		}
	}
	lines := y.approve(t)
	card, first := y.codeCard(t)
	links, err := y.cl.PageLinks(ctx, y.page)
	if err != nil || len(links) != 1 || links[0].By != "jo" {
		t.Fatalf("links = %+v, %v", links, err)
	}
	if !strings.Contains(lines, "yardr page unlink "+y.page+" "+links[0].ID) || strings.Contains(lines, "https://") {
		t.Errorf("the run card reads:\n%s", lines)
	}
	if a := card.Ask; a.To != "jo" || card.Note.Author != "yard" || a.Question != "Copy the link to page "+y.page || a.Options[0].Label != "Done" ||
		!strings.Contains(strings.Join(a.Context, "\n"), "If your phone shows no address here, do not press Done there") {
		t.Errorf("the code card is %+v by %s", a, card.Note.Author)
	}
	y.shows(t, first, `of 1 versions: ""`)
	gone("by another user", card.Note.Seq, "ada")
	if err := y.cl.AnswerAsk(ctx, y.work, card.Note.Seq, 1, "", "jo", false, nil, 0); err != nil {
		t.Fatal(err)
	}
	gone("after Done", card.Note.Seq, "jo")
	y.shows(t, first, `of 1 versions: ""`)

	y.approve(t)
	card, second := y.codeCard(t)
	y.stop()
	y.start(t)
	gone("after the server started again", card.Note.Seq, "jo")
	y.shows(t, second, `of 1 versions: ""`)
	y.keepsNo(t, first, second)
}

// Where the edge names no host for links, the run card reads failed, no code
// card is asked and no link stands.
func TestPageLinkCardWithNoAddressFails(t *testing.T) {
	wait := preview.LinkHostWait
	preview.LinkHostWait = 100 * time.Millisecond
	t.Cleanup(func() { preview.LinkHostWait = wait })
	y := newPageLinkYard(t)
	y.edge.Behave(func(b *standin.EdgeBehaviour) { b.NoLinkHost = true })
	if lines := y.approve(t); !strings.Contains(lines, "failed") || !strings.Contains(lines, "the edge gave no address for the page's links") {
		t.Errorf("the run card reads:\n%s", lines)
	}
	if asks := y.asks(t); len(asks) != 1 {
		t.Errorf("%d asks stand, want the run ask alone", len(asks))
	}
	if links, err := y.cl.PageLinks(context.Background(), ""); err != nil || len(links) != 0 {
		t.Errorf("links = %+v, %v", links, err)
	}
}
