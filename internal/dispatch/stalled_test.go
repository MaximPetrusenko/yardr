package dispatch_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"yardr.dev/yardr/internal/dispatch"
	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/storetest"
)

// stalledSetup is a running yardmaster with one mail unread, and a clock the
// test moves.
func stalledSetup(t *testing.T) (s store.API, f *crewRunner, d *dispatch.Dispatcher, r *store.CrewMember, later func(time.Duration)) {
	t.Helper()
	return stalledSetupOn(t, storetest.New(t))
}

// stalledSetupOn is stalledSetup on the store s.
func stalledSetupOn(t *testing.T, s store.API) (_ store.API, f *crewRunner, d *dispatch.Dispatcher, r *store.CrewMember, later func(time.Duration)) {
	t.Helper()
	s, f, d = crewSetupOn(t, s, store.CrewMember{})
	f.typed = true
	ctx := context.Background()
	now := time.Now()
	dispatch.SetClock(d, func() time.Time { return now })
	must(t, d.Reconcile(ctx))
	r, err := s.GetCrew(ctx, "yardmaster")
	must(t, err)
	must(t, s.Mail(ctx, "yardmaster", "deploy freeze", "chris"))
	return s, f, d, r, func(by time.Duration) {
		t.Helper()
		now = now.Add(by)
		must(t, d.Reconcile(ctx))
	}
}

// A stalled nudge is not a delivered one, and it holds the session: herdr did
// not see the agent take it, so a person's words may share the input with it.
// The mail stays unnotified and due; nothing is typed or pressed after it,
// however long the pass waits, whatever the pane shows and however much mail
// comes; and the hold is told once, without the text.
func TestStalledNudgeHoldsTheSessionAndTypesNothingMore(t *testing.T) {
	t.Parallel()
	s, f, _, r, later := stalledSetup(t)
	ctx := context.Background()
	must(t, s.SetSetting(ctx, store.OperatorSetting, "chris", "chris"))
	r.Handle["pane"] = "p-1"
	must(t, s.SetCrewHandleFor(ctx, "yardmaster", "", r.Handle))
	agent := agentOf(t, s)
	f.stalls = true
	before, _ := s.GetCrew(ctx, "yardmaster")
	later(0)
	held, _ := s.GetCrew(ctx, "yardmaster")
	if len(f.nudges) != 1 || held.Notified != before.Notified || held.Handle[store.NudgeStalled] == nil {
		t.Fatalf("after the stall: nudges %q, notified %d (was %d), handle %v; want one nudge, the mail unnotified and the session held",
			f.nudges, held.Notified, before.Notified, held.Handle)
	}
	// The pane shows the nudge, and only the nudge, in the input: the Enter
	// that would submit it is never sent.
	f.mu.Lock()
	f.typed = true
	f.mu.Unlock()
	for _, by := range []time.Duration{time.Second, time.Minute, 10 * time.Minute} {
		later(by)
	}
	must(t, s.Mail(ctx, "yardmaster", "second", "chris"))
	f.set(agent, "working")
	later(time.Second)
	f.set(agent, "idle")
	later(10 * time.Minute)
	got, _ := s.GetCrew(ctx, "yardmaster")
	if len(f.nudges) != 1 || f.submits != 0 || got.Notified != before.Notified {
		t.Fatalf("under the hold: nudges %q, Enter %d times, notified %d (was %d); want the one nudge, no Enter and the mail unnotified",
			f.nudges, f.submits, got.Notified, before.Notified)
	}
	n, ev := kindCount(t, s, r.Journal, "session_stalled")
	if n != 1 || ev.Data["crew"] != "yardmaster" || ev.Data["what"] != "a nudge" || !strings.Contains(fmt.Sprint(ev.Data["hint"]), "yardr session nudge yardmaster --clear") {
		t.Fatalf("session_stalled %d times, last %+v; want once, naming the crew member and the command that lifts the hold", n, ev.Data)
	}
	box, err := s.UserInbox(ctx, "chris", 0, "chris")
	if err != nil || box.Unread != 1 || len(box.Mail) != 1 ||
		!strings.Contains(box.Mail[0].Text, "yardr session nudge yardmaster --clear") ||
		!strings.Contains(box.Mail[0].Text, "pane p-1") {
		t.Fatalf("operator inbox = %+v, %v; want the stalled yardmaster's pane and clear command", box, err)
	}
	// No text is stored: neither on the handle nor in the event.
	text := strings.TrimPrefix(f.nudges[0], agent+": ")
	for what, v := range map[string]any{"the handle": got.Handle, "the event": ev.Data} {
		if raw, _ := json.Marshal(v); strings.Contains(string(raw), text) {
			t.Fatalf("%s holds the nudge's text %q: %s", what, text, raw)
		}
	}
}

func TestStalledNudgeEmptyInputDoesNotHoldAndCanLift(t *testing.T) {
	t.Parallel()
	s, f, _, r, later := stalledSetup(t)
	ctx := context.Background()
	f.mu.Lock()
	f.typed, f.stalls = false, true
	f.mu.Unlock()
	later(0)
	got, _ := s.GetCrew(ctx, "yardmaster")
	if got.Handle[store.NudgeStalled] != nil || len(f.nudges) != 1 {
		t.Fatalf("empty input: nudges %q, handle %v; want no hold", f.nudges, got.Handle)
	}
	stalled, _ := kindCount(t, s, r.Journal, "session_stalled")
	if stalled != 0 {
		t.Fatalf("empty input: session_stalled %d times, want 0", stalled)
	}

	f.mu.Lock()
	f.typed, f.stalls = true, true
	f.mu.Unlock()
	must(t, s.Mail(ctx, "yardmaster", "second", "chris"))
	later(time.Second)
	got, _ = s.GetCrew(ctx, "yardmaster")
	if got.Handle[store.NudgeStalled] == nil {
		t.Fatalf("text in input: handle %v; want a hold", got.Handle)
	}
	f.mu.Lock()
	f.typed = false
	f.mu.Unlock()
	later(time.Second)
	got, _ = s.GetCrew(ctx, "yardmaster")
	if got.Handle[store.NudgeStalled] == nil {
		t.Fatalf("empty input before the agent worked: handle %v; want the hold to stay", got.Handle)
	}
	f.set(agentOf(t, s), "working")
	later(time.Second)
	got, _ = s.GetCrew(ctx, "yardmaster")
	if got.Handle[store.NudgeStalled] != nil {
		t.Fatalf("after the input emptied and the agent worked: handle %v; want the hold lifted", got.Handle)
	}
	un, ev := kindCount(t, s, r.Journal, "session_unstalled")
	if un != 1 || ev.Actor != "yard" || !strings.Contains(fmt.Sprint(ev.Data["why"]), "input empty, agent worked at") {
		t.Fatalf("session_unstalled %d times, last %+v; want one yard lift", un, ev.Data)
	}

	// Work before a later hold does not qualify as work since that hold.
	f.set(agentOf(t, s), "idle")
	must(t, s.Mail(ctx, "yardmaster", "third", "chris"))
	f.mu.Lock()
	f.typed = true
	f.stalls = true
	f.mu.Unlock()
	later(time.Second)
	f.mu.Lock()
	f.typed = false
	f.mu.Unlock()
	later(time.Second)
	got, _ = s.GetCrew(ctx, "yardmaster")
	un, _ = kindCount(t, s, r.Journal, "session_unstalled")
	if got.Handle[store.NudgeStalled] == nil || un != 1 {
		t.Fatalf("empty input without work since the new hold: handle %v, session_unstalled %d; want the hold to stay", got.Handle, un)
	}
}

// A nudge that stalled and a dialog that came in answer to it are both told:
// the dialog as nudge_held, which says what answers it.
func TestStalledNudgeAnsweredByADialogIsToldWithTheDialog(t *testing.T) {
	t.Parallel()
	s, f, _, r, later := stalledSetup(t)
	f.asks, f.line = "confirm", "Continue?"
	later(0)
	stalled, _ := kindCount(t, s, r.Journal, "session_stalled")
	n, ev := kindCount(t, s, r.Journal, "nudge_held")
	if stalled != 1 || n != 1 || ev.Data["dialog"] != "confirm" || len(f.nudges) != 1 || f.submits != 0 {
		t.Fatalf("session_stalled %d times, nudge_held %d times (%+v), nudges %q, Enter %d times; want one of each, one nudge and no Enter",
			stalled, n, ev.Data, f.nudges, f.submits)
	}
}

// stallFailingStore refuses the first holds writes of a stalled send's hold
// and the first tells session_stalled events, as a store briefly down does.
type stallFailingStore struct {
	store.API
	mu           sync.Mutex
	holds, tells int
}

func (s *stallFailingStore) SetCrewHandleFor(ctx context.Context, name, user string, h map[string]any) error {
	s.mu.Lock()
	refuse := h[store.NudgeStalled] != nil && s.holds > 0
	if refuse {
		s.holds--
	}
	s.mu.Unlock()
	if refuse {
		return errors.New("store unavailable")
	}
	return s.API.SetCrewHandleFor(ctx, name, user, h)
}

func (s *stallFailingStore) SetHandle(ctx context.Context, id string, h map[string]any) error {
	s.mu.Lock()
	refuse := h[store.NudgeStalled] != nil && s.holds > 0
	if refuse {
		s.holds--
	}
	s.mu.Unlock()
	if refuse {
		return errors.New("store unavailable")
	}
	return s.API.SetHandle(ctx, id, h)
}

func (s *stallFailingStore) LogDispatch(ctx context.Context, bead, kind, by string, data map[string]any) error {
	s.mu.Lock()
	refuse := kind == "session_stalled" && s.tells > 0
	if refuse {
		s.tells--
	}
	s.mu.Unlock()
	if refuse {
		return errors.New("store unavailable")
	}
	return s.API.LogDispatch(ctx, bead, kind, by, data)
}

// A stall whose hold or whose session_stalled the store refused is held all
// the same: nothing more is typed and the mail stays unnotified, while each
// pass writes what the store has not taken until it has the hold and the
// event, told once.
func TestStalledNudgeTheStoreRefusedIsHeldAndToldLater(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name         string
		holds, tells int
	}{{"hold refused", 3, 0}, {"event refused", 0, 3}, {"both refused", 3, 3}} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			fs := &stallFailingStore{API: storetest.New(t), holds: c.holds, tells: c.tells}
			s, f, _, r, later := stalledSetupOn(t, fs)
			ctx := context.Background()
			before, _ := s.GetCrew(ctx, "yardmaster")
			f.stalls = true
			later(0)
			f.mu.Lock()
			f.stalls, f.typed = false, true
			f.mu.Unlock()
			for range 8 {
				later(time.Minute)
			}
			got, _ := s.GetCrew(ctx, "yardmaster")
			n, _ := kindCount(t, s, r.Journal, "session_stalled")
			if len(f.nudges) != 1 || f.submits != 0 || got.Notified != before.Notified || got.Handle[store.NudgeStalled] == nil || n != 1 {
				t.Fatalf("nudges %q, Enter %d times, notified %d (was %d), handle %v, session_stalled %d times; "+
					"want the one nudge, no Enter, the mail unnotified, the hold stored and told once",
					f.nudges, f.submits, got.Notified, before.Notified, got.Handle, n)
			}
		})
	}
}

// The hold is in the store, not in the daemon's memory: a daemon that
// restarts, a fresh dispatcher on the same store that remembers nothing, types
// nothing and presses nothing either, and leaves the mail unnotified.
func TestStalledNudgeHoldSurvivesARestart(t *testing.T) {
	t.Parallel()
	s, f, _, _, later := stalledSetup(t)
	ctx := context.Background()
	f.stalls = true
	later(0)
	before, _ := s.GetCrew(ctx, "yardmaster")
	f.mu.Lock()
	f.stalls, f.typed = false, true
	f.mu.Unlock()

	d2 := &dispatch.Dispatcher{Store: s, Runners: map[string]dispatch.Runner{"fake": f}, PromptSettle: -1, PromptWait: -1}
	t.Cleanup(func() { dispatch.WaitLimitsIdle(d2) })
	for range 3 {
		must(t, d2.Reconcile(ctx))
	}
	got, _ := s.GetCrew(ctx, "yardmaster")
	if len(f.nudges) != 1 || f.submits != 0 || got.Notified != before.Notified || got.Handle[store.NudgeStalled] == nil {
		t.Fatalf("after a restart: nudges %q, Enter %d times, notified %d (was %d), handle %v; want the hold standing and nothing typed",
			f.nudges, f.submits, got.Notified, before.Notified, got.Handle)
	}
}

// ClearNudgeHold, which yardr session nudge --clear calls, lifts the hold: the
// pass after it tells what was due, all of it, and counts it told, so it is
// not typed again.
func TestClearingTheHoldTellsWhatIsDue(t *testing.T) {
	t.Parallel()
	s, f, _, _, later := stalledSetup(t)
	ctx := context.Background()
	must(t, s.SetSetting(ctx, store.OperatorSetting, "chris", "chris"))
	f.stalls = true
	later(0)
	must(t, s.Mail(ctx, "yardmaster", "second", "chris"))
	f.stalls = false
	later(time.Minute)
	if len(f.nudges) != 1 {
		t.Fatalf("typed under the hold: nudges %q", f.nudges)
	}
	if lifted, err := s.ClearNudgeHold(ctx, "yardmaster"); err != nil || !lifted {
		t.Fatalf("ClearNudgeHold = %v, %v; want the hold lifted", lifted, err)
	}
	evs, err := s.Events(ctx, "", 100)
	must(t, err)
	if !slices.ContainsFunc(evs, func(e store.Event) bool {
		return e.Kind == "nudge_hold_lifted" && e.Actor == "chris" && e.Data["crew"] == "yardmaster"
	}) {
		t.Fatalf("nudge_hold_lifted event = %+v, want actor chris and crew yardmaster", evs)
	}
	if lifted, err := s.ClearNudgeHold(ctx, "yardmaster"); err != nil || lifted {
		t.Fatalf("ClearNudgeHold again = %v, %v; want no hold to lift", lifted, err)
	}
	after, err := s.Events(ctx, "", 100)
	must(t, err)
	liftedEvents := 0
	for _, e := range after {
		if e.Kind == "nudge_hold_lifted" {
			liftedEvents++
		}
	}
	if liftedEvents != 1 {
		t.Fatalf("nudge_hold_lifted events after a no-op clear = %+v; want one event", after)
	}
	later(time.Second)
	got, _ := s.GetCrew(ctx, "yardmaster")
	page, err := s.InboxFor(ctx, "yardmaster", "", 5)
	must(t, err)
	if len(f.nudges) != 2 || !strings.Contains(f.nudges[1], "2 new") || got.Notified != page.Last || got.Handle[store.NudgeStalled] != nil {
		t.Fatalf("after the hold was lifted: nudges %q, notified %d (the last is %d), handle %v; want the two mails told once",
			f.nudges, got.Notified, page.Last, got.Handle)
	}
	later(time.Minute) // inside renudgeAfter: told, so not due again yet
	if len(f.nudges) != 2 {
		t.Fatalf("a mail that was told is typed again: nudges %q", f.nudges)
	}
}

// The dispatcher's delivery of a pending first prompt goes the same way. One
// for an agent at a dialog is not typed, not counted as a delivery and not
// called lost. One that stalls and is not in the input (the agent took it
// unseen or dropped it) holds nothing: the pane tells whether it arrived, and
// it is sent again if it did not. One that stalls and sits in the input stays
// pending and holds the session: no Enter, nothing more typed, and one
// session_stalled that says so, until the hold is lifted. One that appears in
// the input later is held before the dispatcher presses Enter.
func TestStalledDeliveryOfAPendingPromptHoldsTheSession(t *testing.T) {
	t.Parallel()
	s, f, d := crewSetup(t, store.CrewMember{})
	ctx := context.Background()
	f.blocked = true
	must(t, d.Reconcile(ctx))
	agent := agentOf(t, s)
	r, err := s.GetCrew(ctx, "yardmaster")
	must(t, err)

	f.set(agent, "idle")
	f.atDialog = true
	for range 3 {
		must(t, d.Reconcile(ctx))
	}
	r2, _ := s.GetCrew(ctx, "yardmaster")
	if lost, _ := kindCount(t, s, r.Journal, "session_prompt_lost"); len(f.nudges) != 0 || lost != 0 ||
		r2.Handle[store.PendingPrompt] == nil || r2.Handle["prompt_sends"] != nil {
		t.Fatalf("at a dialog: nudges %q, session_prompt_lost %d times, handle %v", f.nudges, lost, r2.Handle)
	}

	f.atDialog, f.stalls, f.took = false, true, true
	must(t, d.Reconcile(ctx))
	r2, _ = s.GetCrew(ctx, "yardmaster")
	if n, _ := kindCount(t, s, r.Journal, "session_stalled"); n != 0 || len(f.nudges) != 1 || r2.Handle[store.NudgeStalled] != nil || r2.Handle[store.PendingPrompt] == nil {
		t.Fatalf("a stall with nothing in the input: session_stalled %d times, nudges %q, handle %v; want no hold and the prompt pending", n, f.nudges, r2.Handle)
	}

	// Not shown, so lost and sent again: now it sits in the input.
	f.took = false
	must(t, d.Reconcile(ctx))
	f.stalls = false
	must(t, d.Reconcile(ctx))
	must(t, d.Reconcile(ctx))
	stalled, ev := kindCount(t, s, r.Journal, "session_stalled")
	typed, _ := kindCount(t, s, r.Journal, "session_prompt_typed")
	prompted, _ := kindCount(t, s, r.Journal, "session_prompted")
	r2, _ = s.GetCrew(ctx, "yardmaster")
	if len(f.nudges) != 2 || f.submits != 0 || stalled != 1 || ev.Data["what"] != "the first prompt" || typed != 0 || prompted != 0 ||
		r2.Handle[store.PendingPrompt] == nil || r2.Handle[store.NudgeStalled] == nil {
		t.Fatalf("after the stall: nudges %q, Enter %d times, session_stalled %d times (%+v), session_prompt_typed %d, session_prompted %d, handle %v; "+
			"want two nudges, no Enter, the hold told once and the prompt still pending", f.nudges, f.submits, stalled, ev.Data, typed, prompted, r2.Handle)
	}

	// Lifted, the prompt goes on as any pending one does: this one is the
	// whole of the input, so the usual pass submits it.
	if lifted, err := s.ClearNudgeHold(ctx, "yardmaster"); err != nil || !lifted {
		t.Fatalf("ClearNudgeHold = %v, %v; want the hold lifted", lifted, err)
	}
	must(t, d.Reconcile(ctx))
	must(t, d.Reconcile(ctx))
	prompted, _ = kindCount(t, s, r.Journal, "session_prompted")
	r2, _ = s.GetCrew(ctx, "yardmaster")
	if len(f.nudges) != 2 || f.submits != 1 || prompted != 1 || r2.Handle[store.PendingPrompt] != nil || r2.Handle[store.NudgeStalled] != nil {
		t.Fatalf("after the hold was lifted: nudges %q, Enter %d times, session_prompted %d times, handle %v", f.nudges, f.submits, prompted, r2.Handle)
	}

	s2, f2, d2 := crewSetup(t, store.CrewMember{})
	f2.blocked = true
	must(t, d2.Reconcile(ctx))
	agent = agentOf(t, s2)
	f2.set(agent, "idle")
	f2.stalls, f2.took = true, true
	must(t, d2.Reconcile(ctx))
	crew, _ := s2.GetCrew(ctx, "yardmaster")
	if len(f2.nudges) != 1 || crew.Handle[store.NudgeStalled] != nil {
		t.Fatalf("a stall with nothing in the input: nudges %q, handle %v; want one nudge and no hold", f2.nudges, crew.Handle)
	}
	f2.mu.Lock()
	f2.stalls, f2.typed = false, true
	f2.mu.Unlock()
	for range 3 {
		must(t, d2.Reconcile(ctx))
	}
	stalled, ev = kindCount(t, s2, crew.Journal, "session_stalled")
	crew, _ = s2.GetCrew(ctx, "yardmaster")
	if len(f2.nudges) != 1 || f2.submits != 0 || stalled != 1 || ev.Data["what"] != "the first prompt" || crew.Handle[store.NudgeStalled] == nil {
		t.Fatalf("typed on a later pass: nudges %q, Enter %d times, session_stalled %d times (%+v), handle %v; want one nudge, no Enter and the hold told once",
			f2.nudges, f2.submits, stalled, ev.Data, crew.Handle)
	}
	if lifted, err := s2.ClearNudgeHold(ctx, "yardmaster"); err != nil || !lifted {
		t.Fatalf("ClearNudgeHold = %v, %v; want the hold lifted", lifted, err)
	}
	must(t, d2.Reconcile(ctx))
	must(t, d2.Reconcile(ctx))
	if prompted, _ := kindCount(t, s2, crew.Journal, "session_prompted"); len(f2.nudges) != 1 || f2.submits != 1 || prompted != 1 {
		t.Fatalf("after the hold was lifted: nudges %q, Enter %d times, session_prompted %d times; want it submitted once", f2.nudges, f2.submits, prompted)
	}
}

// A stalled context-handoff nudge (not an inbox one) holds the session as
// well, and is never typed again.
func TestStalledContextNudgeHoldsTheSession(t *testing.T) {
	t.Parallel()
	s, f, d := crewSetup(t, store.CrewMember{})
	ctx := context.Background()
	now := time.Now()
	dispatch.SetClock(d, func() time.Time { return now })
	f.ctxOK, f.ctxUsed, f.stalls, f.took = true, 120000, true, true
	f.typed = true
	must(t, d.Reconcile(ctx)) // start
	must(t, d.Reconcile(ctx)) // idle at 60%: asked, stalls
	for range 3 {
		now = now.Add(time.Second)
		must(t, d.Reconcile(ctx))
	}
	now = now.Add(time.Hour)
	must(t, d.Reconcile(ctx))
	got, _ := s.GetCrew(ctx, "yardmaster")
	if len(f.nudges) != 1 || f.submits != 0 || got.Handle[store.NudgeStalled] == nil {
		t.Fatalf("nudges %q, Enter %d times, handle %v; want the one nudge, no Enter and the hold", f.nudges, f.submits, got.Handle)
	}
}

// An agent at a dialog is typed nothing (herdr's agent_blocked): the nudge's
// Enter would answer the dialog. The nudge is held and still due, one
// nudge_held says so for as long as it is, and it is typed once the dialog
// is gone; a dialog later is said again.
func TestNudgeForAnAgentAtADialogIsHeldAndSaidOnce(t *testing.T) {
	t.Parallel()
	s, f, _, r, later := stalledSetup(t)
	f.atDialog = true
	for range 3 {
		later(time.Minute)
	}
	n, ev := kindCount(t, s, r.Journal, "nudge_held")
	if len(f.nudges) != 0 || f.submits != 0 || n != 1 {
		t.Fatalf("at a dialog: nudges %q, Enter %d times, nudge_held %d times, want none, none and one", f.nudges, f.submits, n)
	}
	if ev.Data["crew"] != "yardmaster" || !strings.Contains(fmt.Sprint(ev.Data["reason"]), "dialog") {
		t.Fatalf("nudge_held = %+v", ev.Data)
	}
	checkInboxShown(t, s)
	page, err := s.Inbox(context.Background(), "yardmaster", 0)
	must(t, err)
	f.atDialog = false
	later(time.Minute)
	later(time.Minute)
	if len(f.nudges) != 1 || !strings.Contains(f.nudges[0], "mail from chris: deploy freeze") {
		t.Fatalf("after the dialog: nudges %q, want the one that was due", f.nudges)
	}
	f.atDialog = true
	must(t, s.Mail(context.Background(), "yardmaster", "second", "chris"))
	later(time.Minute)
	later(time.Minute)
	if n, _ := kindCount(t, s, r.Journal, "nudge_held"); n != 2 || len(f.nudges) != 1 {
		t.Fatalf("at a dialog again: nudge_held %d times, nudges %q", n, f.nudges)
	}
	checkInboxShown(t, s, page.Last)
}
