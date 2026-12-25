package dispatch

import (
	"cmp"
	"context"
	"fmt"
	"time"

	"yardr.dev/yardr/internal/agents"
	"yardr.dev/yardr/internal/store"
)

// A crew member whose settings the operator switched from their own client
// (store.PutCrewSettings) is moved by the pass that keeps its sessions. Every
// live session goes by the handoff, a conversation as the line does: asked for
// it once it is idle, as a rotation asks, and restarted when it is written or
// its grace is over. What stands of the switch is CrewMember.Switch, and which
// session has moved is on its handle (store.HandleSwitch), so a daemon that
// replaces itself on the way goes on from there.
//
// The starts made with a switch judge it. When every session has come up and
// lived MinSessionLife it is over; the first that does not come up puts the old
// settings back, since the member would otherwise fail the same way until it was
// given up, with nobody told why it went quiet.

// toMove reports whether s runs, or would be started by what it leaves behind,
// on what a standing switch replaced.
func (s memberSession) toMove() bool { return s.member.ToMove(s.st) }

// kind is the harness kind the session's pane is read as: its member's, or
// while a switch has still to move it, the one it was started as.
func (s memberSession) kind() string {
	kind := harnessKind(s.member.Config)
	if s.toMove() {
		return cmp.Or(crewHandleString(s.st.Handle, store.HandleKind), kind)
	}
	return kind
}

// runsOn says what a crew member of cfg runs on, as a person reads it.
func runsOn(cfg map[string]any) string {
	kind := harnessKind(cfg)
	label := kind
	if h, ok := agents.Lookup(kind); ok {
		label = h.Label
	}
	model, _ := cfg["model"].(string)
	if model == "" {
		model = "its own default model"
	}
	return label + ", " + model
}

// crewHandoffAsk is why s is to be restarted from a handoff now, in the words
// of the restart's reason, and what it is asked for it with. A standing switch
// comes before the member's max_age, whose restart would move it as well but
// tell it nothing of what is coming.
func (d *Dispatcher) crewHandoffAsk(s *memberSession) (why, text string) {
	const ask = "Write your handoff now: yardr crew handoff %s - with the words on stdin: what you are doing, what is next, what to watch. " +
		"yardr then starts your next session from it."
	if s.toMove() {
		to := runsOn(s.member.Config)
		if effort, _ := s.member.Config["effort"].(string); effort != "" {
			to += ", effort " + effort
		}
		return "switch", fmt.Sprintf("yardr: %s is moving you to %s. "+ask, s.member.Switch.By, to, s.member.Name)
	}
	maxAge := durationOr(s.member.MaxAge, 0)
	if maxAge > 0 && s.st.StartedAt != nil && d.now().Sub(*s.st.StartedAt) > maxAge {
		return "rotation", fmt.Sprintf("Your session is due for rotation. "+ask, s.member.Name)
	}
	return "", ""
}

// crewMoveUnasked asks for the restart of a session that is to move and cannot
// write a handoff, and reports whether it did. Its harness stopped on an error
// or is not logged in, a nudge to it stalled, or it never took its first prompt:
// it would sit out the whole grace, and a member whose usage has run out is the
// likeliest one to be switched. The next session primes from the last handoff
// and the unread inbox.
func (d *Dispatcher) crewMoveUnasked(ctx context.Context, s *memberSession) (bool, error) {
	if !s.toMove() {
		return false, nil
	}
	h := s.st.Handle
	why := ""
	switch {
	case h[HarnessErrorKey] != nil:
		why = "its harness stopped on an error"
	case h[store.HarnessLoginKey] != nil:
		why = "its harness is not logged in"
	case d.stallHeld(s.key(), h):
		why = "a nudge to it stalled"
	case h[store.PendingPrompt] != nil:
		why = "it has not taken its first prompt"
	default:
		return false, nil
	}
	return true, d.Store.RequestRestartFor(ctx, s.member.Name, s.user, "switch (no handoff asked: "+why+")", "", actor)
}

// crewSwitchOver is the standing switch of s's member where every session of it
// has come up on it and lived MinSessionLife, for the write that settles s to
// end; nil otherwise. A session still too young is looked at when it is not.
func (d *Dispatcher) crewSwitchOver(s *memberSession) *time.Time {
	over, due := s.member.SwitchLived(d.now())
	if !due.IsZero() {
		d.lookAt(due)
	}
	if !over {
		return nil
	}
	return &s.member.Switch.At
}

// crewSwitchBack puts the settings back that the switch marked mark replaced,
// after the failed start of s made with it is recorded: cause is why it failed.
// A start made with no switch, or with one that no longer stands, puts nothing
// back. The operator, who watched the switch from a client and not from the
// pane, is told once: the switch ends with it.
func (d *Dispatcher) crewSwitchBack(ctx context.Context, s *memberSession, mark string, cause error) error {
	if mark == "" {
		return nil
	}
	at, err := time.Parse(time.RFC3339Nano, mark)
	if err != nil {
		return fmt.Errorf("the switch a session was started with: %w", err)
	}
	back, err := d.Store.CrewSwitchBackFor(ctx, s.member.Name, at)
	if err != nil || back == nil {
		return err
	}
	d.tellCrewFallback(ctx, s, fmt.Sprintf("%s did not start on %s: %v. It is back on %s.",
		s.member.Name, runsOn(s.member.Config), cause, runsOn(back.Config)),
		map[string]any{"switch": "back"})
	return nil
}
