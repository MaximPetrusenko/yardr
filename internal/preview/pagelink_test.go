package preview

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	bolt "go.etcd.io/bbolt"

	"yardr.dev/yardr/internal/agents"
	"yardr.dev/yardr/internal/standin"
	"yardr.dev/yardr/internal/store"
)

func (m *members) linkTo(t *testing.T, page string, version int) *store.NewPageLink {
	t.Helper()
	l, err := m.st.LinkPage(context.Background(), page, version, 7, "ada")
	must(t, err)
	return l
}

// opens reports whether a GET of token at app's link host is answered with the
// page, and fails on any answer but the page and the one 404.
func (m *members) opens(t *testing.T, app, token string) bool {
	t.Helper()
	a := m.deliver(t, m.link.SharedFrame(http.MethodGet, app, token, nil))
	switch {
	case a.Status == http.StatusOK && string(a.Body) == "the page":
		return true
	case a.Status == http.StatusNotFound && string(a.Body) == "404 page not found\n":
		return false
	}
	t.Fatalf("a link's address answered %d %s", a.Status, a.Body)
	return false
}

// Whoever holds a link's address reads its page, inert, at the version the link
// is for, and with no say of who they are. A token opens its own page alone;
// anything after it, another method and a socket are the 404 of no page, and so
// is a link taken back or whose page is erased. No refusal and no read puts a
// token in the log.
func TestPageLinkOpensItsPageAlone(t *testing.T) {
	t.Parallel()
	m := newMembers(t)
	ctx := context.Background()
	current, pinned := m.linkTo(t, m.page, 0), m.linkTo(t, m.page, 1)
	other := m.publish(t, "cy")

	for _, l := range []*store.NewPageLink{current, pinned} {
		if !m.opens(t, m.app, l.Token) {
			t.Errorf("link %s does not open", l.ID)
		}
	}
	if got, want := m.taken(), []pageRead{{m.page, "", true}, {m.page, "v/1/", true}}; !slices.Equal(got, want) {
		t.Errorf("the page server was asked %+v, want %+v", got, want)
	}
	if a := m.deliver(t, m.link.SharedFrame(http.MethodHead, m.app, current.Token, nil)); a.Status != http.StatusOK {
		t.Errorf("HEAD answered %d", a.Status)
	}
	presented := m.link.Frame(http.MethodGet, "/shared/"+m.app+"/"+current.Token, http.Header{"X-Edge-Presenter": {"gone@example.com"}}, nil, false)
	if a := m.deliver(t, presented); a.Status != http.StatusOK {
		t.Errorf("a request that says who presents it answered %d", a.Status)
	}
	m.taken()

	for name, c := range map[string][2]string{
		"another page's app": {store.WatchApp(other), current.Token},
		"no such app":        {"nope", current.Token},
		"a wrong token":      {m.app, current.Token[1:] + "A"},
		"the link's id":      {m.app, current.ID},
		"no token":           {m.app, ""},
		"a slash after it":   {m.app, current.Token + "/"},
		"a path after it":    {m.app, current.Token + "/v/1/"},
	} {
		if m.opens(t, c[0], c[1]) {
			t.Errorf("%s opened the page", name)
		}
	}
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodOptions} {
		if a := m.deliver(t, m.link.SharedFrame(method, m.app, current.Token, nil)); a.Status != http.StatusNotFound {
			t.Errorf("%s answered %d", method, a.Status)
		}
	}
	if head := openPreviewSocket(t, m.link, "/shared/"+m.app+"/"+current.Token, nil, nil); head.Status == http.StatusSwitchingProtocols {
		t.Error("a socket opened on a link's address")
	}

	_, err := m.st.UnlinkPage(ctx, m.page, pinned.ID, "cy")
	must(t, err)
	if m.opens(t, m.app, pinned.Token) || !m.opens(t, m.app, current.Token) {
		t.Error("taking one link back did not end that one alone")
	}
	must(t, m.st.ErasePage(ctx, m.page, "ada"))
	if m.opens(t, m.app, current.Token) {
		t.Error("a link of an erased page opens")
	}
	if got := m.taken(); len(got) != 1 {
		t.Errorf("the refused requests reached the page server: %+v", got)
	}
	if log := m.log.String(); strings.Contains(log, current.Token) || strings.Contains(log, pinned.Token) {
		t.Errorf("a token is in the log:\n%s", log)
	}
}

// A link that ran out opens nothing on the next request, though no pass has
// reported it and nothing pruned it; the next pass reports its page not linked.
func TestPageLinkRunsOut(t *testing.T) {
	t.Parallel()
	y := newYard(t)
	ctx := context.Background()
	m := &members{yard: y, log: &lockedBuffer{}}
	m.page = m.publish(t, "ada")
	m.app = store.WatchApp(m.page)
	edge := y.connect(t)
	l := m.linkTo(t, m.page, 0)
	y.sup.reportPass(ctx)

	// The record is aged on disk, as the clock is the store's own.
	path := filepath.Join(y.home, "y.db")
	must(t, y.st.Close(ctx))
	db, err := bolt.Open(path, 0o600, nil)
	must(t, err)
	must(t, db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte("page_links"))
		k, raw := b.Cursor().First()
		var rec store.PageLink
		if err := json.Unmarshal(raw, &rec); err != nil {
			return err
		}
		rec.Expires = time.Now().Add(-time.Second)
		raw, err := json.Marshal(rec)
		if err != nil {
			return err
		}
		return b.Put(k, raw)
	}))
	must(t, db.Close())
	y.st, err = store.Open(path, agents.Catalogue())
	must(t, err)
	t.Cleanup(func() { y.st.Close(ctx) })
	y.sup.Store = y.st
	y.sup.WithPages(func(w http.ResponseWriter, _ *http.Request, _, _ string, _ bool) { _, _ = w.Write([]byte("the page")) })
	m.link = socketLink(t, y)
	if m.opens(t, m.app, l.Token) {
		t.Error("a link that ran out opens")
	}
	y.sup.reportPass(ctx)
	if got, want := told(edge), []string{m.app + " page running 0 linked", m.app + " page running 0"}; !slices.Equal(got, want) {
		t.Errorf("the edge was told %q, want %q", got, want)
	}
	if p, err := y.st.GetPreview(ctx, m.app); err != nil || p.LinkHost != "" || p.Host == "" {
		t.Errorf("the page's row = %+v, %v, want its own host and none for links", p, err)
	}
}

// supervise runs the yard's supervisor until the test ends, and waits it out.
func (y *yard) supervise(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); y.sup.Run(ctx) }()
	t.Cleanup(func() { cancel(); <-done })
}

// supervised is a page of ada's on a yard connected to a stand-in edge, with
// its supervisor running.
func supervised(t *testing.T) (*yard, *standin.Edge, string) {
	t.Helper()
	y := newYard(t)
	edge := y.connect(t)
	page := (&members{yard: y}).publish(t, "ada")
	y.supervise(t)
	return y, edge, page
}

// A link's address is the host the edge gives the page's links, and the token.
// The page is reported linked with its first link, once, and not linked after
// its last ended.
func TestMakePageLinkWaitsForItsHost(t *testing.T) {
	t.Parallel()
	y, edge, page := supervised(t)
	ctx, app := context.Background(), store.WatchApp(page)
	make := func() (*store.PageLink, *url.URL) {
		t.Helper()
		l, address, err := MakePageLink(ctx, y.st, page, 0, 7, "ada")
		must(t, err)
		u, err := url.Parse(address)
		must(t, err)
		if got, err := y.st.OpenPageLink(ctx, page, strings.TrimPrefix(u.Path, "/")); err != nil || got.ID != l.ID || u.Scheme != "https" {
			t.Errorf("the address %s opens %+v, %v", address, got, err)
		}
		return l, u
	}
	linked := func() (out []bool) {
		for _, r := range edge.State().PreviewReports {
			if n := len(out); r.App == app && (n == 0 || out[n-1] != r.Linked) {
				out = append(out, r.Linked)
			}
		}
		return out
	}
	eventually := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(10 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("never: %s; the edge was told linked %v", what, linked())
			}
		}
	}
	first, u := make()
	if _, again := make(); u.Host != "s-1."+standin.PreviewBaseDefault || again.Host != u.Host {
		t.Errorf("the links' hosts are %s and %s", u.Host, again.Host)
	}
	_, err := y.st.UnlinkPage(ctx, page, first.ID, "ada")
	must(t, err)
	_, err = y.st.UnlinkPage(ctx, page, "", "ada")
	must(t, err)
	eventually("the page is told not linked", func() bool { got := linked(); return !got[len(got)-1] })
	if _, u := make(); u.Host != "s-2."+standin.PreviewBaseDefault {
		t.Errorf("after the last link ended, a new one's host is %s, want a new one", u.Host)
	}
	if got := linked(); !slices.Equal(got, []bool{true, false, true}) && !slices.Equal(got, []bool{false, true, false, true}) {
		t.Errorf("the edge was told linked %v", got)
	}
}

// Where no host comes, no address is answered and no link stands, and the
// error says why: no edge, an edge that gives none, or the edge's refusal,
// which ends the wait. A refusal from before the link does not end it.
func TestMakePageLinkTakesBackALinkWithNoAddress(t *testing.T) {
	// Sequential: the wait is the package's.
	wait := LinkHostWait
	t.Cleanup(func() { LinkHostWait = wait })
	y, edge, page := supervised(t)
	ctx := context.Background()
	noLinks := func(after string) {
		t.Helper()
		if links, err := y.st.PageLinks(ctx, ""); err != nil || len(links) != 0 {
			t.Errorf("%s left %+v, %v", after, links, err)
		}
	}
	all, err := y.st.Settings(ctx)
	must(t, err)
	behave := func(noHost bool, refuse int) {
		edge.Behave(func(b *standin.EdgeBehaviour) {
			b.NoLinkHost, b.PreviewRefuse, b.PreviewReason = noHost, refuse, "no previews here"
		})
	}
	// refusedBefore waits for the refusal of the page without a link, which
	// then stands on its row as the next link is made.
	refusedBefore := func() {
		t.Helper()
		waitFor(t, "the refusal of the page without a link", func() bool {
			p, err := y.st.GetPreview(ctx, store.WatchApp(page))
			return err == nil && p.StateDetail == "the edge refused the report: no previews here (403)"
		})
	}

	// A command that is ended as it waits takes its link back.
	behave(true, 0)
	ended, stop := context.WithTimeout(ctx, 100*time.Millisecond)
	defer stop()
	if _, _, err := MakePageLink(ended, y.st, page, 0, 7, "ada"); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("MakePageLink under a context that ended = %v", err)
	}
	noLinks("the ended command")

	// Only an edge that gives no address is waited out. A refusal has an hour
	// and a fuse far under it, so it is told only by ending the wait.
	const never = time.Hour
	for _, c := range []struct {
		name string
		wait time.Duration
		set  func()
		want string
	}{
		{"no edge", never, func() { must(t, y.st.SetSetting(ctx, store.EdgeSetting, "", "ada")) }, "this yard is connected to no edge"},
		{"an edge that gives no address", 300 * time.Millisecond, func() {
			must(t, y.st.SetSetting(ctx, store.EdgeSetting, all[store.EdgeSetting], "ada"))
		}, "the edge gave no address for the page's links in 300ms"},
		{"a refusing edge", never, func() {
			behave(false, http.StatusForbidden)
			// Told afresh: the edge took the last link's report, and where no
			// pass ran since that link ended, the next link's is the same one.
			y.sup.LinkUp()
		}, "no previews here"},
		{"an edge that refused the page before", never, refusedBefore, "no previews here"},
	} {
		c.set()
		LinkHostWait = c.wait
		fused, stop := context.WithTimeout(ctx, 30*time.Second)
		l, address, err := MakePageLink(fused, y.st, page, 0, 7, "ada")
		stop()
		if err == nil || !strings.Contains(err.Error(), c.want) || l != nil || address != "" {
			t.Errorf("%s: MakePageLink = %+v, %q, %v, want %q", c.name, l, address, err, c.want)
		}
		noLinks(c.name)
	}

	// The edge takes the page again, and the old refusal still stands.
	refusedBefore()
	behave(false, 0)
	LinkHostWait = wait
	if _, address, err := MakePageLink(ctx, y.st, page, 0, 7, "ada"); err != nil || address == "" {
		t.Errorf("MakePageLink past an old refusal = %q, %v", address, err)
	}
}

// The code card that shows a link's address is taken back by the yard after
// its time, and shows the address no more; the link stands.
func TestPageLinkCardIsTakenBack(t *testing.T) {
	// Sequential: the hold is the package's.
	hold := linkCardHold
	linkCardHold = 300 * time.Millisecond
	t.Cleanup(func() { linkCardHold = hold })
	y, _, page := supervised(t)
	ctx := context.Background()
	work, err := y.st.CreateBead(ctx, store.NewBead{Title: "work"}, "ada")
	must(t, err)
	rec := &store.Carry{Bead: work.ID, Actor: "ada", Argv: []string{"page", "link", page}}
	result, failure := CarryPageLink(ctx, y.st, rec, y.sup.Log)
	if failure != "" {
		t.Fatal(failure)
	}
	var card store.ResolvedAsk
	for end := time.Now().Add(10 * time.Second); card.State != store.AskTakenBack; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("the card is never taken back: %+v", card)
		}
		notes, err := y.st.Notes(ctx, work.ID)
		must(t, err)
		card = store.ResolveAsks(notes, time.Now())[0]
	}
	if _, err := y.st.LoginCode(ctx, work.ID, card.Note.Seq, "ada"); !errors.Is(err, store.ErrLoginCodeGone) {
		t.Errorf("LoginCode of the card taken back = %v", err)
	}
	links, err := y.st.PageLinks(ctx, page)
	if err != nil || len(links) != 1 || !strings.Contains(result, "link "+links[0].ID+" to page "+page) {
		t.Errorf("links = %+v, %v; the card reads %q", links, err, result)
	}
}
