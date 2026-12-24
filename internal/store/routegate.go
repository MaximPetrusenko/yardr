// Who may change who works a stage. A route is anyone's to add or set, until
// that sends a bead past a stop of people, or to a script, another yard or an
// agent that never asks where none worked: that is the operator's.
package store

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"slices"
)

// ActLoosenStage is the operator's. Object.Delegate marks a write that a
// delegated pack apply was held to its record for, before it was written.
const ActLoosenStage Action = "change who works a stage"

func init() { coreRules[ActLoosenStage] = packable(ruleOperator) }

// routing is what decides who works a bead: the routes in match order, the
// groups by name, and those whose agents never stop to ask.
type routing struct {
	routes []Route
	groups map[string]Group
	skips  map[string]bool
}

func (w *wtx) routing() (r routing, err error) {
	r = routing{groups: map[string]Group{}, skips: map[string]bool{}}
	if r.routes, err = sortedRoutes(w.Tx); err != nil {
		return r, err
	}
	return r, each(w.Tx, bGroups, "", func(_ []byte, g *Group) error {
		kind, err := w.kindOf(g.Config)
		r.groups[g.Name] = *g
		r.skips[g.Name] = g.Runner == "herdr" && presetSkips(w.catalogue(), kind, Permission{Args: argWords(g.Config["args"])})
		return err
	})
}

// gateRoutes runs write, a change of routes or groups, and refuses it to anyone
// but the operator where it loosens a stage (looser); the error rolls it back.
// It compares who wins a bead before and after, since a route that goes can
// uncover another: for each depot, and for beads of none, the narrowest bead of
// each changed route with each route of its stage (meet). Those are enough: a
// bead that moves from one route to another has the filters of both, so what
// takes the narrowest takes it too, and its two winners win the narrowest.
func (w *wtx) gateRoutes(ctx context.Context, actor string, held bool, write func() error) error {
	operator, err := operatorIn(w.Tx)
	if err != nil {
		return err
	}
	before, err := w.routing()
	if err != nil {
		return err
	}
	if err := write(); err != nil {
		return err
	}
	after, err := w.routing()
	if err != nil {
		return err
	}
	for _, name := range append(keys(w.Tx, bDepots, ""), "") {
		depot := &name
		if name == "" {
			depot = nil
		}
		was, is := EffectiveRoutes(before.routes, depot, operator, before.groups), EffectiveRoutes(after.routes, depot, operator, after.groups)
		all := slices.Concat(was, is)
		for _, c := range all {
			// The same groups, whatever its conditions, name and note say.
			same := func(o Route) bool {
				return o.ID == c.ID && o.Worker() == c.Worker() && slices.Equal(o.Further(), c.Further())
			}
			if slices.ContainsFunc(was, same) && slices.ContainsFunc(is, same) {
				continue
			}
			for _, r := range all {
				bead := meet(c, r, depot, operator)
				if !Matches(viewRoute(c), bead, operator) || !Matches(viewRoute(r), bead, operator) {
					continue // no bead is both's
				}
				from := cmp.Or(Match(was, viewRoute, bead, operator), &Route{})
				to := cmp.Or(Match(is, viewRoute, bead, operator), &Route{})
				if now, would := looser(before, after, was, from, to); would != "" {
					err := w.may(ctx, actor, ActLoosenStage, Object{Kind: KindRoute, Delegate: held,
						Does: fmt.Sprintf("send stage %s of depot %s from %s to %s", c.Stage, or(name, "(none)"), now, would)})
					if _, ok := IsOperatorOnly(err); ok {
						return fmt.Errorf("%w: file it as a general card (G:)", err)
					}
					return err
				}
			}
		}
	}
	return nil
}

// meet is the narrowest bead that a and b both take, if any is. A type or an
// originator that neither limits is one no route names.
func meet(a, b Route, depot *string, operator string) BeadMatch {
	m := BeadMatch{Stage: a.Stage, Type: "\x00", Depot: depot, Labels: slices.Concat(a.Labels(), b.Labels()), Priority: math.MaxInt, Originator: "\x00"}
	for _, r := range []Route{a, b} {
		m.Type = or(derefStr(r.Type), m.Type)
		if who := ResolvedOriginator(r.Originator, operator); who != OriginatorAny {
			m.Originator = who
		}
		if r.BeadPriority != nil {
			m.Priority = min(m.Priority, *r.BeadPriority)
		}
	}
	return m
}

// looser names who works a bead that goes from the route from to the route to,
// and who would, where that is the operator's to say; would is "" elsewhere. A
// zero route is none. was are the routes that served the bead's depot.
func looser(before, after routing, was []Route, from, to *Route) (now, would string) {
	g, h := before.groups[from.Worker()], after.groups[to.Worker()]
	had, chain := []string{}, append([]string{to.Worker()}, to.Further()...)
	for _, r := range was {
		if r.Stage == to.Stage {
			had = append(append(had, r.Worker()), r.Further()...)
		}
	}
	stranger := func(m string) bool { return !slices.Contains(g.Members, m) }
	skips := slices.IndexFunc(chain, func(n string) bool { return after.skips[n] })
	switch {
	case g.Runner == "manual" && (h.Runner != "manual" || OutsideGroup(h) && !OutsideGroup(g) || QueueGroup(h) && !QueueGroup(g)),
		g.Runner == "manual" && len(g.Members) > 0 && (len(h.Members) == 0 || slices.ContainsFunc(h.Members, stranger)), // no members is anyone
		(h.Runner == "exec" || h.Runner == PeerRunner) && !slices.Contains(had, h.Name):
		return workedBy(g), workedBy(h)
	case skips >= 0 && !slices.ContainsFunc(had, func(n string) bool { return before.skips[n] }):
		return workedBy(g), workedBy(after.groups[chain[skips]]) + ", which run without asking"
	}
	return "", ""
}

// workedBy names who g is, as a refusal does.
func workedBy(g Group) string {
	return or(map[string]string{"": "nobody", "manual": "the people of ", "exec": "the script of ", PeerRunner: "the other yard of "}[g.Runner], "the agents of ") + g.Name
}
