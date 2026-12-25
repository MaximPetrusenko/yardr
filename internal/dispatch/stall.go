package dispatch

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"strings"
	"sync"
	"time"

	"yardr.dev/yardr/internal/store"
)

// A session whose agent never got going: it was given its first prompt, was
// idle every time the dispatcher looked since, and has left nothing behind
// (no note, no commit, no change in its worktree). That is what an agent
// looks like whose first request was refused: a model it may not use, no
// login, no credit. Its TUI starts, the error shows in its pane, and it
// sits idle. Waiting for the idle limit (30m) would hold the bead, the
// group's slot and every bead after it meanwhile, so it is reported as
// session_stalled as soon as it has been idle for the group's `stall`
// (default 2m; "off" or "0" turns it off), with the pane's last lines.
//
// Until the stalled session is ended (`yardr bead release`), gets going
// after all, or the group's model changes, the group starts no further
// session with the same model: each would stall the same way. (A session
// that waits for the window of a usage limit holds its group back likewise:
// see holdBack.)
const DefaultStallLimit = 2 * time.Minute

// DefaultCrewBlockedLimit is how long a crew session may stand blocked
// before the operator is told, once per block: a blocked crew member halts
// the line, so nearer the stall limit than the idle one, with ten passes
// of confirmation at the default interval.
const DefaultCrewBlockedLimit = 5 * time.Minute

// DefaultCrewBlockedMailLimit is the limit instead while mail from a person
// waits unread in the blocked session's inbox: the person is waiting on that
// session, and the dialog it stands at is what keeps it from reading their
// mail, so the wait is told after a minute.
const DefaultCrewBlockedMailLimit = time.Minute

// Handle keys: when session_stalled was raised for the session, and the
// model its agent was started with. They are kept on the handle, not in
// memory, so a daemon that replaces itself still holds the group back.
const (
	StalledAt    = "stalled_at"
	StalledModel = "stalled_model"
)

// stallTail is how many lines of the pane a session_stalled event carries,
// and a session_idle, a session_harness_error and a session_blocked with it.
const stallTail = 20

// Tailer is implemented by runners that can show what a session's agent
// last printed (a herdr pane). A stalled session's event carries it, so its
// reader sees the agent's own error.
type Tailer interface {
	Tail(ctx context.Context, handle map[string]any, lines int) (string, error)
}

// CutTail is the last n lines of what a session printed that say something,
// cut to what an event has room for: a pane's text and the end of an exec
// session's log are cut alike, so that an event carries either.
func CutTail(text string, n int) string {
	var lines []string
	for _, l := range strings.Split(text, "\n") {
		// Blank lines and trailing space are dropped: a TUI's screen is
		// mostly both.
		if l = strings.TrimRight(l, " \t\r"); strings.TrimSpace(l) != "" {
			lines = append(lines, l)
		}
	}
	tail := strings.Join(lines[max(len(lines)-n, 0):], "\n")
	// An event is no place for a screenful of one long line.
	const maxTail = 4000
	if len(tail) > maxTail {
		tail = "…" + strings.ToValidUTF8(tail[len(tail)-maxTail:], "")
	}
	return tail
}

// KeyPresser is implemented by runners that can press a key in a session's
// pane. A person's pick on the card of a crew session blocked at a numbered
// dialog is pressed with it: the yard knows no dialog by name, only the
// digits the screen numbers its answers with.
type KeyPresser interface {
	PressKey(ctx context.Context, handle map[string]any, key string) error
}

// Worker is implemented by runners that can tell whether a session has
// changed anything where it works (a commit, an edited file) since it
// started.
type Worker interface {
	Worked(ctx context.Context, handle map[string]any) (bool, error)
}

// prompted notes that s's agent has just been given its first prompt; from
// here the dispatcher watches whether it ever gets going. Only this process
// saw the prompt go out: a daemon that replaced itself since does not judge
// the sessions it inherited, which the idle limit still covers.
func (d *Dispatcher) prompted(r Runner, id string) {
	if _, ok := r.(Statuser); ok {
		d.mem(id).fresh = d.now()
	}
}

// stall reports s as stalled when its agent has been idle since its first
// prompt for the group's stall limit and has done nothing. It is called on
// every pass that finds s idle, and judges a session once. s.Handle is
// updated with the mark it stores.
func (d *Dispatcher) stall(ctx context.Context, r Runner, s *store.Session, g store.Group) {
	m := d.mem(s.ID)
	since := m.fresh
	// A prompt still on the handle has not arrived yet, and one yardr is
	// about to give again (harness.go) has not been answered yet.
	if since.IsZero() || s.Handle[store.PendingPrompt] != nil || s.Handle[harnessRetryAt] != nil {
		return
	}
	lim, on := limit(g.Config, "stall", DefaultStallLimit, true)
	if !on {
		m.fresh = time.Time{}
		return
	}
	idleFor := d.now().Sub(since)
	if idleFor < lim {
		return
	}
	worked, err := d.worked(ctx, r, *s)
	if err != nil {
		d.Log.Warn("cannot tell whether an idle session did anything; asking again", "session", s.ID, "err", err)
		return
	}
	m.fresh = time.Time{}
	if worked {
		return
	}

	model := ""
	if b, err := d.Store.GetBead(ctx, s.Bead); err == nil {
		model = modelFor(g, *b)
	}
	tail, _ := d.paneTail(ctx, r, *s)
	d.Log.Warn("session stalled: idle since its first prompt, nothing done", "session", s.ID, "bead", s.Bead,
		"group", s.Group, "model", model)
	data := map[string]any{"session": s.ID, "group": s.Group, "stage": s.Stage, "model": model,
		"idle": round(idleFor).String(), "limit": lim.String(), "tail": tail,
		"hint": "the agent did nothing with its first prompt; its pane's last lines are in tail. " +
			"The group starts no further session with this model until this one is ended " +
			"(`yardr bead release " + s.Bead + "`) or the group's model changes"}
	if look := s.Handle[PromptLook]; look != nil {
		data[PromptLook] = look
	}
	d.raise(ctx, beadSession{s}, "session_stalled", data)
	d.setHandle(ctx, beadSession{s}, withHandle(withHandle(s.Handle, StalledAt, d.now().UTC().Format(time.RFC3339)), StalledModel, model))
}

// worked reports whether s has left anything behind: an event on its bead
// by its agent (a note, a move) since it started, or, where the runner can
// tell, a change where it works.
func (d *Dispatcher) worked(ctx context.Context, r Runner, s store.Session) (bool, error) {
	evs, err := d.Store.Events(ctx, s.Bead, returnsPage)
	if err != nil {
		return false, err
	}
	agent, _ := s.Handle["agent"].(string)
	for _, e := range evs {
		if e.At.Before(s.StartedAt) || e.Actor == actor {
			continue
		}
		// A runner that names its agent tells its events from a human's or
		// the yardmaster's on the same bead; otherwise anyone's count.
		if agent == "" || e.Actor == agent {
			return true, nil
		}
	}
	if w, ok := r.(Worker); ok {
		return w.Worked(ctx, s.Handle)
	}
	return false, nil
}

// quotaHeld reports an observed quota stop holding its model, with or without a reset.
func quotaHeld(handle map[string]any) bool {
	return handle[HarnessErrorKey] == ReasonRateLimited && handle[harnessResetModel] != nil
}

// holdBack notes, for this pass (see paused), the models s's group starts
// no further session with because of s: the one s stalled on, and the one s
// waits with for its usage limit, including one whose reset is unknown,
// where the next session would stop on the same limit and wait beside it.
// It reads s's handle and, for an older reset wait with no saved model, its
// bead and current group configuration: no provider is asked.
func (d *Dispatcher) holdBack(ctx context.Context, s store.Session, g store.Group) {
	hold := func(model string) {
		if d.paused[s.Group] == nil {
			d.paused[s.Group] = map[string]string{}
		}
		d.paused[s.Group][model] = s.ID
	}
	// The wait is on the handle only while it lasts: it goes when the agent
	// is prompted at the reset, and when it is seen doing anything before.
	if _, _, model, waits := ResetWait(s.Handle); waits || quotaHeld(s.Handle) {
		if saved, ok := s.Handle[harnessResetModel].(string); ok {
			model = saved
		}
		// Sessions already waiting when this version starts have no model
		// key yet. Recover it from the bead and current group configuration
		// so their wait still holds the model they would otherwise start.
		if _, hasModel := s.Handle[harnessResetModel]; !hasModel {
			if b, err := d.Store.GetBead(ctx, s.Bead); err == nil {
				model = modelFor(g, *b)
			}
		}
		hold(model)
	}
	if s.Handle[StalledAt] == nil {
		return
	}
	// A stalled agent someone got going again (it is working, or asks its
	// human something) no longer says anything about its model.
	if st := d.mem(s.ID).status; st != "idle" && st != "done" {
		return
	}
	model, _ := s.Handle[StalledModel].(string)
	hold(model)
}

// holdStalled puts a stalled-send hold on the session and tells it. text is
// what was typed, where it is a nudge the lift may still submit.
func (d *Dispatcher) holdStalled(ctx context.Context, s supervised, what, text string) {
	at := d.now().UTC().Format(time.RFC3339)
	h := withHandle(s.handle(), store.NudgeStalled, at)
	err := s.put(ctx, d.Store, h)
	s.keep(h)
	hold := func(ctx context.Context) error {
		cur, err := s.stored(ctx, d.Store)
		if err != nil || cur["pane"] != h["pane"] {
			return gone(err) // one started again since is not the one that stalled
		}
		return s.put(ctx, d.Store, withHandle(cur, store.NudgeStalled, at))
	}
	d.stalledOnce(ctx, s.key(), err, hold, text, func(ctx context.Context) error {
		return d.tellStall(ctx, s.journal(), s.who(map[string]any{}), h, what)
	})
}

// liftHeldNudge ends the hold a stalled send left on s once its input is
// known to be free again, by the first bound that says so. It lifts the hold
// of s alone, whose pane it read: another session of the same crew member may
// still have a person's words in its input.
func (d *Dispatcher) liftHeldNudge(ctx context.Context, r Runner, s supervised) {
	now, key, handle := d.now().UTC(), s.key(), s.handle()
	set := d.stallSet()
	set.mu.Lock()
	if set.m == nil {
		set.m = map[string]*stallUntaken{}
	}
	u := set.m[key]
	if u == nil {
		u = &stallUntaken{}
		set.m[key] = u
	}
	u.heldAt, u.bodySeenAt, u.unreadableSeenAt = cmp.Or(u.heldAt, now), cmp.Or(u.bodySeenAt, now), cmp.Or(u.unreadableSeenAt, now)
	set.mu.Unlock()

	lift := func(why string) {
		cur, err := s.stored(ctx, d.Store)
		if err != nil || cur[store.NudgeStalled] == nil || cur["pane"] != handle["pane"] {
			return
		}
		if s.put(ctx, d.Store, withoutHandle(cur, store.NudgeStalled)) != nil {
			return
		}
		set.mu.Lock()
		if set.m[key] == u {
			delete(set.m, key)
		}
		set.mu.Unlock()
		d.raise(ctx, s, "session_unstalled", map[string]any{"why": why})
	}
	if dr, ok := r.(DialogReader); ok {
		if dialog, _, err := dr.InputDialog(ctx, handle); err == nil && dialog != "" {
			lift("dialog shown")
			return
		}
	}
	if lr, ok := r.(LoginReader); ok {
		if line, err := lr.InputLogin(ctx, handle); err == nil && line != "" {
			lift("dialog shown")
			return
		}
	}
	if empty, ok := r.(InputEmptier); ok {
		if isEmpty, err := empty.InputEmpty(ctx, handle); err == nil && isEmpty {
			lift("input empty")
			return
		}
	}
	if sub, ok := r.(PromptSubmitter); ok && u.text != "" {
		typed, err := sub.PromptTyped(ctx, handle, u.text)
		if err == nil && typed && now.Sub(u.heldAt) >= stallOwnSubmitWait && sub.SubmitPrompt(ctx, handle) == nil {
			lift("own text submitted")
			return
		}
	}
	hash, readable := "", false
	if reader, ok := r.(InputBodyReader); ok {
		text, clean, err := reader.InputBody(ctx, handle)
		hash, readable = text, clean && err == nil
	}
	set.mu.Lock()
	changed := readable && (u.bodyHash == "" || u.bodyHash != hash)
	if changed {
		u.bodyHash, u.bodySeenAt = hash, now
	}
	set.mu.Unlock()
	switch {
	case !readable && now.Sub(u.unreadableSeenAt) >= stallUnreadableWait:
		lift("input unreadable 5m")
	case readable && !changed && now.Sub(u.bodySeenAt) >= stallUnchangedWait:
		lift("text unchanged 10m")
	}
}

func gone(err error) error {
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	return err
}

// stallsUntaken are stalls the store has not fully taken: hold or telling. A session whose hold the
// store refused is held all the same (stallHeld), and each pass tries what
// is left again (retryStalls), the hold before its telling, so a failed
// write neither lets a later pass type into the pane nor leaves the session
// held with nobody told. Crew workers reach the pass's set through host. It
// is the daemon's memory.
type stallsUntaken struct {
	mu sync.Mutex
	m  map[string]*stallUntaken
}

// stallUntaken is what of one stall is left; a step is nil once taken.
type stallUntaken struct {
	hold, tell       func(context.Context) error
	text             string
	heldAt           time.Time
	bodyHash         string
	bodySeenAt       time.Time
	unreadableSeenAt time.Time
}

func (d *Dispatcher) stallSet() *stallsUntaken {
	if d.host != nil {
		return &d.host.stalls
	}
	return &d.stalls
}

// stallHeld reports whether h holds key or the store has not taken its hold.
func (d *Dispatcher) stallHeld(key string, h map[string]any) bool {
	if h[store.NudgeStalled] != nil {
		return true
	}
	set := d.stallSet()
	set.mu.Lock()
	defer set.mu.Unlock()
	if h != nil && set.m[key] != nil && set.m[key].hold == nil && set.m[key].text != "" {
		delete(set.m, key)
	}
	return set.m[key] != nil && set.m[key].hold != nil
}

// stalledOnce settles the stall the session of key just had, whose hold
// the store took unless err; hold is nil for one whose handle the caller
// writes, and tell says it.
func (d *Dispatcher) stalledOnce(ctx context.Context, key string, err error, hold func(context.Context) error, text string, tell func(context.Context) error) {
	if err != nil {
		d.Log.Warn("hold a session whose send stalled: the session is held all the same, and the hold written again", "session", key, "err", err)
	} else {
		hold = nil
	}
	now := d.now().UTC()
	u := &stallUntaken{hold: hold, tell: tell, text: text, heldAt: now, bodySeenAt: now, unreadableSeenAt: now}
	set := d.stallSet()
	set.mu.Lock()
	if set.m == nil {
		set.m = map[string]*stallUntaken{}
	}
	if set.m[key] != nil {
		set.mu.Unlock()
		return
	}
	set.m[key] = u
	set.mu.Unlock()
	d.settleStall(ctx, key, u)
}

// retryStalls tries again what is left of each untaken stall.
func (d *Dispatcher) retryStalls(ctx context.Context) {
	set := d.stallSet()
	set.mu.Lock()
	left := maps.Clone(set.m)
	set.mu.Unlock()
	for key, u := range left {
		d.settleStall(ctx, key, u)
	}
}

// settleStall does what of u is left for key, the hold before its telling,
// and keeps the rest for a later pass, unless a newer stall replaced u.
func (d *Dispatcher) settleStall(ctx context.Context, key string, u *stallUntaken) {
	set := d.stallSet()
	set.mu.Lock()
	if set.m[key] != u {
		set.mu.Unlock()
		return
	}
	next := *u
	set.mu.Unlock()
	if next.hold != nil && next.hold(ctx) == nil {
		next.hold = nil
	}
	if next.hold == nil && next.tell != nil && next.tell(ctx) == nil {
		next.tell = nil
	}
	set.mu.Lock()
	if set.m[key] == u {
		if set.m[key] = &next; next.tell == nil {
			if next.text == "" {
				delete(set.m, key)
			}
		}
	}
	set.mu.Unlock()
	if next.tell != nil {
		d.lookAt(d.now().Add(d.PromptWait))
	}
}

// tellStall says once, as session_stalled on journal, that what yardr typed
// into the pane of handle stalled. who names the session as an event's data
// does, and what was typed is not kept.
func (d *Dispatcher) tellStall(ctx context.Context, journal string, who, handle map[string]any, what string) error {
	name, _ := who["session"].(string)
	if name == "" {
		name, _ = who["crew"].(string)
	}
	data := map[string]any{"what": what, "hint": "yardr typed " + what + " into the agent's pane and herdr did not see the agent start on it, " +
		"so a person's words may be in its input. the hold ends itself within the input bounds; " +
		"`yardr session nudge " + name + " --clear` lifts it at once"}
	if pane, _ := handle["pane"].(string); pane != "" {
		data["pane"] = pane
	}
	maps.Copy(data, who)
	err := d.Store.LogDispatch(ctx, journal, "session_stalled", actor, data)
	if err != nil {
		d.Log.Warn("tell a stalled send: told again next pass", "who", who, "err", err)
	} else {
		d.Log.Warn("what yardr typed stalled: nothing more is typed into the session until its hold is lifted", "who", who, "what", what)
	}
	return err
}

// modelFor is the model a session of g for b starts with: the bead's
// metadata.model, else the group's; "" is the agent's own default.
func modelFor(g store.Group, b store.Bead) string {
	if m, _ := b.Metadata["model"].(string); m != "" {
		return m
	}
	m, _ := g.Config["model"].(string)
	return m
}
