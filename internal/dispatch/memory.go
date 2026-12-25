package dispatch

import (
	"strings"
	"time"

	"yardr.dev/yardr/internal/store"
)

// sessionMemory is what the daemon remembers of one session from pass to
// pass, a bead's or a crew member's. It is this process's own: a daemon that
// replaced itself starts it empty, so nothing that must outlive the daemon is
// kept here but on the session's handle. The zero value is a session nothing
// is known of.
type sessionMemory struct {
	// status is the last runner status of a bead's session, and of a crew
	// session what was last told of its wait on a human.
	status string
	// promptIdle is when the agent was first seen idle with a prompt that
	// has not been delivered yet.
	promptIdle time.Time
	// dialog is the dialog last seen in the pane, and looked whether the pane
	// was read for one: "" is then a clear read.
	dialog string
	looked bool
	login  string // the line of the login screen it is at
	idle   idleSpell

	// Of a bead's session:

	noteHeld bool // a nudge for it is held at a dialog, and that was told
	// still is the end of its working pane as last seen, and when it was
	// first seen as it is: what stillIdle judges by.
	still stillPane
	// fresh is when its agent got its first prompt, while it was seen idle on
	// every pass since (see stall).
	fresh time.Time

	// Of a crew session:

	nudgeAt  time.Time // when a nudge was last typed to it
	gateHeld bool      // the pre-nudge gate holds its nudge, and that was told
	// worked caches whether the session has ever been seen working, once
	// workKnown: else it is read from crew_status events before startup trust
	// can be answered, so a daemon restart keeps the guard.
	worked, workKnown bool
	// contextErr is the last context-read error said, and contextAt when the
	// last read of a working session was attempted.
	contextErr string
	contextAt  time.Time
}

// idleSpell is one spell of an agent sitting idle: since when (for a crew
// session, since when its pane is read for a harness error), and what was
// said in it already.
type idleSpell struct {
	since       time.Time
	told        bool // session_idle raised
	nudged      bool // idle nudge sent
	outcomeTold bool // outcome line sent
}

// mem is what is remembered of the session of key: a bead session's id, or a
// memberSession.key. It is the pass's alone; a worker beside the pass has its
// own copy (workerClone).
func (d *Dispatcher) mem(key string) *sessionMemory {
	m := d.memory[key]
	if m == nil {
		if d.memory == nil {
			d.memory = map[string]*sessionMemory{}
		}
		m = &sessionMemory{}
		d.memory[key] = m
	}
	return m
}

// forget drops what is remembered of a session that ended, or, for a crew
// session, that the next one under its key has replaced.
func (d *Dispatcher) forget(key string) {
	delete(d.memory, key)
	delete(d.unknown, key)
}

// forgetEnded drops what is remembered of beads' sessions that are not among
// live, every one the store has running or starting. Most sessions end in the
// store, by their agent's own `yardr bead done`, and no pass sees that end.
func (d *Dispatcher) forgetEnded(live []store.Session) {
	ids := make(map[string]bool, len(live))
	for _, s := range live {
		ids[s.ID] = true
	}
	for key := range d.memory {
		if !ids[key] && !strings.HasPrefix(key, "crew:") && !strings.HasPrefix(key, "login:") {
			d.forget(key)
		}
	}
}

// workerClone is the Dispatcher one worker beside the pass judges the session
// of key on (reap's judgeSession, the crew's keepCrewSession): the settings,
// and a copy of the session's memory, which the pass takes back with
// takeMemory once the workers are joined. So no worker writes what the pass
// keeps, and the pass touches no memory while they run. What a worker shares
// with the pass (the limits cache, the home snapshot, the stalls) it reaches
// through host, under those states' own locks. The clock is shared too, so a
// test that set it decides the clone's.
func (d *Dispatcher) workerClone(key string) *Dispatcher {
	c := &Dispatcher{
		Store:               d.Store,
		Runners:             d.Runners,
		Log:                 d.Log,
		Interval:            d.Interval,
		Home:                d.Home,
		PromptSettle:        d.PromptSettle,
		PromptWait:          d.PromptWait,
		PreNudgeGate:        d.PreNudgeGate,
		PreNudgeGateTimeout: d.PreNudgeGateTimeout,
		host:                d,
	}
	now := d.now
	c.clock.Store(&now)
	if m := d.memory[key]; m != nil {
		*c.mem(key) = *m
	}
	return c
}

// takeMemory makes what the clone c kept of the session of key the pass's
// own, and a look c asked for one of the pass.
func (d *Dispatcher) takeMemory(key string, c *Dispatcher) {
	*d.mem(key) = *c.mem(key)
	if c.lookDue != nil {
		d.lookAt(*c.lookDue)
	}
}
