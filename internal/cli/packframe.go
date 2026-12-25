package cli

import (
	"fmt"
	"strings"

	"yardr.dev/yardr/internal/pack"
)

// appliedLine is what an import that wrote no file says of itself: nothing
// changed, unless the record alone changed something, which the plan's own
// line names: the scope's frame choice moved to this pack (FrameUse, on an
// unchanged re-apply of a displaced frame pack), or the depot's own numbers
// stored (NumbersChange). An import that left objects as the yard has them
// counts them: one whose plan had objects that differ did not find
// everything as the pack has it.
func appliedLine(plan *pack.Plan, res *pack.Result) string {
	head, what := "is already applied to", "nothing changed"
	var recorded []string
	if res.FrameMoved && plan.FrameUse != "" {
		recorded = append(recorded, plan.FrameUse)
	}
	if res.Recorded && plan.NumbersChange != "" {
		recorded = append(recorded, plan.NumbersChange)
	}
	stored := strings.Join(recorded, "; ")
	if stored != "" {
		what = "no file changed; " + stored
	}
	if res.Differs > 0 {
		head, what = "is applied to", fmt.Sprintf("nothing written; the yard's own version of %s stands", plural(res.Differs, "object"))
		if stored != "" {
			what += "; " + stored
		}
	}
	return fmt.Sprintf("%s %s %s %s: %s", plan.Noun(), res.Pack, head, inDepot(res.Depot), what)
}
