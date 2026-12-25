package store_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/storetest"
)

// fakeScreens is a ScreenReader that answers every handle with screen, and
// with action at at, or with err, keeping the handle it was asked for.
type fakeScreens struct {
	screen string
	action string
	at     time.Time
	err    error
	handle map[string]any
}

func (f *fakeScreens) Screen(_ context.Context, h map[string]any) (string, error) {
	f.handle = h
	return f.screen, f.err
}

func (f *fakeScreens) Watch(_ context.Context, h map[string]any) (<-chan store.ScreenFrame, error) {
	f.handle = h
	return make(chan store.ScreenFrame), f.err
}

func (f *fakeScreens) Action(_ context.Context, h map[string]any) (string, time.Time, error) {
	f.handle = h
	return f.action, f.at, f.err
}

// SessionScreen answers what a session shows through the store's reader: by
// session id, by the herdr agent name of a live session or its runner as the
// board shows it, and by crew member's name for the member's own session.
// What none names is not found, and a finished session's agent name or runner
// names nothing; a session with neither a pane nor a log is refused naming
// it, and so is a finished one with a log alone, since what follows its
// output in the file is another's; and a store no server gave a reader is
// refused naming the server. Two live sessions with one agent name are
// refused naming both. SessionAction names a session the same way, and answers
// a line only for a live one with a pane, from the reader: any other answers
// nothing without asking it, and so does a store with no reader.
func TestSessionScreen(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	api, st := storetest.NewOwned(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(api.PutGroup(ctx, store.Group{Name: "builders", Runner: "herdr", Limit: 4}, "me"))
	b, err := api.CreateBead(ctx, store.NewBead{Title: "Paint the shed"}, "me")
	must(err)
	sess, err := api.Claim(ctx, b.ID, "builders", "new", "me")
	must(err)
	must(api.MarkRunning(ctx, sess.ID, map[string]any{"pane": "w1:p1"}))
	herd, err := api.CreateBead(ctx, store.NewBead{Title: "Mend the fence"}, "me")
	must(err)
	herdSess, err := api.Claim(ctx, herd.ID, "builders", "new", "me")
	must(err)
	must(api.MarkRunning(ctx, herdSess.ID, map[string]any{"agent": "mend-new", "pane": "w1:p3"}))
	gone, err := api.CreateBead(ctx, store.NewBead{Title: "Sweep the yard"}, "me")
	must(err)
	goneSess, err := api.Claim(ctx, gone.ID, "builders", "new", "me")
	must(err)
	must(api.MarkRunning(ctx, goneSess.ID, map[string]any{"agent": "sweep-new", "pane": "w1:p4"}))
	must(api.EndSession(ctx, goneSess.ID, "died", "the runner went away"))
	plain, err := api.CreateBead(ctx, store.NewBead{Title: "Oil the gate"}, "me")
	must(err)
	paneLess, err := api.Claim(ctx, plain.ID, "builders", "new", "me")
	must(err)
	must(api.MarkRunning(ctx, paneLess.ID, map[string]any{"pid": 4242}))
	_, err = api.PutCrew(ctx, store.CrewMember{Name: "yardmaster", Runner: "herdr"}, "me")
	must(err)
	must(api.CrewStartedFor(ctx, "yardmaster", "", map[string]any{"pane": "w1:p2"}))
	must(api.PutGroup(ctx, store.Group{Name: "gate", Runner: "exec", Limit: 4, Config: map[string]any{"cmd": "true"}}, "me"))
	script := func(title string, pid int) string {
		t.Helper()
		bead, err := api.CreateBead(ctx, store.NewBead{Title: title}, "me")
		must(err)
		s, err := api.Claim(ctx, bead.ID, "gate", "new", "me")
		must(err)
		must(api.MarkRunning(ctx, s.ID, map[string]any{"pid": pid, "log": "gate.log"}))
		return s.ID
	}
	running, ended := script("Test the shed", 4343), script("Test the fence", 4444)
	must(api.EndSession(ctx, ended, "died", "the script exited"))

	fake := &fakeScreens{screen: "\x1b[1mPaint the shed\x1b[0m\n$ "}
	st.SetScreenReader(fake)
	for _, c := range []struct{ session, pane, log string }{
		{sess.ID, "w1:p1", ""},
		{"mend-new", "w1:p3", ""},
		{"yardmaster", "w1:p2", ""},
		{running, "", "gate.log"},
		{"exec pid 4343", "", "gate.log"},
	} {
		got, err := api.SessionScreen(ctx, c.session)
		if err != nil {
			t.Fatalf("SessionScreen(%q) = %v", c.session, err)
		}
		pane, _ := fake.handle["pane"].(string)
		log, _ := fake.handle["log"].(string)
		if got.Screen != fake.screen || pane != c.pane || log != c.log {
			t.Errorf("SessionScreen(%q) = %q of %v, want the reader's screen of pane %q or log %q", c.session, got.Screen, fake.handle, c.pane, c.log)
		}
	}
	fake.err = errors.New("the log is gone")
	if _, err := api.SessionScreen(ctx, running); err == nil || !strings.Contains(err.Error(), running) || !strings.Contains(err.Error(), "the log is gone") {
		t.Errorf("SessionScreen with a reader that fails = %v, want its error naming the session %s", err, running)
	}
	fake.err = nil
	if _, err := api.SessionScreen(ctx, ended); err == nil || !strings.Contains(err.Error(), "has no pane") {
		t.Errorf("SessionScreen(%s) = %v, want a finished session's log refused", ended, err)
	}
	for _, name := range []string{"exec pid 4444", "exec"} {
		if _, err := api.SessionScreen(ctx, name); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("SessionScreen(%q) = %v, want not found", name, err)
		}
	}
	fake.action, fake.at = "Editing quota.go", time.Date(2026, 12, 22, 20, 1, 18, 0, time.UTC)
	for _, c := range []struct{ session, pane string }{
		{sess.ID, "w1:p1"},
		{"mend-new", "w1:p3"},
		{"yardmaster", "w1:p2"},
		{running, ""},
		{"exec pid 4343", ""},
		{ended, ""},
		{goneSess.ID, ""},
		{paneLess.ID, ""},
	} {
		fake.handle = nil
		got, err := api.SessionAction(ctx, c.session)
		must(err)
		b, err := json.Marshal(got)
		must(err)
		want := `{}`
		if c.pane != "" {
			want = `{"text":"Editing quota.go","at":"2026-12-22T20:01:18Z"}`
		}
		if pane, _ := fake.handle["pane"].(string); string(b) != want || pane != c.pane {
			t.Errorf("SessionAction(%q) = %s of the reader's pane %q, want %s of %q", c.session, b, pane, want, c.pane)
		}
	}
	// The reader is asked and has nothing to say, as herdr's for a kind with no
	// action, a session with no file and a file with no call: the same answer.
	fake.action, fake.at, fake.handle = "", time.Time{}, nil
	if got, err := api.SessionAction(ctx, sess.ID); err != nil || *got != (store.SessionAction{}) || fake.handle == nil {
		t.Errorf("SessionAction with nothing to say = %+v, %v, want nothing from the reader", got, err)
	}
	for _, name := range []string{"no-such-session", "sweep-new"} {
		if _, err := api.SessionAction(ctx, name); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("SessionAction(%q) = %v, want not found", name, err)
		}
	}
	fake.err = errors.New("permission denied")
	if _, err := api.SessionAction(ctx, sess.ID); err == nil || !strings.Contains(err.Error(), sess.ID) || !strings.Contains(err.Error(), "permission denied") {
		t.Errorf("SessionAction with a reader that fails = %v, want its error naming the session %s", err, sess.ID)
	}
	fake.err = nil
	duplicate, err := api.CreateBead(ctx, store.NewBead{Title: "Mend the wall"}, "me")
	must(err)
	duplicateSess, err := api.Claim(ctx, duplicate.ID, "builders", "new", "me")
	must(err)
	must(api.MarkRunning(ctx, duplicateSess.ID, map[string]any{"agent": "mend-new", "pane": "w1:p5"}))
	if _, err := api.SessionScreen(ctx, "no-such-session"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("SessionScreen(no-such-session) = %v, want not found", err)
	}
	if _, err := api.SessionScreen(ctx, "sweep-new"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("SessionScreen(sweep-new) = %v, want a finished session's agent name not found", err)
	}
	if _, err := api.SessionScreen(ctx, "mend-new"); err == nil ||
		!strings.Contains(err.Error(), herdSess.ID) || !strings.Contains(err.Error(), duplicateSess.ID) {
		t.Errorf("SessionScreen(mend-new) = %v, want an error naming both live sessions %s and %s", err, herdSess.ID, duplicateSess.ID)
	}
	if _, err := api.SessionScreen(ctx, goneSess.ID); err != nil {
		t.Errorf("SessionScreen(%s) = %v, want the finished session still read by its id", goneSess.ID, err)
	}
	if _, err := api.SessionScreen(ctx, paneLess.ID); err == nil || !strings.Contains(err.Error(), "has no pane") {
		t.Errorf("SessionScreen(%s) = %v, want it refused for having no pane", paneLess.ID, err)
	}

	// A watch is of a live session's pane alone, and stands while the name
	// leads to that pane: not past the session's end, nor once a crew member
	// has another.
	for _, c := range []struct{ session, says string }{
		{running, "has no pane"}, {paneLess.ID, "has no pane"}, {goneSess.ID, "is not running"}, {"nobody", "not found"},
	} {
		if _, _, err := st.WatchSession(ctx, c.session); err == nil || !strings.Contains(err.Error(), c.session) || !strings.Contains(err.Error(), c.says) {
			t.Errorf("WatchSession(%q) = %v, want it refused, saying %q", c.session, err, c.says)
		}
	}
	watch := func(session, pane string) func(context.Context) bool {
		t.Helper()
		frames, stands, err := st.WatchSession(ctx, session)
		must(err)
		if frames == nil || fake.handle["pane"] != pane || !stands(ctx) {
			t.Errorf("WatchSession(%q) watches %v, want pane %s, and standing", session, fake.handle, pane)
		}
		return stands
	}
	byID, byCrew := watch(herdSess.ID, "w1:p3"), watch("yardmaster", "w1:p2")
	must(api.EndSession(ctx, herdSess.ID, "died", "the runner went away"))
	must(api.CrewStartedFor(ctx, "yardmaster", "", map[string]any{"pane": "w1:p9"}))
	if byID(ctx) || byCrew(ctx) {
		t.Error("a watch stands past its session's end, or on a crew member's pane of before")
	}
	fake.err = store.ErrWatchesFull
	if _, _, err := st.WatchSession(ctx, "yardmaster"); !errors.Is(err, store.ErrWatchesFull) {
		t.Errorf("WatchSession past the reader's bound = %v, want ErrWatchesFull kept", err)
	}
	st.SetScreenReader(nil)
	if _, _, err := st.WatchSession(ctx, "yardmaster"); err == nil || !strings.Contains(err.Error(), "no server has registered a screen reader") {
		t.Errorf("WatchSession without a reader = %v, want it refused naming the server", err)
	}
	if _, err := api.SessionScreen(ctx, sess.ID); err == nil || !strings.Contains(err.Error(), "no server has registered a screen reader") {
		t.Errorf("SessionScreen without a reader = %v, want it refused naming the server", err)
	}
	if got, err := api.SessionAction(ctx, sess.ID); err != nil || *got != (store.SessionAction{}) {
		t.Errorf("SessionAction without a reader = %+v, %v, want nothing to say", got, err)
	}
}
