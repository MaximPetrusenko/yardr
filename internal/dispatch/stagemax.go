package dispatch

import (
	"context"
	"fmt"
	"strings"

	"yardr.dev/yardr/internal/store"
)

// stageWait ends the noted key of a stage's group_wait, apart from a group's.
const stageWait = "|stage"

// stageFull is whether b's stage takes no more of its depot's beads (its max),
// which it tells. A max that cannot be read holds the bead a pass.
func (d *Dispatcher) stageFull(ctx context.Context, b store.Bead, r *store.Route) bool {
	if d.stageCaps == nil {
		caps, err := d.Store.StageCaps(ctx)
		if err != nil {
			d.Log.Warn("reading the stages' max", "bead", b.ID, "err", err)
			return true
		}
		d.stageCaps = caps
	}
	c := d.stageCaps[b.ID]
	if c.Max == 0 || len(c.Holding) < c.Max {
		// Its wait is over: met again, it is told again.
		if strings.HasSuffix(d.reported[b.ID]["group_wait"], stageWait) {
			delete(d.reported[b.ID], "group_wait")
		}
		return false
	}
	at := b.Stage
	if b.Depot != nil {
		at += " in " + *b.Depot
	}
	reason := fmt.Sprintf("%s takes %d at once (%s), held by %s", at, c.Max, c.From, strings.Join(c.Holding, ", "))
	d.reportGroupWait(ctx, b, r, []waitedGroup{{Group: b.Stage, Reason: reason, stage: true}})
	// It ends the earlier waits: cleared after the report, which may read them back.
	delete(d.reported[b.ID], "quota_wait")
	delete(d.reported[b.ID], "limits_wait")
	return true
}
