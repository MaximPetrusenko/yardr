package store

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"unicode"

	bolt "go.etcd.io/bbolt"
)

// ActSetSeat is the operator's, and a run ask may propose it: one seat decides
// for every depot whose line names the role, and whose subscription its beads
// burn.
const ActSetSeat Action = "set who sits in a seat"

func init() { coreRules[ActSetSeat] = packable(ruleOperator) }

// maySetSeat is the gate of changing the seat r.
func (w *wtx) maySetSeat(ctx context.Context, r Route, actor string) error {
	return w.may(ctx, actor, ActSetSeat, Object{Kind: KindRoute, Name: r.Role, Ask: Askable})
}

// ParseSeatChain reads who sits in a seat, in order, as `yardr seat add` takes
// it: "opus-builders@Weekly<target+10 else wait".
func ParseSeatChain(words string) ([]RouteGroup, error) {
	var out []RouteGroup
	for _, part := range strings.Split(strings.Join(strings.Fields(words), " "), " else ") {
		g := ParseRouteGroup(part)
		if name, _, _ := strings.Cut(part, "@"); g.Name == "" || strings.Contains(strings.TrimSpace(name), " ") {
			return nil, fmt.Errorf("%q names no group: say who sits in the seat as <group>[@<condition>] [else <group>[@<condition>]]... [else wait]", part)
		}
		out = append(out, g)
	}
	return out, nil
}

// SeatRow is the row of role's seat for originator, "" being the operator's:
// the one that says so itself, not the one its beads would fall to.
func SeatRow(routes []Route, role, originator, operator string) (*Route, error) {
	who := or(originator, operator)
	i := slices.IndexFunc(routes, func(r Route) bool {
		return r.Role == role && ResolvedOriginator(r.Originator, operator) == who
	})
	if role == "" || i < 0 {
		return nil, fmt.Errorf("seat %s has no row for %s (yardr seat list): %w", role, seatWho(who, operator), ErrNotFound)
	}
	return &routes[i], nil
}

// seatWho is whose beads a row takes, in words.
func seatWho(who, operator string) string {
	switch who {
	case operator:
		return "the operator's beads"
	case OriginatorAny:
		return "every originator's beads"
	}
	return who + "'s beads"
}

// checkSeat holds r, whose first group is first, to what a seat is: a role and
// whose beads, and no other filter, worked by agents or another yard. People's
// and scripts' roles are resolved by the line's import and have no seat.
func checkSeat(r Route, first Group) error {
	switch {
	case r.Role == "":
		return nil
	case strings.ContainsFunc(r.Role, func(c rune) bool { return unicode.IsSpace(c) || !unicode.IsPrint(c) }) || strings.HasPrefix(r.Role, "-"):
		return fmt.Errorf("seat %q: a role is one word, as a line's group is named", r.Role)
	case r.Stage != "" || r.Type != nil || r.Depot != nil || r.BeadPriority != nil || len(r.Labels()) > 0:
		return fmt.Errorf("seat %s: a seat is for a role and an originator alone: which stage and beads ask for the role is the line's to say (group, for)", r.Role)
	case r.Templated():
		return fmt.Errorf("seat %s: a seat names no %s template, since it serves every depot", r.Role, DepotTemplate)
	case first.Runner != "herdr" && first.Runner != PeerRunner:
		return fmt.Errorf("seat %s: group %s is %s, and a seat is for agents: a people or script role is bound by yardr line apply --group", r.Role, first.Name, first.Runner)
	}
	return nil
}

// checkNewRoute is checkRouteTie, and for a seat what a seat must be: one row
// for a role and an originator.
func checkNewRoute(tx *bolt.Tx, r Route, first Group, operator string) error {
	if r.Role == "" {
		return checkRouteTie(tx, r, operator)
	}
	if err := checkSeat(r, first); err != nil {
		return err
	}
	routes, err := sortedRoutes(tx)
	if err != nil {
		return err
	}
	who := ResolvedOriginator(r.Originator, operator)
	if have, err := SeatRow(routes, r.Role, who, operator); err == nil {
		return fmt.Errorf("seat %s has a row for %s already, %s: change it with yardr seat set", r.Role, seatWho(who, operator), have.GroupList())
	}
	return nil
}

// SeatWarnings are what a seat's row says of whose login its first group
// burns, where that is not the login of whoever the beads are for.
func SeatWarnings(r Route, groups map[string]Group, operator string) []string {
	g, ok := groups[r.Worker()]
	if !ok || g.Runner != "herdr" {
		return nil
	}
	who, login := ResolvedOriginator(r.Originator, operator), g.EffectiveLogin(operator)
	switch {
	case login == operator && who != operator:
		return []string{fmt.Sprintf("subsidy: first group %s runs on the operator's account, which %s then burn", g.Name, seatWho(who, operator))}
	case login != operator && r.MatchesOriginator(operator, operator):
		return []string{fmt.Sprintf("first group %s declares login_for=%s, and the seat takes the operator's beads: it burns %s's login for the operator's work", g.Name, login, login)}
	}
	return nil
}
