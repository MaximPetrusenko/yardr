package rpc

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"yardr.dev/yardr/internal/peer"
	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/testload"
)

// watchedPane is a screen reader whose every pane shows the frames the test
// sends. With err it refuses the watch, as one herdr will not show.
type watchedPane struct {
	userScreenReader
	frames chan store.ScreenFrame
	err    error
}

func (p *watchedPane) Watch(ctx context.Context, _ map[string]any) (<-chan store.ScreenFrame, error) {
	if p.err != nil {
		return nil, p.err
	}
	out := make(chan store.ScreenFrame)
	go func() {
		defer close(out)
		f := store.ScreenFrame{Bytes: "Zmlyc3Q=", Cols: 400, Rows: 120, Full: true}
		for {
			select {
			case out <- f:
			case <-ctx.Done():
				return
			}
			if f.Ended != "" {
				return
			}
			select {
			case f = <-p.frames:
			case <-ctx.Done():
				return
			}
		}
	}()
	return out, nil
}

// screenYard is a pairing yard, whose operator is jo, with the crew member
// yardmaster live in pane p1 and the session sess of a bead in pane p2.
func screenYard(t *testing.T, beat time.Duration) (y *pairYard, pane *watchedPane, sess string) {
	t.Helper()
	ctx := context.Background()
	y = newPairYard(t)
	y.u.api.beat = beat
	pane = &watchedPane{frames: make(chan store.ScreenFrame)}
	y.st.SetScreenReader(pane)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	_, err := y.st.PutCrew(ctx, store.CrewMember{Name: "yardmaster", Runner: "herdr", Config: map[string]any{"kind": "claude"}}, "jo")
	must(err)
	must(y.st.CrewStartedFor(ctx, "yardmaster", "", map[string]any{"pane": "p1"}))
	must(y.st.PutGroup(ctx, store.Group{Name: "builders", Runner: "herdr", Limit: 3}, "jo"))
	b, err := y.st.CreateBead(ctx, store.NewBead{Title: "Paint the shed"}, "jo")
	must(err)
	s, err := y.st.Claim(ctx, b.ID, "builders", "new", "jo")
	must(err)
	must(y.st.MarkRunning(ctx, s.ID, map[string]any{"pane": "p2"}))
	return y, pane, s.ID
}

// screenLines are the lines of an open screen stream, closed at its end.
type screenLines <-chan string

func linesOf(r io.Reader) screenLines {
	lines := make(chan string, 1024)
	go func() {
		defer close(lines)
		br := bufio.NewReader(r)
		for {
			line, err := br.ReadString('\n')
			if err != nil {
				return
			}
			lines <- strings.TrimSpace(line)
		}
	}()
	return lines
}

// next is the next line that is a beat or is not, as asked, "" at the end.
func (l screenLines) next(t *testing.T, beat bool) string {
	t.Helper()
	late := time.After(testload.Scale(10 * time.Second))
	for {
		select {
		case line := <-l:
			var got screenLine
			if line != "" && json.Unmarshal([]byte(line), &got) != nil {
				t.Fatalf("a line that is no JSON: %q", line)
			}
			if line == "" || beat == (got.Frame == "" && got.Ended == "") {
				return line
			}
		case <-late:
			t.Fatal("the stream neither sent the line nor ended")
		}
	}
}

// openPlainScreen opens the screen of session as a device of user with a token.
func openPlainScreen(t *testing.T, y *pairYard, user, session string) screenLines {
	t.Helper()
	d, err := y.st.AddDevice(context.Background(), user, "phone", "jo")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, y.base+"/user/screen?session="+session, nil)
	req.Header.Set("Authorization", "Bearer "+d.Token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "application/x-ndjson" {
		t.Fatalf("the plain stream = %s %v", resp.Status, resp.Header)
	}
	return linesOf(resp.Body)
}

// openSealedScreen is openPlainScreen for a device paired with a channel key, over the
// link, marked long-lived.
func openSealedScreen(t *testing.T, y *pairYard, user, session string) screenLines {
	t.Helper()
	marked := bindFor(E2EStreamLongLived, true)
	s, _, cancel, _ := newE2EDevice(t, y, user, "phone").openStream(t, http.MethodGet, "/user/screen?session="+session, marked, marked)
	t.Cleanup(cancel)
	if status, header := s.readHead(); status != http.StatusOK || header.Get("Content-Type") != "application/x-ndjson" {
		t.Fatalf("the sealed stream = %d %v", status, header)
	}
	pr, pw := io.Pipe()
	go func() {
		defer pw.Close()
		_, _ = pw.Write(s.plain)
		for {
			msg, err := s.reader.ReadMessage()
			if err != nil {
				return
			}
			plain, _, err := s.opener.Open(msg)
			if err != nil {
				t.Errorf("a stream record does not open: %v", err)
				return
			}
			_, _ = pw.Write(plain)
		}
	}()
	return linesOf(pr)
}

var waysToOpen = map[string]func(*testing.T, *pairYard, string, string) screenLines{"plain": openPlainScreen, "sealed": openSealedScreen}

// A device that may no longer watch, removed or its user made a member, has
// its stream closed without a word: by the next beat on a pane that stands
// still, and before the next frame on one that moves.
func TestScreenStreamEndsWithItsCaller(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for way, open := range waysToOpen {
		for change, apply := range map[string]func(*pairYard) error{
			"device removed": func(y *pairYard) error {
				_, err := y.st.RemoveDevice(ctx, "jo", "phone", "jo")
				return err
			},
			"operator made a member": func(y *pairYard) error {
				if err := y.st.SetSetting(ctx, store.OperatorSetting, "sam", "jo"); err != nil {
					return err
				}
				_, err := y.st.SetUser(ctx, "jo", map[string]string{store.UserRole: store.RoleMember}, "sam")
				return err
			},
		} {
			for pane, beat := range map[string]time.Duration{"still": 20 * time.Millisecond, "moving": time.Hour} {
				t.Run(way+", "+change+", "+pane, func(t *testing.T) {
					t.Parallel()
					y, shown, _ := screenYard(t, beat)
					lines := open(t, y, "jo", "yardmaster")
					if got := lines.next(t, false); got != `{"at":0,"cols":400,"rows":120,"full":true,"frame":"Zmlyc3Q="}` {
						t.Fatalf("the first line = %s", got)
					}
					shown.frames <- store.ScreenFrame{Bytes: "K/8=", Cols: 400, Rows: 120}
					if got := lines.next(t, false); !strings.HasPrefix(got, `{"at":`) || !strings.HasSuffix(got, `,"frame":"K/8="}`) {
						t.Fatalf("a change = %s, want its time and its frame alone", got)
					}
					if pane == "still" {
						if got := lines.next(t, true); !strings.HasPrefix(got, `{"at":`) || strings.Contains(got, ",") {
							t.Fatalf("the beat = %s, want its time alone", got)
						}
					}
					if err := apply(y); err != nil {
						t.Fatal(err)
					}
					if pane == "moving" {
						shown.frames <- store.ScreenFrame{Bytes: "bGF0ZQ=="}
					}
					if got := lines.next(t, false); got != "" {
						t.Errorf("after the change came %s, want the stream closed without a word", got)
					}
				})
			}
		}
	}
}

// The stream says why it ended where the yard knows: the pane closed, the
// session ended, or a crew member's name leads to another pane.
func TestScreenStreamSaysTheEnd(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	moved := `{"ended":"the session ended or has another pane"}`
	for _, c := range []struct {
		name, want string
		crew       bool
		end        func(*pairYard, *watchedPane, string) error
	}{
		{"the pane closed", `{"ended":"the pane closed"}`, true, func(_ *pairYard, p *watchedPane, _ string) error {
			p.frames <- store.ScreenFrame{Ended: "terminal t1 exited"}
			return nil
		}},
		{"the session ended", moved, false, func(y *pairYard, _ *watchedPane, sess string) error {
			return y.st.EndSession(ctx, sess, "died", "the runner went away")
		}},
		{"a crew member's new pane", moved, true, func(y *pairYard, _ *watchedPane, _ string) error {
			return y.st.CrewStartedFor(ctx, "yardmaster", "", map[string]any{"pane": "p9"})
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			y, pane, session := screenYard(t, 20*time.Millisecond)
			sess := session
			if c.crew {
				session = "yardmaster"
			}
			lines := openPlainScreen(t, y, "jo", session)
			lines.next(t, false)
			if err := c.end(y, pane, sess); err != nil {
				t.Fatal(err)
			}
			if got := lines.next(t, false); got != c.want {
				t.Errorf("the last line = %s, want %s", got, c.want)
			}
			if line, open := <-lines; open {
				t.Errorf("after the end came %q", line)
			}
		})
	}
}

// What keeps a screen from opening is an ordinary refusal, never a 200: who
// asks, which session, and how many are open.
func TestScreenStreamIsRefused(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	y, pane, _ := screenYard(t, time.Hour)
	token := func(user, name string) string {
		t.Helper()
		d, err := y.st.AddDevice(ctx, user, name, "jo")
		if err != nil {
			t.Fatal(err)
		}
		return d.Token
	}
	jo, sam := token("jo", "phone"), token("sam", "phone")
	bead, err := y.st.CreateBead(ctx, store.NewBead{Title: "Test the shed"}, "jo")
	if err != nil {
		t.Fatal(err)
	}
	script, err := y.st.Claim(ctx, bead.ID, "builders", "new", "jo")
	if err == nil {
		err = y.st.MarkRunning(ctx, script.ID, map[string]any{"pid": 4343, "log": "gate.log"})
	}
	if err != nil {
		t.Fatal(err)
	}
	h := y.u.Handler()
	get := func(token, session, from string) *httptest.ResponseRecorder {
		// A request that is wrongly let in ends rather than hang the test.
		ctx, cancel := context.WithTimeout(ctx, testload.Scale(2*time.Second))
		defer cancel()
		r := httptest.NewRequestWithContext(ctx, http.MethodGet, "/user/screen?session="+session, nil)
		r.RemoteAddr = from
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	notThere := errors.New("herdr does not show its pane: terminal target p1 not found")
	for _, c := range []struct {
		name, token, session, from string
		err                        error
		status                     int
		says                       string
	}{
		{"no token", "", "yardmaster", onTheMachine, nil, 401, "Unauthorized"},
		{"a user who is no operator", sam, "yardmaster", onTheMachine, nil, 404, "404 page not found"},
		{"in the clear from another machine", jo, "yardmaster", elsewhere, nil, 403, "a session's screen is taken over https only"},
		{"an unknown name", jo, "nobody", onTheMachine, nil, 404, "session nobody"},
		{"no name", jo, "", onTheMachine, nil, 404, "not found"},
		{"a session with no pane", jo, script.ID, onTheMachine, nil, 409, "has no pane"},
		{"a pane herdr does not have", jo, "yardmaster", onTheMachine, notThere, 409, "not found"},
		{"the ninth watcher", jo, "yardmaster", onTheMachine, store.ErrWatchesFull, 503, "as many panes are being watched"},
	} {
		pane.err = c.err
		w := get(c.token, c.session, c.from)
		if w.Code != c.status || !strings.Contains(w.Body.String(), c.says) || w.Code == 503 && w.Header().Get("Retry-After") == "" {
			t.Errorf("%s = %d %s, want %d saying %q", c.name, w.Code, w.Body, c.status, c.says)
		}
	}
	pane.err = nil

	// The events and the screens of a device are one count.
	u, caller := y.u, &Caller{User: "jo", SaidBy: "phone"}
	for range StreamsPerCredential {
		release, ok := u.holdStream(httptest.NewRecorder(), caller)
		if !ok {
			t.Fatal("a stream within the bound is refused")
		}
		defer release()
	}
	for _, path := range []string{"/user/screen?session=yardmaster", "/user/events"} {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		r.RemoteAddr = onTheMachine
		r.Header.Set("Authorization", "Bearer "+jo)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusServiceUnavailable || w.Header().Get("Retry-After") == "" || !strings.Contains(w.Body.String(), "too many streams") {
			t.Errorf("the seventeenth stream, %s = %d %s, want 503", path, w.Code, w.Body)
		}
	}
}

// On the socket the stream is held to SessionScreen's class: a person's
// terminal opens it, and an agent's pane is refused in that call's words.
func TestScreenStreamOnTheSocket(t *testing.T) {
	t.Parallel()
	y, pane, sess := screenYard(t, time.Hour)
	me, err := peer.Describe(os.Getpid())
	if err != nil {
		t.Skipf("the OS does not describe this process: %v", err)
	}
	h := Handler(y.st, nil)
	get := func(ctx context.Context) *httptest.ResponseRecorder {
		// A caller wrongly let in fails the test rather than hang it.
		ctx, cancel := context.WithTimeout(ctx, testload.Scale(2*time.Second))
		defer cancel()
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequestWithContext(ctx, http.MethodGet, "/screen?session=yardmaster", nil))
		return w
	}
	ctx := store.WithCaller(context.Background(), os.Getpid())
	go func() { pane.frames <- store.ScreenFrame{Ended: "terminal t1 exited"} }()
	if w := get(ctx); w.Code != http.StatusOK || !bytes.HasSuffix(w.Body.Bytes(), []byte("\"frame\":\"Zmlyc3Q=\"}\n{\"ended\":\"the pane closed\"}\n")) {
		t.Errorf("the socket's stream = %d %s", w.Code, w.Body)
	}
	// The bead's next session runs in this process's own pane.
	setup := context.Background()
	if err := y.st.EndSession(setup, sess, "died", "the runner went away"); err != nil {
		t.Fatal(err)
	}
	beads, err := y.st.ListBeads(setup, store.BeadFilter{})
	if err != nil || len(beads) != 1 {
		t.Fatalf("the yard's beads = %d, %v, want the one", len(beads), err)
	}
	own, err := y.st.Claim(setup, beads[0].ID, "builders", "new", "jo")
	if err == nil {
		err = y.st.MarkRunning(setup, own.ID, map[string]any{"pane": "p2", "agent": "shed-new", "shell_pid": os.Getpid(), "shell_start": me.Start})
	}
	if err != nil {
		t.Fatal(err)
	}
	if kind, err := y.st.CallerOf(ctx); err != nil || kind != store.CallerBead {
		t.Fatalf("this process is %v, %v: want a bead's pane", kind, err)
	}
	for name, ctx := range map[string]context.Context{"an agent's pane": ctx, "an unknown peer": store.WithUnknownCaller(setup)} {
		if w := get(ctx); w.Code != http.StatusForbidden || !strings.HasPrefix(w.Body.String(), "SessionScreen is ") {
			t.Errorf("%s = %d %s, want it refused by SessionScreen's class", name, w.Code, fmt.Sprintf("%.200s", w.Body))
		}
	}
}
