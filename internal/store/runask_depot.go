// The depot test row of the run-ask list: a depot's test command,
// changed on a card for an operator with no terminal to approve. It is
// the operator's to change (PutDepot), and the row runs through it, so
// the check stays one. At a terminal the same words take the command
// itself (yardr depot test <depot> <command>), for the operator alone: no
// delegated run carries a command line. A depot's path and kind stay the
// general card's (G:): they name this machine, not the hosted yard.
package store

import (
	"context"
	"fmt"
	"strings"
)

// parseDepotTest reads the words of depot test <depot>: the depot alone.
// The command goes beside argv, in the ask's --run-test, since it needs
// the characters --run quotes nothing of.
func parseDepotTest(rest []string) ([]string, error) {
	const use = "yardr depot test <depot>"
	if len(rest) != 1 {
		return nil, fmt.Errorf("--run takes %s: one depot, not %d words", use, len(rest))
	}
	return []string{rest[0]}, nil
}

// depotTestScript is where a test command no card shows whole goes.
const depotTestScript = "put it in a script of the depot's repository and propose the line that runs that script"

// checkDepotTest is changing a depot's test command as the asker: the
// check PutDepot refuses with, which a run ask may propose.
func checkDepotTest(ctx context.Context, w *wtx, run AskRun, actor string) error {
	return w.may(ctx, actor, ActChangeDepotTest, depotTestObject(run.Argv[2]))
}

// depotTestObject is the depot name as what a change of its test command is
// asked of. Its refusal names the card here and not in the CLI: a client over
// the socket gets the words of a refusal alone, never the error's type.
func depotTestObject(name string) Object {
	return Object{Kind: KindDepot, Name: name, Ask: Askable,
		Does: "change a depot's test command: propose it on a card (" + depotTestCardWords(name) + ")"}
}

// depotTestCarried is the command a depot test ask carries, whole. It
// refuses one that names no command, one past what a card shows whole,
// and one with a line break or a control character in it, which no card
// shows: more than one line belongs in a script in the repository, whose
// path is then what is proposed.
func depotTestCarried(run AskRun) (string, error) {
	name := run.Argv[2]
	proposed := run.Test
	switch {
	case strings.TrimSpace(proposed) == "":
		return "", fmt.Errorf("depot test %s carries no command: the command goes beside --run, in --run-test <command> (T: on stdin); --run takes the depot alone", name)
	case len(proposed) > MaxRunDepotTest:
		return "", fmt.Errorf("depot test %s: the command it carries is %d bytes: a card shows it whole and holds at most %d, so %s", name, len(proposed), MaxRunDepotTest, depotTestScript)
	case claimPlain(proposed) != proposed:
		return "", fmt.Errorf("depot test %s: the command it carries holds a line break or a control character, which no card shows: keep it to one line, or %s", name, depotTestScript)
	}
	return proposed, nil
}

// depotTestCardWords is the words of the card that changes the test command of
// the depot name, for a refusal that sends an asker to it.
func depotTestCardWords(name string) string { return "R: depot test " + name + " and T: <command>" }

// depotTestCard is the card of depot test <depot>: the depot, its test
// command now and the proposed one, each whole and verbatim. Asking
// refuses a depot the yard has not and a command that would change
// nothing; an approval reads the card again and stale says the command
// was set since. The approval is held to the command whole (Seen).
func (w *wtx) depotTestCard(run AskRun, asking bool) (AskRun, error) {
	name := run.Argv[2]
	var d Depot
	if ok, err := get(w.Tx, bDepots, name, &d); err != nil {
		return AskRun{}, err
	} else if !ok {
		return AskRun{}, fmt.Errorf("depot %s: %w", name, ErrNotFound)
	}
	proposed, err := depotTestCarried(run)
	if err != nil {
		return AskRun{}, err
	}
	if asking && proposed == d.Test {
		return AskRun{}, fmt.Errorf("the test command of the depot %s is %s already, so the command would change nothing", name, proposed)
	}
	now := "none set"
	if d.Test != "" {
		now = d.Test
	}
	back := fmt.Sprintf("yardr depot add %s with the depot whole and no --test, on a general card (G:), clears it", name)
	if d.Test != "" {
		back = fmt.Sprintf("yardr bead ask <bead> - with Q: <question>, R: depot test %s and T: <the old command above> on stdin", name)
	}
	return AskRun{
		Argv:   run.Argv,
		Does:   []string{fmt.Sprintf("the test command of the depot %s becomes %s (now: %s).", name, proposed, now)},
		Back:   back,
		BackBy: "only the operator",
		Seen:   map[string]string{"depot " + name: seen(d.Test)},
		Test:   proposed,
	}, nil
}

// depotStale says why the ask seq for depot test or depot base is approved no
// more: what it changes was set since the card was written, or is what it
// proposes already, and nothing is left to change.
func (w *wtx) depotStale(seq uint64, was, now AskRun) error {
	name, what, proposed := was.Argv[2], "test command", was.Test
	if was.Argv[1] == "base" {
		what, proposed = "base", was.Argv[3]
	}
	switch key := "depot " + name; {
	case was.Seen[key] == now.Seen[key]:
		return staleCard(seq, was, now)
	case now.Seen[key] == seen(proposed):
		return fmt.Errorf("ask %d proposes %s as the %s of the depot %s, and it is set already: nothing is left to change. %s", seq, proposed, what, name, nothingRan)
	}
	e := lastEvent(w.Tx, "depot_updated", naming("depot", name))
	return fmt.Errorf("ask %d was written when the %s of the depot %s was another: it was changed since%s. %s", seq, what, name, since(e), nothingRan)
}

// runDepotTest sets the depot's test command to the carried one as actor,
// through putDepot, and answers what depot add prints for it, with the
// depot named.
func runDepotTest(ctx context.Context, w *wtx, run AskRun, actor string, by *approvedOn) (string, error) {
	name := run.Argv[2]
	proposed, err := depotTestCarried(run)
	if err != nil {
		return "", err
	}
	var d Depot
	if ok, err := get(w.Tx, bDepots, name, &d); err != nil {
		return "", err
	} else if !ok {
		return "", fmt.Errorf("depot %s: %w", name, ErrNotFound)
	}
	d.Test = proposed
	if err := w.putDepot(ctx, d, actor, by); err != nil {
		return "", err
	}
	return fmt.Sprintf("depot %s: test: %s", name, proposed), nil
}
