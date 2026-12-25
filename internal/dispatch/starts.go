package dispatch

import (
	"context"
	"maps"
	"reflect"

	"yardr.dev/yardr/internal/store"
)

// Starts run off the pass (design 2026-10-26-yardr-frbj section 3.1): route
// and keepSession still make every decision in the pass, route's claim of
// the bead with it, and only the call that starts the session moves. A pass
// that waited on it waited on every later step and the next pass behind it,
// so one hung fetch or herdr call stalled reaping, the crew and every group;
// off the pass it stalls only the next start of its own group or crew
// member, which the pass has not handed over yet.
//
// The store stays the only durable truth: a start writes its outcome there
// first, and then lands what only the pass may do for it (the group's
// outage, a crew member's count of failures, the session's memory), which
// the pass runs at the head of the next Reconcile. A daemon that dies in
// between loses nothing: the session in the store is the record, judged by
// the next daemon's reap.

// starts runs the starts of one kind off the pass, at most one at a time for
// each key: a bead's group, or a crew member, whose line session and
// conversations take turns. There is no queue. The pass hands a start over
// only for a key that has none in flight, and a later pass asks again.
// Everything here is the pass's own but landed, which the starts send on.
type starts struct {
	// inFlight is key -> the session being started, from the hand-over until
	// the pass has applied what the start landed. So nothing is handed over
	// in the gap between a failure and the outage or backoff it records.
	inFlight map[string]string
	landed   chan landedStart
	// run is the context of the daemon's loop and notify its poke, both set
	// for Run's life. With none, a pass runs alone: its starts are on the
	// pass's own context, and it settles them before it returns.
	run    context.Context
	notify func()
}

// landedStart is a finished start's follow-up, for the pass to apply.
type landedStart struct {
	key   string
	apply func(context.Context)
}

// hand runs start, which starts session for key, beside the pass. What start
// returns is applied by the pass. The caller has checked that key has nothing
// in flight.
func (p *starts) hand(ctx context.Context, key, session string, start func(context.Context) (apply func(context.Context))) {
	if p.inFlight == nil {
		p.inFlight, p.landed = map[string]string{}, make(chan landedStart, 64)
	}
	p.inFlight[key] = session
	landed, notify := p.landed, p.notify
	if p.run != nil {
		ctx = p.run
	}
	go func() {
		landed <- landedStart{key, start(ctx)}
		if notify != nil {
			notify() // its follow-up can be applied, and the next start handed over
		}
	}()
}

// drain applies what has landed, in the order it arrived. It is called at the
// head of a pass, before anything reads the sessions or starts another.
func (p *starts) drain(ctx context.Context) {
	for {
		select {
		case l := <-p.landed:
			p.apply(ctx, l)
		default:
			return
		}
	}
}

// settle is a pass run alone finishing what it handed over, with no loop to
// wake for the next pass's drain. Under Run it does nothing, so a pass there
// never waits on a start.
func (p *starts) settle(ctx context.Context) {
	for p.run == nil && len(p.inFlight) > 0 {
		p.apply(ctx, <-p.landed)
	}
}

func (p *starts) apply(ctx context.Context, l landedStart) {
	delete(p.inFlight, l.key)
	l.apply(ctx)
}

// starting says whether session's start is in flight here.
func (p *starts) starting(session string) bool {
	for _, s := range p.inFlight {
		if s == session {
			return true
		}
	}
	return false
}

// startBead is one bead's start, off the pass: call the runner, record what
// it opened, and write the outcome to the store. It touches nothing of the
// pass's: that is in the follow-up it returns.
//
// The context carries no overall bound of its own, and that is a
// derivation, not an omission: the longest healthy herdr start sums well
// past ten minutes of calls each inside its own bound (design section
// 2.3), so any aggregate short enough to end a wedged start sooner could
// also end a slow but healthy one. The per-call bounds stay the only
// bounds. The same holds for a crew member's start (startCrew).
func (d *Dispatcher) startBead(ctx context.Context, job Job, runner Runner) (apply func(context.Context)) {
	sess, group := job.Session, job.Group
	// The pass chose the runner before the claim. A group edit before
	// the claim must reach Start even if the pass had read the group already.
	if g, err := d.Store.GetGroup(ctx, group.Name); err != nil {
		d.Log.Warn("starting with the pass's group config", "group", group.Name, "session", sess.ID, "err", err)
	} else {
		group.Config = g.Config
		job.Group = group
	}
	handle, err := runner.Start(ctx, job)
	d.noteHomeStarted(startedBeadHome(job.Bead.ID, job.Bead.Stage, group.Name, sess.ID, group.Runner, handle), err)
	// end ends the session of a start that failed, and keeps what Start
	// created so that teardown can clean it up.
	end := func(state, reason string) {
		if err := d.Store.EndSession(ctx, sess.ID, state, reason); err != nil {
			d.Log.Error("end session", "session", sess.ID, "err", err)
		}
		if len(handle) > 0 {
			_ = d.Store.SetHandle(ctx, sess.ID, handle)
		}
	}
	switch {
	case err == nil:
		if merr := d.Store.MarkRunning(ctx, sess.ID, handle); merr != nil {
			d.Log.Error("mark running", "session", sess.ID, "err", merr)
			// Keep what Start created where the store can still hold
			// it, as a partial handle is kept above: teardown and
			// reap read the handle from the store, and a session
			// left starting with none could close nothing.
			if len(handle) > 0 {
				if serr := d.Store.SetHandle(ctx, sess.ID, handle); serr != nil {
					d.Log.Error("keep handle of a session that could not be marked running", "session", sess.ID, "err", serr)
				}
			}
		}
		return func(ctx context.Context) {
			d.runtimeUp(ctx, group)
			// A prompt the runner could not deliver yet is watched from
			// its delivery (see alive).
			if handle[store.PendingPrompt] == nil {
				d.prompted(runner, sess.ID)
			}
		}
	case isBeadBlocked(err):
		// The runner could not safely start this bead: keep the failure
		// on the bead, with the reason, and wait for a person to fix and
		// release it; it counts against neither retries nor the group.
		end("aborted", err.Error())
		_ = d.Store.LogDispatch(ctx, job.Bead.ID, "session_blocked", actor, map[string]any{
			"session": sess.ID, "stage": job.Bead.Stage, "reason": err.Error(),
		})
		if _, holdErr := d.Store.SetHold(ctx, job.Bead.ID, true, store.Expect{}, actor); holdErr != nil {
			d.Log.Error("hold bead after blocked start", "bead", job.Bead.ID, "err", holdErr)
		}
		return func(context.Context) { d.forget(sess.ID) }
	case IsRuntime(err) || IsBlocked(err):
		// Not the bead's fault: abort the session (no failure) and leave
		// the bead for the next try, once the group's outage is over.
		end("aborted", err.Error())
		return func(ctx context.Context) {
			d.runtimeDown(ctx, group, err)
			d.forget(sess.ID)
		}
	default:
		// The failure a start dies with may be named in its pane: a
		// harness that printed its help there is told of in the reason
		// itself, before teardown closes the pane (startusage.go).
		reason := d.startFailureReason(ctx, runner, handle, err.Error())
		d.Log.Info("session ended", "session", sess.ID, "bead", job.Bead.ID, "state", "failed", "reason", reason)
		end("failed", reason)
		return func(context.Context) {
			// As end does for a session the pass itself ends: wait out
			// the backoff before the bead is dispatched again.
			d.retryAfter[job.Bead.ID] = d.now().Add(d.Backoff)
			d.forget(sess.ID)
		}
	}
}

// crewJob is one crew session keepSession decided needs a start: the
// session as the pass left it (the member's definition, its user and a
// mirror of the session's state), the runner that starts it and the same
// runner as the pass reads it through, which stops and closes leftovers.
type crewJob struct {
	session memberSession
	runner  Runner
	starter CrewRunner
	// fallbackModel is the fallback model this start runs on, where the
	// session it replaces was on its fallback and its return time is
	// still ahead (crewFallbackJob): session's member is a clone with
	// it as its model, and fallbackReturnAt is stamped with it onto the
	// new session's handle. Both empty for a start on the member's own
	// model.
	fallbackModel    string
	fallbackReturnAt string
	// switchMark is the switch of the member's settings this start is made
	// with (store.CrewSwitch.Mark), stamped onto the new session's handle: ""
	// where none stood when the pass read the member.
	switchMark string
	// read is the member's config as the pass read it, which the job was
	// decided from: session's member may be a clone on its fallback model.
	read map[string]any
}

// reserveCrew puts the start of cj on record, and then reads the settings it
// was decided from once more. Until the record is there a change of them finds
// no session to move (store.PutCrewSettings) and keeps no switch, so a start
// that went on from the pass's reading would run on the old settings with
// nothing left to say so. Read after it, they are either still the pass's, and
// a later change finds this start under way, or they are not: then false is
// answered, the record is taken back and the next pass decides the start anew.
// Nothing is open by then, so that is no failed start.
//
// The record names no herdr session: until the pane is recorded, a change of
// that setting could have the workspace opened in another session than the panes
// already running. What a failed start left on record stays beside it: a pane
// the daemon could not close is the crew member's while its shell runs
// (store.paneCrew), also when this start opens none.
func (d *Dispatcher) reserveCrew(ctx context.Context, cj *crewJob) (bool, error) {
	name, user, left := cj.session.member.Name, cj.session.user, cj.session.st.Starting
	starting := maps.Clone(left)
	if starting == nil {
		starting = map[string]any{}
	}
	starting[store.HandleHerdrSession] = ""
	starting[store.HandleSwitch] = cj.switchMark
	if err := d.Store.CrewStartingFor(ctx, name, user, starting); err != nil {
		return false, err
	}
	r, err := d.Store.GetCrew(ctx, name)
	if err != nil {
		return false, err
	}
	if !reflect.DeepEqual(r.Config, cj.read) {
		return false, d.Store.CrewStartingFor(ctx, name, user, left)
	}
	cj.switchMark = r.Switch.Mark()
	return true, nil
}

// startCrew is one crew session's start, off the pass. It is on record before
// the runner is asked (reserveCrew), the runner records its pane and this adds
// CrewStartedFor, so the store holds the session's state before the pass hears
// of it; what a failed start left open is stopped by the follow-up
// (crewStartFailed), in the pass.
func (d *Dispatcher) startCrew(ctx context.Context, cj crewJob) (apply func(context.Context)) {
	s := cj.session
	def := s.member
	var handle map[string]any
	reserved, err := d.reserveCrew(ctx, &cj)
	if err == nil && !reserved {
		return func(context.Context) {
			d.Log.Info("crew session's settings changed before its start", "crew", def.Name, "session", s.label())
		}
	}
	if err == nil {
		handle, err = cj.starter.StartCrew(ctx, def, s.user)
	}
	d.noteHomeStarted(startedCrewHome(def.Name, s.user, def.Runner, handle), err)
	failed := func(err error) {
		if err != nil {
			d.Log.Error("crew", "crew", def.Name, "session", s.label(), "err", err)
		}
	}
	if err != nil {
		return func(ctx context.Context) {
			if ferr := d.crewStartFailed(ctx, cj.runner, &s, handle, "", err); ferr != nil {
				failed(ferr)
				return
			}
			failed(d.crewSwitchBack(ctx, &s, cj.switchMark, err))
		}
	}
	if cj.fallbackModel != "" {
		// Stamp the fallback keys onto the handle before CrewStartedFor so a
		// daemon restart before the follow-up never strands the session
		// on its fallback without a return record.
		handle = withCrewFallback(handle, cj.fallbackModel, cj.fallbackReturnAt)
	}
	if cj.switchMark != "" {
		// Stamped with the start as the fallback is, so that a switch saved
		// while this start was made finds the session still to move.
		handle = withHandle(handle, store.HandleSwitch, cj.switchMark)
	}
	storeErr := d.Store.CrewStartedFor(ctx, def.Name, s.user, handle)
	return func(ctx context.Context) {
		d.Log.Info("crew session started", "crew", def.Name, "session", s.label())
		d.forget(s.key()) // what the session before this one left
		if storeErr != nil {
			failed(storeErr) // the agent runs, though the store does not say so
			return
		}
		failed(d.closeLeft(ctx, cj.runner, &s))
	}
}
