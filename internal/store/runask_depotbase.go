// The depot base row of the run-ask list: the branch a depot's beads are cut
// from and land on, changed on a card that weighs nothing.
package store

import (
	"cmp"
	"context"
	"fmt"
)

// parseDepotBase reads the words of depot base <depot> <branch>.
func parseDepotBase(rest []string) ([]string, error) {
	if len(rest) != 2 {
		return nil, fmt.Errorf("--run takes yardr depot base <depot> <branch>: a depot and a branch, not %d words", len(rest))
	}
	return rest, nil
}

// checkDepotBase is putDepot's own check as the asker, which a run ask may propose.
func checkDepotBase(ctx context.Context, w *wtx, argv []string, actor string) error {
	return w.may(ctx, actor, ActChangeDepotBase, Object{Kind: KindDepot, Name: argv[2], Ask: Askable})
}

// depotBaseCard is the card of depot base <depot> <branch>. It refuses a dir
// depot and a name that is no branch's, which PutDepot checks and putDepot,
// which the row runs through, does not. A branch is cut when a bead is first
// worked, not when it is created, so the card speaks of branches.
func (w *wtx) depotBaseCard(argv []string, asking bool) (AskRun, error) {
	name, base := argv[2], argv[3]
	var d Depot
	if ok, err := get(w.Tx, bDepots, name, &d); err != nil || !ok {
		return AskRun{}, fmt.Errorf("depot %s: %w", name, cmp.Or(err, ErrNotFound))
	}
	switch {
	case d.IsDir():
		return AskRun{}, fmt.Errorf("depot %s is a directory depot: it has no base", name)
	case !validBase(base):
		return AskRun{}, fmt.Errorf("depot %s: base %q is not a branch name", name, base)
	case asking && base == d.Base:
		return AskRun{}, fmt.Errorf("the base of the depot %s is %s already, so the command would change nothing", name, base)
	}
	back := "no card clears a base"
	if d.Base != "" {
		back = runCommandLine([]string{"depot", "base", name, d.Base})
	}
	does := fmt.Sprintf("the base of the depot %s becomes %s (now: %s). A branch made from the base from now on starts there; a bead that has a branch keeps it. From now on work lands on %[2]s, and the depot's .yardr/ files are read from it.", name, base, or(d.Base, "none set"))
	return AskRun{Argv: argv, Does: []string{does}, Back: back, BackBy: "only the operator", Seen: map[string]string{"depot " + name: seen(d.Base)}}, nil
}

// runDepotBase sets the depot's base as actor through putDepot, and answers
// the line that says so.
func runDepotBase(ctx context.Context, w *wtx, argv []string, actor string, by *approvedOn) (string, error) {
	var d Depot
	if ok, err := get(w.Tx, bDepots, argv[2], &d); err != nil || !ok {
		return "", fmt.Errorf("depot %s: %w", argv[2], cmp.Or(err, ErrNotFound))
	}
	d.Base = argv[3]
	if err := w.putDepot(ctx, d, actor, by); err != nil {
		return "", err
	}
	return fmt.Sprintf("depot %s: base: %s", d.Name, d.Base), nil
}
