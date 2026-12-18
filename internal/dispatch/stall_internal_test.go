package dispatch

import (
	"context"
	"errors"
	"testing"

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
					if ev.Actor != "yard" || ev.Data["why"] != "input empty after restart" {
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
