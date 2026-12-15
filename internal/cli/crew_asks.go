package cli

import (
	"fmt"
	"io"

	"yardr.dev/yardr/internal/store"
)

// writerAskLine is one open ask as bead list --asked-by and the crew
// prime's open-asks section print it: the bead, the ask's number, who must
// answer, the question, its state and how long it has stood. Who must
// answer and the question are the asker's words, each one line, as letters
// only, so neither starts a line of its own in the row.
func writerAskLine(w store.WriterAsk) string {
	return fmt.Sprintf("%s ask %d · to %s · %s · %s · %s ago",
		w.Bead, w.Ask, store.OneLine(w.To), store.OneLine(w.Question), w.State, age(w.Since))
}

// writeCrewAsks prints the open asks and, when any remain, the picks still
// good. A handoff need not carry either list.
func writeCrewAsks(w io.Writer, name string, p *store.Prime) {
	writeOpenAsks(w, name, p)
	if len(p.Picks) > 0 {
		writePicksStillGood(w, p.Picks)
	}
}

func writeOpenAsks(w io.Writer, name string, p *store.Prime) {
	if total := len(p.Asks) + p.AsksOmitted; total == 0 {
		fmt.Fprint(w, "## Open asks: 0 waiting\n\n")
	} else {
		fmt.Fprintf(w, "## Open asks: %d waiting (yardr bead list --asked-by %s)\n\n", total, name)
		for _, ask := range p.Asks {
			fmt.Fprintf(w, "- %s\n", writerAskLine(ask))
		}
		if p.AsksOmitted > 0 {
			fmt.Fprintf(w, "... and %d more: yardr bead list --asked-by %s lists them\n", p.AsksOmitted, name)
		}
		fmt.Fprintln(w)
	}
}

// writePicksStillGood prints the limited picks that still allow a use. The
// rows have no dash, so a count of dashed rows stays the open asks. The
// words are one line each, so a question or a label cannot forge a heading.
func writePicksStillGood(w io.Writer, picks []store.WriterPick) {
	fmt.Fprintf(w, "## Picks still good: %d (before you act on one: yardr bead ask --use <bead> <ask> -)\n\n", len(picks))
	for _, p := range picks {
		fmt.Fprintf(w, "%s ask %d · %s picked %d (%s) · %s · %s · %s ago\n",
			p.Bead, p.Ask, store.OneLine(p.By), p.Option, store.OneLine(p.Label),
			store.OneLine(p.Left), store.OneLine(p.Question), age(p.Since))
	}
	fmt.Fprintln(w)
}

// printAskedBy prints bead list --asked-by's rows: the open asks, then the
// picks still good when there are any. The command's JSON stays the asks.
func printAskedBy(w io.Writer, asks []store.WriterAsk, picks []store.WriterPick) {
	for _, ask := range asks {
		fmt.Fprintf(w, "- %s\n", writerAskLine(ask))
	}
	if len(picks) > 0 {
		fmt.Fprintln(w)
		writePicksStillGood(w, picks)
	}
}
