// The seat set row of the run list (runList): who sits in a seat, changed on a
// card and set on the operator's approval. It is registered here, beside its
// functions, as the peer set row is, since runask.go stands at its ceiling.
package store

import (
	"context"
	"fmt"
	"strings"
)

const seatSetUse = "yardr seat set <role> [--originator <user>|any] <group>[@<condition>] [else <group>[@<condition>]]... [else wait]"

func init() {
	runList = append(runList, runCommand{
		words:       []string{"seat", "set"},
		use:         seatSetUse,
		description: "Change who sits in a seat, for every depot whose line names the role",
		commas:      true,
		parse:       parseSeatSet,
		check: func(ctx context.Context, w *wtx, argv []string, actor string) error {
			r, _, err := w.seatSetRow(argv)
			if err != nil {
				return err
			}
			return w.maySetSeat(ctx, r, actor)
		},
		card:  (*wtx).seatSetCard,
		stale: (*wtx).seatSetStale,
		run: func(ctx context.Context, w *wtx, argv []string, actor string, _ *approvedOn) (string, error) {
			r, e, err := w.seatSetRow(argv)
			if err != nil {
				return "", err
			}
			ch, err := w.setRoute(ctx, r.ID, e, actor)
			if err != nil {
				return "", err
			}
			return fmt.Sprintf("seat %s: %s -> %s", r.Role, ch.Was.GroupList(), ch.Is.GroupList()), nil
		},
	})
}

// parseSeatSet reads the words of seat set into one form: the role, whose row
// where one is named, and the chain. A condition's window may be several words.
func parseSeatSet(rest []string) ([]string, error) {
	var args, who []string
	for i := 0; i < len(rest); i++ {
		value, named := strings.CutPrefix(rest[i], "--originator=")
		switch {
		case rest[i] == "--originator" && i+1 < len(rest):
			i++
			value, named = rest[i], true
		case !named && strings.HasPrefix(rest[i], "--"):
			return nil, fmt.Errorf("--run takes %s, not %s", seatSetUse, rest[i])
		case !named:
			args = append(args, rest[i])
		}
		if named {
			who = append(who, "--originator", value)
		}
	}
	if len(args) < 2 || len(who) > 2 || len(who) == 2 && who[1] == "" {
		return nil, fmt.Errorf("--run takes %s", seatSetUse)
	}
	if _, err := ParseSeatChain(strings.Join(args[1:], " ")); err != nil {
		return nil, err
	}
	return append(append([]string{args[0]}, who...), args[1:]...), nil
}

// seatSetRow is the row argv, in parseSeatSet's form, names, and its new chain.
func (w *wtx) seatSetRow(argv []string) (Route, RouteEdit, error) {
	role, who, words := argv[2], "", argv[3:]
	if words[0] == "--originator" {
		who, words = words[1], words[2:]
	}
	chain, err := ParseSeatChain(strings.Join(words, " "))
	if err != nil {
		return Route{}, RouteEdit{}, err
	}
	routes, err := sortedRoutes(w.Tx)
	if err != nil {
		return Route{}, RouteEdit{}, err
	}
	operator, err := operatorIn(w.Tx)
	if err != nil {
		return Route{}, RouteEdit{}, err
	}
	r, err := SeatRow(routes, role, who, operator)
	if err != nil {
		return Route{}, RouteEdit{}, err
	}
	further := chain[1:]
	return *r, RouteEdit{Group: &chain[0], Else: &further}, nil
}

// seatSetCard shows who sits in the seat now and who will, and what the new
// first group's login means. Asking refuses a chain the yard would refuse and
// one that changes nothing.
func (w *wtx) seatSetCard(argv []string, asking bool) (AskRun, error) {
	was, e, err := w.seatSetRow(argv)
	if err != nil {
		return AskRun{}, err
	}
	is := was
	is.Group, is.When, is.Else = e.Group.Name, e.Group.When, *e.Else
	first, err := checkRouteGroups(w.Tx, is)
	if err == nil {
		err = checkSeat(is, first)
	}
	if err != nil {
		return AskRun{}, err
	}
	if asking && sameChain(was, is) {
		return AskRun{}, fmt.Errorf("seat %s is set so already, so the command would change nothing", was.Role)
	}
	operator, err := operatorIn(w.Tx)
	if err != nil {
		return AskRun{}, err
	}
	back := []string{"seat", "set", was.Role}
	if was.Originator != nil {
		back = append(back, "--originator", *was.Originator)
	}
	return AskRun{
		Argv: argv,
		Does: append([]string{
			fmt.Sprintf("changes who works the role %s for %s, in every depot whose line names it.", was.Role, seatWho(ResolvedOriginator(was.Originator, operator), operator)),
			"Now, in order: " + was.GroupList() + ".",
			"After, in order: " + is.GroupList() + ".",
			"A bead a group has claimed keeps it until its session ends.",
		}, SeatWarnings(is, map[string]Group{first.Name: first}, operator)...),
		Back:   runCommandLine(append(back, was.GroupList())),
		BackBy: "only the operator",
		Seen:   map[string]string{"seat " + was.ID: seen(was.GroupList())},
	}, nil
}

// seatSetStale says why the ask seq is approved no more: the row is another,
// or was set since.
func (w *wtx) seatSetStale(seq uint64, was, now AskRun) error {
	for key, chain := range was.Seen {
		if now.Seen[key] != chain {
			return fmt.Errorf("ask %d was written when the seat %s was another: it was set since. %s", seq, was.Argv[2], nothingRan)
		}
	}
	return staleCard(seq, was, now)
}
