package cli

import (
	"fmt"
	"io"
	"time"

	"yardr.dev/yardr/internal/store"
)

// writeCrewMemories prints the prime's memory titles and, for the member's
// own prime when any are past MemoryDueAfter since creation or last keep,
// the longest-due memories to confirm or close.
func writeCrewMemories(w io.Writer, p *store.Prime) {
	if len(p.Memories) > 0 {
		fmt.Fprint(w, "## Memories (titles, newest first; yardr bead show <id> reads one)\n\n")
		for _, m := range p.Memories {
			exp := ""
			if m.Expires != nil {
				exp = " (until " + m.Expires.Local().Format("01-02 15:04") + ")"
			}
			fmt.Fprintf(w, "- %s  %s%s\n", m.ID, m.Title, exp)
		}
		if p.MemoriesOmitted > 0 {
			fmt.Fprintf(w, "... and %d earlier not shown: yardr recall finds them\n", p.MemoriesOmitted)
		}
		fmt.Fprintln(w)
	}
	if p.Session != "" || len(p.DueMemories) == 0 {
		return
	}
	now := time.Now()
	fmt.Fprintf(w, "## Memories to confirm or close (%d of %d due)\n\n", len(p.DueMemories), p.DueMemoriesTotal)
	for _, m := range p.DueMemories {
		since := m.CreatedAt
		if m.KeptAt != nil && m.KeptAt.After(since) {
			since = *m.KeptAt
		}
		days := max(0, int(now.Sub(since)/(24*time.Hour)))
		fmt.Fprintf(w, "- %s  %s  (%d days)\n", m.ID, m.Title, days)
	}
	fmt.Fprint(w, "\nRead one first: yardr bead show <mem>. Still true: yardr bead keep <mem>. Spent or wrong:\n"+
		"yardr bead close <mem> --reason - with why on stdin. Changed: write the new one with\n"+
		"yardr remember - -b - --replaces <mem>.\n\n")
}
