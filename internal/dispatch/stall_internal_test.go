package dispatch

import (
	"context"
	"errors"
	"testing"
	"time"

	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/storetest"
)

type emptyInputRunner struct {
	empty bool
	err   error
}

func (emptyInputRunner) Start(context.Context, Job) (map[string]any, error) {
	return nil, nil
}

func (emptyInputRunner) Alive(context.Context, map[string]any) (bool, error) {
	return false, nil
}

func (emptyInputRunner) Stop(context.Context, map[string]any) error {
	return nil
}

func (r emptyInputRunner) InputEmpty(context.Context, map[string]any) (bool, error) {
	return r.empty, r.err
}

type tableInputRunner struct {
	empty     bool
	emptyErr  error
	dialog    string
	login     string
	body      string
	bodyClean bool
	bodyErr   error
	typed     bool
	typedErr  error
	submitted bool
}

func (tableInputRunner) Start(context.Context, Job) (map[string]any, error)  { return nil, nil }
func (tableInputRunner) Alive(context.Context, map[string]any) (bool, error) { return false, nil }
func (tableInputRunner) Stop(context.Context, map[string]any) error          { return nil }
func (r tableInputRunner) InputEmpty(context.Context, map[string]any) (bool, error) {
	return r.empty, r.emptyErr
}
func (r tableInputRunner) InputDialog(context.Context, map[string]any) (string, string, error) {
	return r.dialog, r.dialog, nil
}
func (r tableInputRunner) InputLogin(context.Context, map[string]any) (string, error) {
	return r.login, nil
}
func (r tableInputRunner) InputBody(context.Context, map[string]any) (string, bool, error) {
	return r.body, r.bodyClean, r.bodyErr
}
func (r tableInputRunner) PromptTyped(context.Context, map[string]any, string) (bool, error) {
	return r.typed, r.typedErr
}
func (r *tableInputRunner) SubmitPrompt(context.Context, map[string]any) error {
	r.submitted = true
	return nil
}

func TestStallHeldForgetsClearedNudgeText(t *testing.T) {
	d := &Dispatcher{stalls: stallsUntaken{m: map[string]*stallUntaken{
		"session": {text: "held nudge"},
	}}}

	if d.stallHeld("session", nil) {
		t.Fatal("a cleared hold with no handle is still held")
	}
	if len(d.stalls.m) != 1 {
		t.Fatalf("a nil handle probe dropped held nudge text: %+v", d.stalls.m)
	}
	if d.stallHeld("session", map[string]any{}) {
		t.Fatal("a manually cleared hold is still held")
	}
	if len(d.stalls.m) != 0 {
		t.Fatalf("manually cleared nudge text remains in memory: %+v", d.stalls.m)
	}
}

func TestLiftHeldNudgeAfterRestartChecksEmptyInput(t *testing.T) {
	for _, c := range []struct {
		name  string
		empty bool
		err   error
		lift  bool
	}{
		{name: "empty", empty: true, lift: true},
		{name: "typed text"},
		{name: "unsure read", err: errors.New("pane unreadable")},
	} {
		t.Run(c.name, func(t *testing.T) {
			ctx := context.Background()
			s := storetest.New(t)
			if err := s.PutGroup(ctx, store.Group{Name: "g", Runner: "fake", Limit: 1}, "yard"); err != nil {
				t.Fatal(err)
			}
			if _, err := s.AddRoute(ctx, store.Route{Stage: "backlog", Group: "g"}, "yard"); err != nil {
				t.Fatal(err)
			}
			b, err := s.CreateBead(ctx, store.NewBead{
				ID: "journal", Title: "journal", Stage: "backlog", Type: "task",
			}, "yard")
			if err != nil {
				t.Fatal(err)
			}
			sess, err := s.Claim(ctx, b.ID, "g", b.Stage, "yard")
			if err != nil {
				t.Fatal(err)
			}
			if err := s.MarkRunning(ctx, sess.ID, map[string]any{
				"pane": "p1", store.NudgeStalled: "held",
			}); err != nil {
				t.Fatal(err)
			}
			sess, err = s.GetSession(ctx, sess.ID)
			if err != nil {
				t.Fatal(err)
			}
			d := &Dispatcher{
				Store:  s,
				stalls: stallsUntaken{m: map[string]*stallUntaken{}},
			}
			if err := d.tellNotes(ctx, emptyInputRunner{empty: c.empty, err: c.err}, sess); err != nil {
				t.Fatal(err)
			}
			got, err := s.GetSession(ctx, sess.ID)
			if err != nil {
				t.Fatal(err)
			}
			if held, want := got.Handle[store.NudgeStalled] != nil, !c.lift; held != want {
				t.Fatalf("hold remains = %v, want %v", held, want)
			}
			evs, err := s.Events(ctx, b.ID, 10)
			if err != nil {
				t.Fatal(err)
			}
			found := false
			for _, ev := range evs {
				if ev.Kind == "session_unstalled" {
					found = true
					if ev.Actor != "yard" || ev.Data["why"] != "input empty" {
						t.Fatalf("session_unstalled = %+v", ev)
					}
				}
			}
			if found != c.lift {
				t.Fatalf("session_unstalled found = %v, want %v", found, c.lift)
			}
		})
	}
}

func TestLiftHeldNudgeInputTable(t *testing.T) {
	setup := func(t *testing.T) (*Dispatcher, store.API, *store.Session, map[string]any) {
		t.Helper()
		ctx := context.Background()
		s := storetest.New(t)
		if err := s.PutGroup(ctx, store.Group{Name: "g", Runner: "fake", Limit: 1}, "yard"); err != nil {
			t.Fatal(err)
		}
		if _, err := s.AddRoute(ctx, store.Route{Stage: "backlog", Group: "g"}, "yard"); err != nil {
			t.Fatal(err)
		}
		b, err := s.CreateBead(ctx, store.NewBead{ID: "journal", Title: "journal", Stage: "backlog", Type: "task"}, "yard")
		if err != nil {
			t.Fatal(err)
		}
		sess, err := s.Claim(ctx, b.ID, "g", b.Stage, "yard")
		if err != nil {
			t.Fatal(err)
		}
		handle := map[string]any{"pane": "p1", store.NudgeStalled: "held"}
		if err := s.MarkRunning(ctx, sess.ID, handle); err != nil {
			t.Fatal(err)
		}
		sess, err = s.GetSession(ctx, sess.ID)
		if err != nil {
			t.Fatal(err)
		}
		d := &Dispatcher{Store: s, stalls: stallsUntaken{m: map[string]*stallUntaken{}}}
		return d, s, sess, handle
	}
	pass := func(d *Dispatcher, _ store.API, sess *store.Session, r Runner) {
		d.liftHeldNudge(context.Background(), r, beadSession{sess})
	}
	check := func(t *testing.T, s store.API, sess *store.Session, wantHeld bool, wantWhy string) {
		t.Helper()
		got, err := s.GetSession(context.Background(), sess.ID)
		if err != nil {
			t.Fatal(err)
		}
		if held := got.Handle[store.NudgeStalled] != nil; held != wantHeld {
			t.Fatalf("hold = %v, want %v", held, wantHeld)
		}
		evs, err := s.Events(context.Background(), sess.Bead, 20)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, ev := range evs {
			if ev.Kind != "session_unstalled" {
				continue
			}
			if found || wantWhy == "" || ev.Actor != "yard" || ev.Data["why"] != wantWhy {
				t.Fatalf("session_unstalled = %+v, want one event with why %q", ev, wantWhy)
			}
			found = true
		}
		if found != (wantWhy != "") {
			t.Fatalf("session_unstalled found = %v, want why %q", found, wantWhy)
		}
	}

	t.Run("empty", func(t *testing.T) {
		d, s, sess, _ := setup(t)
		pass(d, s, sess, tableInputRunner{empty: true, bodyClean: true})
		check(t, s, sess, false, "input empty")
	})
	t.Run("own text submitted", func(t *testing.T) {
		d, s, sess, _ := setup(t)
		now := time.Now().UTC()
		SetClock(d, func() time.Time { return now })
		r := &tableInputRunner{typed: true, body: "held prompt", bodyClean: true}
		d.stalls.m[sess.ID] = &stallUntaken{text: "held prompt", heldAt: now.Add(-29 * time.Second), bodySeenAt: now, unreadableSeenAt: now}
		pass(d, s, sess, r)
		check(t, s, sess, true, "")
		if r.submitted {
			t.Fatal("own text submitted before 30 seconds")
		}
		d.stalls.m[sess.ID].heldAt = now.Add(-31 * time.Second)
		pass(d, s, sess, r)
		check(t, s, sess, false, "own text submitted")
		if !r.submitted {
			t.Fatal("own text was not submitted and lifted after 30 seconds")
		}
	})
	t.Run("changing text", func(t *testing.T) {
		d, s, sess, _ := setup(t)
		now := time.Now().UTC()
		SetClock(d, func() time.Time { return now })
		r := &tableInputRunner{body: "first", bodyClean: true}
		pass(d, s, sess, r)
		r.body = "second"
		now = now.Add(time.Minute)
		pass(d, s, sess, r)
		now = now.Add(9 * time.Minute)
		pass(d, s, sess, r)
		check(t, s, sess, true, "")
	})
	t.Run("unchanged text", func(t *testing.T) {
		d, s, sess, _ := setup(t)
		now := time.Now().UTC()
		SetClock(d, func() time.Time { return now })
		r := &tableInputRunner{body: "same", bodyClean: true}
		pass(d, s, sess, r)
		now = now.Add(9 * time.Minute)
		pass(d, s, sess, r)
		check(t, s, sess, true, "")
		now = now.Add(time.Minute)
		pass(d, s, sess, r)
		check(t, s, sess, false, "text unchanged 10m")
	})
	t.Run("input unreadable", func(t *testing.T) {
		d, s, sess, _ := setup(t)
		now := time.Now().UTC()
		SetClock(d, func() time.Time { return now })
		r := &tableInputRunner{bodyClean: false}
		pass(d, s, sess, r)
		now = now.Add(4 * time.Minute)
		pass(d, s, sess, r)
		check(t, s, sess, true, "")
		now = now.Add(time.Minute)
		pass(d, s, sess, r)
		check(t, s, sess, false, "input unreadable 5m")
	})
	t.Run("dialog", func(t *testing.T) {
		d, s, sess, _ := setup(t)
		pass(d, s, sess, tableInputRunner{dialog: "confirm", bodyClean: true})
		check(t, s, sess, false, "dialog shown")
	})
	t.Run("login", func(t *testing.T) {
		d, s, sess, _ := setup(t)
		pass(d, s, sess, tableInputRunner{login: "Select login method:", bodyClean: true})
		check(t, s, sess, false, "dialog shown")
	})
	t.Run("restart unreadable", func(t *testing.T) {
		d, s, sess, _ := setup(t)
		now := time.Now().UTC()
		SetClock(d, func() time.Time { return now })
		r := &tableInputRunner{bodyClean: false}
		pass(d, s, sess, r)
		now = now.Add(5 * time.Minute)
		pass(d, s, sess, r)
		check(t, s, sess, false, "input unreadable 5m")
	})
	t.Run("restart unchanged", func(t *testing.T) {
		d, s, sess, _ := setup(t)
		now := time.Now().UTC()
		SetClock(d, func() time.Time { return now })
		r := &tableInputRunner{body: "same", bodyClean: true}
		pass(d, s, sess, r)
		now = now.Add(10 * time.Minute)
		pass(d, s, sess, r)
		check(t, s, sess, false, "text unchanged 10m")
	})
}

// A later step of the pass that finds a session aged may write its handle
// again from the copy the pass holds, so the mark has to be on that copy too:
// without it the write would drop the mark and session_aged be raised twice.
func TestAgedMarkOutlivesALaterHandleWrite(t *testing.T) {
	ctx := context.Background()
	s := storetest.New(t)
	g := store.Group{Name: "g", Runner: "fake", Limit: 1, Config: map[string]any{"max_age": "1h"}}
	if err := s.PutGroup(ctx, g, "yard"); err != nil {
		t.Fatal(err)
	}
	b, err := s.CreateBead(ctx, store.NewBead{ID: "journal", Title: "journal", Stage: "backlog", Type: "task"}, "yard")
	if err != nil {
		t.Fatal(err)
	}
	sess, err := s.Claim(ctx, b.ID, "g", b.Stage, "yard")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.MarkRunning(ctx, sess.ID, map[string]any{"pane": "p1"}); err != nil {
		t.Fatal(err)
	}
	if sess, err = s.GetSession(ctx, sess.ID); err != nil {
		t.Fatal(err)
	}
	d := &Dispatcher{Store: s}
	d.defaults()
	SetClock(d, func() time.Time { return sess.StartedAt.Add(90 * time.Minute) })
	if !d.limits(ctx, emptyInputRunner{}, sess, g) {
		t.Fatal("the session was ended before its cap")
	}
	d.holdStalled(ctx, beadSession{sess}, "a nudge", "")
	got, err := s.GetSession(ctx, sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Handle[store.NudgeStalled] == nil || got.Handle[AgedAt] == nil {
		t.Fatalf("handle = %v, want both the hold and the aged mark", got.Handle)
	}
}

// The lift is for the session whose pane was read: the hold of the member's
// other session stands, whose input nobody looked at.
func TestLiftHeldNudgeLeavesTheMembersOtherSession(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := storetest.New(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	_, err := s.AddUser(ctx, "hal", "me")
	must(err)
	_, err = s.PutCrew(ctx, store.CrewMember{Name: "yardmaster", Runner: "fake", Config: map[string]any{"env_for_hal": "/tmp/hal.env"}}, "")
	must(err)
	for user, pane := range map[string]string{"": "p1", "hal": "p2"} {
		must(s.CrewStartingFor(ctx, "yardmaster", user, map[string]any{"pane": pane}))
		must(s.CrewStartedFor(ctx, "yardmaster", user, map[string]any{"pane": pane, store.NudgeStalled: "held"}))
	}
	r, err := s.GetCrew(ctx, "yardmaster")
	must(err)
	d := &Dispatcher{Store: s}
	hal := &memberSession{member: *r, user: "hal", st: r.Session("hal")}
	d.liftHeldNudge(ctx, tableInputRunner{empty: true, bodyClean: true}, hal)
	r, err = s.GetCrew(ctx, "yardmaster")
	must(err)
	if line, conv := r.Handle, r.Conversations["hal"].Handle; line[store.NudgeStalled] == nil || conv[store.NudgeStalled] != nil || conv["pane"] != "p2" {
		t.Errorf("handles: line %v, hal %v; want the hold gone from hal's alone", line, conv)
	}
}

// A bead's session that ended is forgotten, and a crew member's or a login's
// memory, which the store does not list among the sessions, is not.
func TestForgetEnded(t *testing.T) {
	t.Parallel()
	d := &Dispatcher{unknown: map[string]string{"s1": "gone"}}
	for _, key := range []string{"s1", "s2", "crew:yardmaster", "login:crew:yardmaster"} {
		d.mem(key).status = "idle"
	}
	d.forgetEnded([]store.Session{{ID: "s2"}})
	if len(d.memory) != 3 || d.memory["s1"] != nil || d.unknown["s1"] != "" {
		t.Errorf("remembered %v, unknown %v; want s1 alone forgotten", d.memory, d.unknown)
	}
}
