package dispatch

import (
	"context"
	"fmt"
	"strings"

	"yardr.dev/yardr/internal/store"
)

// Routing by a role's seat (store.Seating.Route) differs from routing by the
// yard's routes in one thing at the claim: a seat passes a paused group over,
// since a seat serves every depot and pausing one of its groups means "use the
// next", where it waits for a group that is only full.

// reportUnrouted says that nobody works b: no route takes it, or the role its
// flow gives it has a seat with no row for the bead's originator.
func (d *Dispatcher) reportUnrouted(ctx context.Context, b store.Bead, path *store.SeatPath, operator string) {
	reason := fmt.Sprintf("no route for stage %q type %q originator %q", b.Stage, b.Type, store.BeadOriginator(b, operator))
	if path != nil && path.NoRowFor != "" {
		reason = path.Unseated()
	}
	d.reportOnce(ctx, b, "unrouted", reason)
}

// seatPaused is w, the wait for g, as a route by a role takes it: a paused
// group is held aside, as one its model's hold keeps from starting is.
func seatPaused(w waitedGroup, r *store.Route, g store.Group) waitedGroup {
	w.paused = g.Limit == 0
	w.hold = w.hold || w.paused && r.Role != ""
	return w
}

// waitReasons are the reasons of waits in one line, which says first where
// every group of a seat is paused: nothing starts there until one is raised.
func waitReasons(r *store.Route, waits []waitedGroup) string {
	reasons := make([]string, 0, len(waits))
	all := r.Role != ""
	for _, w := range waits {
		reasons = append(reasons, w.Reason)
		all = all && w.paused
	}
	line := strings.Join(reasons, "; ")
	if all {
		line = fmt.Sprintf("every group of %s is paused: %s", r.Word(), line)
	}
	return line
}

// withSeat is data, the event of a bead that waits on r, naming the role where
// the bead came by one.
func withSeat(data map[string]any, r *store.Route) map[string]any {
	if r.Role != "" {
		data["role"] = r.Role
	}
	return data
}
