package dispatch

import (
	"cmp"
	"context"
	"slices"

	"yardr.dev/yardr/internal/store"
)

// waitKinds are the events that tell a bead waits for its route's groups.
// Each carries the stage and the route the bead waits on.
var waitKinds = []string{"quota_wait", "group_wait", "limits_wait"}

// holdsKind is which of the three limits holds a wait of the event kind: hard
// where it is a fact of the yard or a provider and not the route's preference
// (a group's limit or pause, max_sessions, a usage limit, the machine's
// windows, the limits answer a bead waits for), pace where only the route's
// own comparison does (Dispatcher.paced). The third, stage, is a stage's own
// max, told by a group_wait that names the stage. "" is no wait for a limit.
func holdsKind(kind string, paced bool) string {
	switch {
	case kind == "quota_wait" && paced:
		return "pace"
	case kind == "capped" || slices.Contains(waitKinds, kind):
		return "hard"
	}
	return ""
}

// paced is whether the route's own comparison holds the bead and no hard fact
// does: a group it passed over would take the bead if only its provider's
// windows were judged, as a group with no condition's are, and did not fail on
// the machine's windows alone. reads are the windows the choice read, by group.
func (d *Dispatcher) paced(passed []store.PassedGroup, reads map[string]store.Quota, model func(string) string) bool {
	return slices.ContainsFunc(passed, func(p store.PassedGroup) bool {
		alone := store.Route{Group: p.Group}.ChooseAt(d.now(), func(string, string) store.Quota { return reads[p.Group] }, model)
		return alone.Group != "" && !p.Machine
	})
}

// onceData is the data of an event reportOnce tells: its stage and reason, and
// the limit that holds the bead where the event is a wait for one.
func onceData(b store.Bead, kind, reason string) map[string]any {
	data := map[string]any{"stage": b.Stage, "reason": reason}
	if holds := holdsKind(kind, false); holds != "" {
		data["holds"] = holds
	}
	return data
}

// waitLookback bounds the events notedWait reads per bead for what an earlier
// daemon told: a wait with more events than this after it is told again.
const waitLookback = 200

// notedWait is noted for a wait of waitKinds, keyed by the stage and route the
// bead waits on, that holds across a daemon that replaces itself. d.reported
// starts empty with the new daemon, so a bead that waits on through the change
// would be told again, with the figures of the moment, though nothing of its
// wait has changed. The log holds what was told: a daemon that has told no
// wait of the bead takes it from there, once.
func (d *Dispatcher) notedWait(ctx context.Context, b store.Bead, kind, route string) bool {
	if !d.toldWait(b.ID) {
		d.seedWaits(ctx, b)
	}
	return d.noted(b.ID, kind, b.Stage+"|"+route)
}

// toldWait is whether this daemon has told a wait of the bead since it
// started or since the bead's claim. It does not ask whether the bead has a
// slot at all: reportOnce's kinds (capped, backoff, ...) fill the same slot,
// and a pass may reach one of them before a wait.
func (d *Dispatcher) toldWait(bead string) bool {
	for _, kind := range waitKinds {
		if d.reported[bead][kind] != "" {
			return true
		}
	}
	return false
}

// seedWaits notes the waits the bead's log says were told in its stay in its
// stage, which runs back from the newest event to its last claim or advance:
// the claim clears the bead's slot, and an advance starts a stay of its own,
// even into a stage the bead was in before. The newest event of a kind is the
// one that stands, as the key of the last wait told is what noted holds. A
// group_wait or quota_wait older than a limits_wait ended at it, as
// reportLimitsWait clears them, so it seeds nothing. A read that fails seeds
// nothing, and the wait is told as it would be without the log.
func (d *Dispatcher) seedWaits(ctx context.Context, b store.Bead) {
	evs, err := d.Store.Events(ctx, b.ID, waitLookback)
	if err != nil {
		d.Log.Warn("reading a bead's earlier waits", "bead", b.ID, "err", err)
		return
	}
	limits := false
	for i := len(evs) - 1; i >= 0; i-- {
		e := evs[i]
		if e.Kind == "claimed" || e.Kind == "advanced" {
			return
		}
		if !slices.Contains(waitKinds, e.Kind) || e.Data["stage"] != b.Stage {
			continue
		}
		route, _ := e.Data["route"].(string)
		if e.Data["holds"] == "stage" {
			// The waits before it ended at it, and it ended too if one was told
			// since, which takes room at the stage.
			if !d.toldWait(b.ID) {
				d.noted(b.ID, e.Kind, b.Stage+"|"+route+stageWait)
			}
			return
		}
		if d.reported[b.ID][e.Kind] != "" {
			continue
		}
		if e.Kind == "limits_wait" {
			limits = true
		} else if limits {
			continue
		}
		d.noted(b.ID, e.Kind, b.Stage+"|"+route)
		if e.Kind == "quota_wait" {
			// A wait told with no cause was told to every subscriber.
			cause, _ := e.Data["cause"].(string)
			d.noted(b.ID, quotaCauseSlot, cmp.Or(cause, "quota"))
		}
	}
}
