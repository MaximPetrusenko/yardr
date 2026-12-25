package dispatch_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"yardr.dev/yardr/internal/dispatch"
	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/storetest"
	"yardr.dev/yardr/internal/testload"
)

// switchYard is a crew member on claude's opus, running, whose operator jo may
// switch it, and a clock the test moves.
type switchYard struct {
	t *testing.T
	store.API
	own *store.Store
	f   *crewRunner
	d   *dispatch.Dispatcher
	ctx context.Context
	now time.Time
}

func newSwitchYard(t *testing.T) *switchYard {
	t.Helper()
	y := &switchYard{t: t, ctx: context.Background(), now: time.Now()}
	y.API, y.own = storetest.NewOwned(t)
	_, y.f, y.d = crewSetupOn(t, y.API, store.CrewMember{Config: map[string]any{
		"kind": "claude", "model": "opus", "effort": "high", "args": []string{"--permission-mode", "auto"}}})
	dispatch.SetClock(y.d, func() time.Time { return y.now })
	operates(t, y.own)
	return y
}

// operates makes jo the yard's operator, whom a member's settings are changed
// by, and has the store told what a session runs on: here nothing is known.
func operates(t *testing.T, own *store.Store) {
	t.Helper()
	ctx := context.Background()
	if _, err := own.GetUser(ctx, "jo"); err != nil {
		_, err := own.AddUser(ctx, "jo", "me")
		must(t, err)
		must(t, own.SetSetting(ctx, store.OperatorSetting, "jo", "me"))
	}
	own.SetCrewReader(func(store.CrewMember, []store.Source, string) (string, []store.CrewLogin) { return "", nil })
}

// switchCrew changes the yardmaster's settings as jo's client does: the plan,
// then the save of what it answered.
func switchCrew(t *testing.T, own *store.Store, set map[string]any, preset string) {
	t.Helper()
	ctx := context.Background()
	plan, err := own.PutCrewSettings(ctx, "yardmaster", set, nil, preset, nil, "jo", false)
	must(t, err)
	_, err = own.PutCrewSettings(ctx, "yardmaster", set, nil, preset, plan, "jo", true)
	must(t, err)
}

func (y *switchYard) toCodex() {
	y.t.Helper()
	switchCrew(y.t, y.own, map[string]any{"kind": "codex", "model": "gpt-6-luna", "effort": "low"}, "approve-for-me")
}

func (y *switchYard) pass() {
	y.t.Helper()
	must(y.t, y.d.Reconcile(y.ctx))
}

// lived puts the clock past the age at which the latest start has worked.
func (y *switchYard) lived() {
	y.t.Helper()
	m := crewMember(y.t, y)
	if m.StartedAt == nil {
		y.t.Fatal("no session started")
	}
	y.now = m.StartedAt.Add(store.MinSessionLife + time.Second)
	for _, cs := range m.Conversations {
		if at := cs.StartedAt.Add(store.MinSessionLife + time.Second); at.After(y.now) {
			y.now = at
		}
	}
}

func (y *switchYard) models(want ...string) {
	y.t.Helper()
	if got := y.f.startModels(); !slices.Equal(got, want) {
		y.t.Fatalf("started on %v, want %v", got, want)
	}
}

const codexAsk = "yardr: jo is moving you to Codex, gpt-6-luna, effort low. Write your handoff now: yardr crew handoff yardmaster - with the words on stdin"

// An idle session is asked for its handoff once, in words that say what is
// coming, and the next one runs on the new settings once it is written. The
// switch is over when that one has lived, and nobody is mailed.
func TestCrewSwitchGoesByTheHandoff(t *testing.T) {
	t.Parallel()
	y := newSwitchYard(t)
	y.pass()
	y.toCodex()
	y.pass()
	y.pass()
	if len(y.f.nudges) != 1 || !strings.Contains(y.f.nudges[0], codexAsk) || y.f.n != 1 {
		t.Fatalf("nudges %q after %d starts, want the handoff asked for once", y.f.nudges, y.f.n)
	}
	_, err := y.Journal(y.ctx, "yardmaster", store.NoteHandoff, "Next: go on", "yardmaster")
	must(t, err)
	y.pass()
	y.models("opus", "gpt-6-luna")
	m := crewMember(t, y)
	if m.Switch == nil || m.Handle[store.HandleSwitch] != m.Switch.Mark() {
		t.Fatalf("the new session's handle is %v under switch %+v, want its mark", m.Handle, m.Switch)
	}
	y.pass()
	if crewMember(t, y).Switch == nil {
		t.Fatal("the switch is over before its session has lived")
	}
	y.lived()
	y.pass()
	if m := crewMember(t, y); m.Switch != nil || m.Kind != "codex" || !m.Live() {
		t.Fatalf("the member stands %+v, want the switch over", m)
	}
	n := crewMember(t, y).Revision
	y.pass()
	if y.f.n != 2 || len(y.f.nudges) != 1 || len(mailsTo(t, y, "jo")) != 0 || crewMember(t, y).Revision != n {
		t.Fatalf("after the switch: %d starts, nudges %q, mail %v", y.f.n, y.f.nudges, mailsTo(t, y, "jo"))
	}
}

// A working session is left until it is idle, and one that writes no handoff is
// restarted when the grace is over.
func TestCrewSwitchWaitsForIdleAndNoLongerThanTheGrace(t *testing.T) {
	t.Parallel()
	y := newSwitchYard(t)
	y.pass()
	agent := agentOf(t, y)
	y.f.set(agent, "working")
	y.toCodex()
	y.pass()
	if len(y.f.nudges) != 0 || y.f.n != 1 {
		t.Fatalf("a working session was typed %q, starts %d", y.f.nudges, y.f.n)
	}
	y.f.set(agent, "idle")
	y.pass()
	if len(y.f.nudges) != 1 {
		t.Fatalf("nudges %q, want the idle session asked", y.f.nudges)
	}
	asked := crewMember(t, y).RotationAskedAt
	if asked == nil {
		t.Fatal("the ask is not marked")
	}
	y.now = asked.Add(time.Minute)
	y.pass()
	if y.f.n != 1 {
		t.Fatal("restarted within the grace")
	}
	y.now = asked.Add(time.Hour)
	y.pass() // no handoff within the grace: the restart is asked for
	if m := crewMember(t, y); m.RestartRequested != "switch (no handoff within grace)" {
		t.Fatalf("restart %q, want the one of the grace", m.RestartRequested)
	}
	y.pass()
	y.models("opus", "gpt-6-luna")
}

// A session that cannot write a handoff is not asked for one: its harness
// stopped on an error or sits at its login screen, a nudge to it is held as
// stalled, or it has not taken its first prompt.
func TestCrewSwitchAsksNothingOfASessionThatCannotAnswer(t *testing.T) {
	t.Parallel()
	for what, mark := range map[string]map[string]any{
		"its harness stopped on an error":   {dispatch.HarnessErrorKey: "usage limit reached"},
		"its harness is not logged in":      {store.HarnessLoginKey: "Select login method:"},
		"a nudge to it stalled":             {store.NudgeStalled: "2026-12-01T10:00:00Z"},
		"it has not taken its first prompt": {store.PendingPrompt: "prime yourself"},
	} {
		t.Run(what, func(t *testing.T) {
			t.Parallel()
			y := newSwitchYard(t)
			y.pass()
			h := crewMember(t, y).Handle
			for k, v := range mark {
				h[k] = v
			}
			must(t, y.SetCrewHandleFor(y.ctx, "yardmaster", "", h))
			y.toCodex()
			y.pass()
			if m := crewMember(t, y); m.RestartRequested != "switch (no handoff asked: "+what+")" || len(y.f.nudges) != 0 {
				t.Fatalf("restart %q, nudges %q, want the restart asked for and nothing typed", m.RestartRequested, y.f.nudges)
			}
			if led := eventKinds(t, y, crewMember(t, y).Journal, "ask"); len(led) != 0 {
				t.Fatalf("asked %v, want no login led for a session on its way out", led)
			}
			y.pass()
			y.models("opus", "gpt-6-luna")
		})
	}
}

// A member that ran out of usage is moved as it stands, stopped at the limit or
// on its fallback model by now: the start is on the new settings, and nothing of
// the old fallback comes along.
func TestCrewSwitchLeavesALimitAndAFallbackBehind(t *testing.T) {
	t.Parallel()
	cfg := map[string]any{"kind": "kimi", "model": "kimi-code/k3"}
	moved := func(t *testing.T, own *store.Store, f *crewRunner, d *dispatch.Dispatcher, starts int) {
		t.Helper()
		nudges := len(f.nudges)
		switchCrew(t, own, map[string]any{"kind": "claude", "model": "sonnet"}, "auto")
		f.show("")
		must(t, d.Reconcile(context.Background()))
		if m := crewMember(t, own); m.RestartRequested == "" {
			if _, err := own.Journal(context.Background(), "yardmaster", store.NoteHandoff, "Next: go on", "yardmaster"); err != nil {
				t.Fatal(err)
			}
		} else if len(f.nudges) != nudges {
			t.Fatalf("a session at its limit was typed %q", f.nudges[nudges:])
		}
		must(t, d.Reconcile(context.Background()))
		models := f.startModels()
		if len(models) != starts+1 || models[starts] != "sonnet" {
			t.Fatalf("started on %v, want sonnet after %d", models, starts)
		}
		if h := crewMember(t, own).Handle; h["harness_fallback_model"] != nil || h[store.HandleSwitch] == nil {
			t.Fatalf("handle %v, want the switch's mark and no fallback", h)
		}
	}
	t.Run("stopped at its limit", func(t *testing.T) {
		t.Parallel()
		api, own := storetest.NewOwned(t)
		_, f, d, _, _, _ := fallbackYardOn(t, api, cfg)
		operates(t, own)
		must(t, d.Reconcile(context.Background())) // the stop
		if crewMember(t, api).Handle[dispatch.HarnessErrorKey] == nil {
			t.Fatal("the limit is not marked")
		}
		moved(t, own, f, d, 1)
	})
	t.Run("on its fallback", func(t *testing.T) {
		t.Parallel()
		api, own := storetest.NewOwned(t)
		_, f, d, _, _, _ := fallbackYardOn(t, api, map[string]any{"kind": "kimi", "model": "kimi-code/k3", "fallback_model": "kimi-code/kimi-for-coding"})
		operates(t, own)
		ctx := context.Background()
		must(t, d.Reconcile(ctx))
		f.show(kimiIdle)
		must(t, d.Reconcile(ctx))
		must(t, d.Reconcile(ctx))
		if got := f.startModels(); len(got) != 2 || got[1] != "kimi-code/kimi-for-coding" {
			t.Fatalf("started on %v, want the fallback second", got)
		}
		moved(t, own, f, d, 2)
	})
}

// startGate is a yard whose crew start waits at one point until the test lets it
// go on: as it is put on record, once it is and before its settings are read
// again, or as the runner is asked for it, which has recorded nothing yet.
type startGate struct {
	store.API
	at               string
	once             sync.Once
	entered, release chan struct{}
}

func (g *startGate) wait(at string) {
	if at == g.at {
		g.once.Do(func() { close(g.entered); <-g.release })
	}
}

func (g *startGate) CrewStartingFor(ctx context.Context, name, user string, handle map[string]any) error {
	g.wait("unrecorded")
	err := g.API.CrewStartingFor(ctx, name, user, handle)
	g.wait("recorded")
	return err
}

type gatedCrewStart struct {
	*crewRunner
	gate *startGate
}

func (r gatedCrewStart) StartCrew(ctx context.Context, m store.CrewMember, user string) (map[string]any, error) {
	r.gate.wait("asked")
	return r.crewRunner.StartCrew(ctx, m, user)
}

// A start under way as the switch is saved, with no other session of the member
// live, never leaves it on the old settings with nothing to move it. One whose
// settings were not read again yet is not made: the next pass starts on the new
// ones, and no failure is counted. One past that runs on the old settings though
// it is recorded after the save, and is moved like any other session.
func TestCrewSwitchMovesAStartThatWasUnderWay(t *testing.T) {
	t.Parallel()
	for at, made := range map[string]bool{"unrecorded": false, "recorded": false, "asked": true, "opened": true, "returned": true} {
		t.Run(at, func(t *testing.T) {
			t.Parallel()
			y := newSwitchYard(t)
			gateAt := at
			if at == "returned" {
				gateAt = "asked"
			}
			gate := &startGate{API: y.API, at: gateAt, entered: make(chan struct{}), release: make(chan struct{})}
			y.d.Store, y.d.Runners = gate, map[string]dispatch.Runner{"fake": gatedCrewStart{y.f, gate}}
			entered, release := gate.entered, gate.release
			if at == "opened" {
				y.f.hold, y.f.entered, y.f.release = "yardmaster", make(chan string, 16), make(chan struct{})
				release = y.f.release
			}
			done := make(chan error, 1)
			go func() { done <- y.d.Reconcile(y.ctx) }()
			if at == "opened" {
				awaitEntered(t, y.f)
			} else {
				select {
				case <-entered:
				case err := <-done:
					t.Fatalf("the pass ended with no start at the gate: %v", err)
				case <-time.After(testload.Scale(dispatch.WaitFuse)):
					t.Fatal("the start never came to the gate")
				}
			}
			y.toCodex()
			if at == "returned" {
				switchCrew(t, y.own, map[string]any{"kind": "claude", "model": "opus", "effort": "high"}, "auto")
			}
			close(release)
			select {
			case err := <-done:
				must(t, err)
			case <-time.After(testload.Scale(dispatch.WaitFuse)):
				t.Fatal("the pass did not end")
			}
			if at == "returned" {
				if m := crewMember(t, y); !m.Live() || m.Switch != nil || !slices.Equal(y.f.startModels(), []string{"opus"}) {
					t.Fatalf("the member stands %+v after starts on %v, want its original settings and no switch", m, y.f.startModels())
				}
				return
			}
			if !made {
				if m := crewMember(t, y); m.Live() || m.Starting != nil || m.Failures != 0 || len(y.f.startModels()) != 0 {
					t.Fatalf("the member stands %+v after starts on %v, want the start given back to the pass", m, y.f.startModels())
				}
				y.pass()
				y.models("gpt-6-luna")
				y.lived()
				y.pass()
				if m := crewMember(t, y); !m.Live() || m.Switch != nil || len(y.f.nudges) != 0 {
					t.Fatalf("the member stands %+v, nudged %q, want it up with nothing left to move", m, y.f.nudges)
				}
				return
			}
			if m := crewMember(t, y); !m.Live() || m.Switch == nil || m.Handle[store.HandleSwitch] != nil {
				t.Fatalf("the member stands %+v, want the old start running and still to move", m)
			}
			y.pass()
			if len(y.f.nudges) != 1 || !strings.Contains(y.f.nudges[0], codexAsk) {
				t.Fatalf("nudges %q, want the session asked for its handoff", y.f.nudges)
			}
			_, err := y.Journal(y.ctx, "yardmaster", store.NoteHandoff, "Next: go on", "yardmaster")
			must(t, err)
			y.pass()
			y.models("opus", "gpt-6-luna")
		})
	}
}

// The settings are the member's, so a conversation session moves as the line
// does, and the switch is over only once both have.
func TestCrewSwitchMovesTheConversationsToo(t *testing.T) {
	t.Parallel()
	y := newSwitchYard(t)
	_, err := y.AddUser(y.ctx, "hal", "jo")
	must(t, err)
	serveCrew(t, y, "", map[string]string{"hal": "/tmp/hal.env"})
	y.pass()
	y.pass()
	y.toCodex()
	y.pass()
	if len(y.f.nudges) != 2 || !strings.Contains(y.f.nudges[0], codexAsk) || !strings.Contains(y.f.nudges[1], codexAsk) {
		t.Fatalf("nudges %q, want both sessions asked", y.f.nudges)
	}
	must(t, y.RequestRestartFor(y.ctx, "yardmaster", "", "handoff", "", "jo"))
	y.pass()
	y.lived()
	y.pass()
	if m := crewMember(t, y); m.Switch == nil || m.ToMove(m.CrewSession) || !m.ToMove(m.Conversations["hal"]) {
		t.Fatalf("with the line moved alone the member stands %+v, want the switch standing for hal's", m)
	}
	must(t, y.RequestRestartFor(y.ctx, "yardmaster", "hal", "handoff", "", "jo"))
	y.pass()
	y.pass()
	y.models("opus", "opus", "gpt-6-luna", "gpt-6-luna")
	y.lived()
	y.pass()
	if m := crewMember(t, y); m.Switch != nil {
		t.Fatalf("the switch stands: %+v", m.Switch)
	}
}

// The first start on the new settings that does not come up, refused or gone
// within the minute, puts the old ones back: they start at once, and the
// operator is told once, with what they are and why. A setting changed at a
// terminal meanwhile keeps its newer value.
func TestCrewSwitchThatDoesNotComeUpIsPutBack(t *testing.T) {
	t.Parallel()
	handedOff := func(t *testing.T) *switchYard {
		t.Helper()
		y := newSwitchYard(t)
		y.pass()
		y.toCodex()
		must(t, y.RequestRestartFor(y.ctx, "yardmaster", "", "handoff", "", "jo"))
		return y
	}
	back := func(t *testing.T, y *switchYard, cause, model string) {
		t.Helper()
		m := crewMember(t, y)
		if m.Switch != nil || m.Kind != "claude" || m.Effort != "high" || m.Failures != 0 || m.RetryAfter != nil {
			t.Fatalf("the member stands %+v, want its old settings and no wait", m)
		}
		starts := y.f.n
		y.pass()
		if got := y.f.startModels(); y.f.n != starts+1 || got[len(got)-1] != model {
			t.Fatalf("started on %v, want %s at once", got, model)
		}
		y.lived()
		y.pass()
		mails := mailsTo(t, y, "jo")
		want := "yardmaster did not start on Codex, gpt-6-luna: " + cause + ". It is back on Claude Code, " + model + "."
		if len(mails) != 1 || mails[0].Data["text"] != want {
			t.Fatalf("mail %v, want one: %s", mails, want)
		}
		if evs := eventKinds(t, y, m.Journal, "crew_start_failed"); len(evs) != 1 || evs[0].Data["reason"] != cause {
			t.Fatalf("crew_start_failed = %v, want the one failure recorded", evs)
		}
	}
	t.Run("its start fails", func(t *testing.T) {
		t.Parallel()
		y := handedOff(t)
		y.f.failNext = errors.New("codex: unknown model")
		y.pass()
		back(t, y, "codex: unknown model", "opus")
	})
	t.Run("its session is gone at once", func(t *testing.T) {
		t.Parallel()
		y := handedOff(t)
		y.pass()
		y.models("opus", "gpt-6-luna")
		y.f.show("error: no such model")
		y.f.set(agentOf(t, y), "")
		y.now = crewMember(t, y).StartedAt.Add(time.Second)
		// Read before the next pass, which starts the old settings.
		y.pass()
		if evs := eventKinds(t, y, crewMember(t, y).Journal, "crew_start_tail"); len(evs) != 1 {
			t.Fatalf("crew_start_tail = %v, want the pane's last lines", evs)
		}
		back(t, y, "the session ended 1s after its start (gone within 1m0s counts as a failed start)", "opus")
	})
	t.Run("a setting changed meanwhile", func(t *testing.T) {
		t.Parallel()
		y := handedOff(t)
		m := *crewMember(t, y)
		m.Revision, m.Config["model"] = "", "sonnet"
		_, err := y.PutCrew(y.ctx, m, "jo")
		must(t, err)
		y.f.failNext = errors.New("codex: unknown model")
		y.pass()
		if m := crewMember(t, y); m.Kind != "claude" || m.Model != "sonnet" {
			t.Fatalf("the member stands %+v, want the old kind and the newer model", m)
		}
	})
	t.Run("herdr cannot be reached", func(t *testing.T) {
		t.Parallel()
		y := handedOff(t)
		y.f.findErr = errors.New("herdr down")
		y.pass()
		if m := crewMember(t, y); m.Switch == nil || m.Kind != "codex" || m.Failures != 1 || len(mailsTo(t, y, "jo")) != 0 {
			t.Fatalf("the member stands %+v, want the switch standing and a start to retry", m)
		}
	})
}
