package preview

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"yardr.dev/yardr/internal/standin"
	"yardr.dev/yardr/internal/store"
)

// lockedBuffer is a log the link's goroutines may write while a test reads it.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// pageRead is one call of the page server: the page, the path past it, and
// whether it was asked to answer inert.
type pageRead struct {
	page, rest string
	inert      bool
}

// members is a yard with users mapped by address, a kept page cy made, and a
// preview link to a stand-in edge, which sends the owner's requests and the
// members' as the router does (standin.EdgeLink.PreviewFrame). ada is the
// operator, bob and cy plain users, and gone a user whose address stays
// mapped after the yard removes them.
type members struct {
	*yard
	link *standin.EdgeLink
	page string // the kept page's bead
	app  string // its row
	log  *lockedBuffer

	mu    sync.Mutex
	reads []pageRead
}

const membersMapping = "ada@example.com=ada, bob@example.com=bob, cy@example.com=cy, gone@example.com=gone"

func newMembers(t *testing.T) *members {
	t.Helper()
	y := newYard(t)
	ctx := context.Background()
	for _, name := range []string{"bob", "cy", "gone"} {
		_, err := y.st.AddUser(ctx, name, "ada")
		must(t, err)
	}
	must(t, y.st.SetSetting(ctx, store.WebJWTUsersSetting, membersMapping, "ada"))
	m := &members{yard: y, log: &lockedBuffer{}}
	y.sup.Log = slog.New(slog.NewTextHandler(m.log, nil))
	m.page = m.publish(t, "cy")
	m.app = store.WatchApp(m.page)
	y.sup.WithPages(func(w http.ResponseWriter, _ *http.Request, page, rest string, inert bool) {
		m.mu.Lock()
		m.reads = append(m.reads, pageRead{page, rest, inert})
		m.mu.Unlock()
		_, _ = w.Write([]byte("the page"))
	})
	m.link = socketLink(t, y)
	return m
}

// publish keeps a page made for originator and returns its bead.
func (m *members) publish(t *testing.T, originator string) string {
	t.Helper()
	ctx := context.Background()
	ref, err := m.st.PutBlob(ctx, []byte("<!DOCTYPE html><p>kept for "+originator+"</p>"))
	must(t, err)
	pub, err := m.st.PublishPage(ctx, store.NewPage{Title: "kept", For: originator, Files: []store.BlobFile{{Hash: ref.Hash, Name: "p.html"}}}, "ada")
	must(t, err)
	return pub.Bead.ID
}

func (m *members) share(t *testing.T, shared bool) {
	t.Helper()
	_, err := m.st.SharePage(context.Background(), m.page, shared, "ada")
	must(t, err)
}

// deliver sends f down the link and returns the yard's answer.
func (m *members) deliver(t *testing.T, f standin.EdgeFrame) standin.EdgeAnswer {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	a, err := m.link.Deliver(ctx, f)
	if err != nil {
		t.Fatalf("%s %s was not answered: %v", f.Method, f.Path, err)
	}
	return a
}

// read is a member's GET of the page's address, as the edge sends it.
func (m *members) read(t *testing.T, presenter string) standin.EdgeAnswer {
	t.Helper()
	return m.deliver(t, m.link.PreviewFrame(http.MethodGet, m.app, "", presenter, nil))
}

// taken returns the page server's calls so far and forgets them.
func (m *members) taken() []pageRead {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := m.reads
	m.reads = nil
	return out
}

// refused fails t unless a is the 404 a version that does not exist answers,
// and the page server was not asked.
func (m *members) refused(t *testing.T, what string, a standin.EdgeAnswer) {
	t.Helper()
	if a.Status != http.StatusNotFound || string(a.Body) != "404 page not found\n" {
		t.Errorf("%s = %d %q, want the plain 404", what, a.Status, a.Body)
	}
	if got := m.taken(); len(got) != 0 {
		t.Errorf("%s asked the page server %+v, want nothing", what, got)
	}
}

// served fails t unless a is the page server's answer, asked once for the page
// as inert says.
func (m *members) served(t *testing.T, what string, a standin.EdgeAnswer, inert bool) {
	t.Helper()
	if a.Status != http.StatusOK || string(a.Body) != "the page" {
		t.Errorf("%s = %d %q, want the page", what, a.Status, a.Body)
	}
	if got, want := m.taken(), []pageRead{{m.page, "", inert}}; !slices.Equal(got, want) {
		t.Errorf("%s asked the page server %+v, want %+v", what, got, want)
	}
}

// A member asking on the member path for a page that is not shared is
// refused, whatever the edge believed.
func TestMemberPathRefusesAnUnsharedPage(t *testing.T) {
	m := newMembers(t)
	m.refused(t, "bob's read of an unshared page", m.read(t, "bob@example.com"))
}

// A share opens the page to a member on the member path, inert, while the
// owner's path keeps running it; an unshare closes it on the next request,
// whatever the edge was last told.
func TestMemberPathFollowsAShareAndAnUnshare(t *testing.T) {
	m := newMembers(t)
	m.share(t, true)
	m.served(t, "bob's read of a shared page", m.read(t, "bob@example.com"), true)
	m.served(t, "the owner's read", m.read(t, ""), false)
	m.share(t, false)
	m.refused(t, "bob's read after the unshare", m.read(t, "bob@example.com"))
	m.served(t, "the owner's read after the unshare", m.read(t, ""), false)
}

// The member path reads by the rule a device's reads are held to: after an
// unshare a plain member is refused, and the page's originator and an
// operator, members too, still read it.
func TestMemberPathKeepsTheOriginatorAndAnOperatorAfterAnUnshare(t *testing.T) {
	m := newMembers(t)
	m.share(t, true)
	m.share(t, false)
	m.refused(t, "bob, a plain member", m.read(t, "bob@example.com"))
	m.served(t, "cy, the page's originator", m.read(t, "cy@example.com"), true)
	m.served(t, "ada, an operator", m.read(t, "ada@example.com"), true)
}

// A user the yard removed reads nothing on the member path, though their
// address is still mapped, and though they made the page.
func TestMemberPathRefusesARemovedUser(t *testing.T) {
	m := newMembers(t)
	m.page = m.publish(t, "gone")
	m.app = store.WatchApp(m.page)
	m.share(t, true)
	m.served(t, "gone's read before the removal", m.read(t, "gone@example.com"), true)
	must(t, m.st.DeleteUser(context.Background(), "gone", "ada"))
	m.refused(t, "gone's read after the removal", m.read(t, "gone@example.com"))
	m.served(t, "bob's read", m.read(t, "bob@example.com"), true)
}

// An address that maps to no user is refused, and the yard's log says so once,
// naming the page and not the address. A mapped presenter reads as their own
// user and no other: matched without regard to case, bob reads the shared page
// and not cy's private one.
func TestMemberPathMapsThePresenterToItsOwnUser(t *testing.T) {
	m := newMembers(t)
	m.share(t, true)
	m.refused(t, "a stranger's read", m.read(t, "stranger@example.com"))
	logged := m.log.String()
	if n := strings.Count(logged, "maps to no user"); n != 1 || !strings.Contains(logged, m.page) || strings.Contains(logged, "stranger") {
		t.Errorf("the log of an unmapped presenter = %q, want one line naming the page and not the address", logged)
	}

	m.served(t, "bob's read, his address in capitals", m.read(t, "BOB@Example.com"), true)
	private := m.publish(t, "cy")
	f := m.link.PreviewFrame(http.MethodGet, store.WatchApp(private), "", "bob@example.com", nil)
	m.refused(t, "bob's read of cy's private page", m.deliver(t, f))
	f = m.link.PreviewFrame(http.MethodGet, store.WatchApp(private), "", "cy@example.com", nil)
	if a := m.deliver(t, f); a.Status != http.StatusOK {
		t.Errorf("cy's read of the private page cy made = %d %q, want it served", a.Status, a.Body)
	}
}

// A member's request that names no presenter, names one twice or names an
// empty one is refused.
func TestMemberPathRefusesNoPresenterOrTwo(t *testing.T) {
	m := newMembers(t)
	m.share(t, true)
	path := "/member/" + m.app + "/"
	for what, header := range map[string]http.Header{
		"no presenter":  {},
		"two":           {"X-Edge-Presenter": {"bob@example.com", "cy@example.com"}},
		"the same, two": {"X-Edge-Presenter": {"bob@example.com", "bob@example.com"}},
		"an empty one":  {"X-Edge-Presenter": {" "}},
	} {
		m.refused(t, what, m.deliver(t, m.link.Frame(http.MethodGet, path, header, nil, false)))
	}
}

// The member path reads and never writes: a POST or a PUT is refused as any
// other refusal is, and a HEAD is served.
func TestMemberPathServesGetAndHeadAlone(t *testing.T) {
	m := newMembers(t)
	m.share(t, true)
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete} {
		m.refused(t, "a member's "+method, m.deliver(t, m.link.PreviewFrame(method, m.app, "", "bob@example.com", nil)))
	}
	a := m.deliver(t, m.link.PreviewFrame(http.MethodHead, m.app, "", "bob@example.com", nil))
	if got := m.taken(); a.Status != http.StatusOK || len(got) != 1 || !got[0].inert {
		t.Errorf("a member's HEAD = %d and asked %+v, want it served inert", a.Status, got)
	}
}

// The handler answers on /preview/ and /member/ alone: any other path, one
// that only begins like them included, is 404 for a request and for a socket.
// A yardr from before the member path answered every member request so, which
// is what keeps a member from being served by a yard that does not check.
func TestPreviewHandlerAnswers404OffItsTwoPaths(t *testing.T) {
	m := newMembers(t)
	m.share(t, true)
	for _, path := range []string{"/", "/x", "/previewx/" + m.app + "/", "/members/" + m.app + "/", "/member", "/preview", "//preview/" + m.app + "/", "/" + m.app + "/"} {
		m.refused(t, "a request on "+path, m.deliver(t, m.link.Frame(http.MethodGet, path, nil, nil, false)))
		head := openPreviewSocket(t, m.link, path, nil, nil)
		if head.Status != http.StatusNotFound {
			t.Errorf("a socket on %s = %d, want 404", path, head.Status)
		}
	}
}

// A socket on the member path is refused 404, a page's included: a page
// serves no socket, and the member path carries none.
func TestMemberPathRefusesASocket(t *testing.T) {
	m := newMembers(t)
	m.share(t, true)
	header := http.Header{"X-Edge-Presenter": {"bob@example.com"}}
	head := openPreviewSocket(t, m.link, "/member/"+m.app+"/", header, nil)
	if head.Status != http.StatusNotFound {
		t.Fatalf("a member's socket on a page = %+v, want 404", head)
	}
}

// No app is told who reads it: the owner's request reaches an app with no
// presenter, whatever came down the link, and a member's request for an app's
// row is refused before the app sees anything.
func TestAnAppNeverSeesAPresenter(t *testing.T) {
	m := newMembers(t)
	seen := make(chan http.Header, 4)
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen <- r.Header.Clone()
		_, _ = w.Write([]byte("the app"))
	}))
	defer app.Close()
	u, err := url.Parse(app.URL)
	must(t, err)
	port, err := strconv.Atoi(u.Port())
	must(t, err)
	m.propose(t, "demo", "true", port, true)
	m.update(t, "demo", store.PreviewUpdate{State: store.PreviewRunning})

	f := m.link.Frame(http.MethodGet, "/preview/demo/", http.Header{"X-Edge-Presenter": {"bob@example.com"}}, nil, false)
	if a := m.deliver(t, f); a.Status != http.StatusOK {
		t.Fatalf("the owner's request of the app = %d %q", a.Status, a.Body)
	}
	select {
	case h := <-seen:
		if len(h.Values("X-Edge-Presenter")) != 0 {
			t.Errorf("the app was given the presenter %q", h.Values("X-Edge-Presenter"))
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the owner's request never reached the app")
	}
	m.refused(t, "a member's request of an app", m.deliver(t, m.link.PreviewFrame(http.MethodGet, "demo", "", "ada@example.com", nil)))
	select {
	case h := <-seen:
		t.Errorf("a member's request reached the app, with %v", h)
	default:
	}
}
