package store

import (
	"context"
	"fmt"
	"slices"
	"strconv"

	bolt "go.etcd.io/bbolt"
)

// A seat says who works a role: a Route with a Role and no stage, one for
// each role and originator (design yardr-vzhx 3.3). A flow whose stages name
// roles sends its beads by them (Seating.Route); any other goes by the routes.

// Seating is what of the yard says which role works a bead: its stored flows,
// the depots' pointers to them and the records of the lines' imports. A nil
// one is a yard whose flows name no role, where the routes alone decide.
type Seating struct {
	flows    []Flow
	pointers []FlowPointer
	packs    []PackImport
}

// SeatPath is how a bead came to its role: the flow and stage that name it,
// and the for entry that did in place of the stage's own.
type SeatPath struct {
	Flow  string `json:"flow"`
	Stage string `json:"stage"`
	Role  string `json:"role"`
	For   string `json:"for,omitempty"`
	// Pace is PaceOff where the line waives the seat's comparisons.
	Pace string `json:"pace,omitempty"`
	// NoRowFor is the originator the seat has no row for: the bead waits.
	NoRowFor string `json:"no_row_for,omitempty"`
	// ByRoute says that the yard has no seat row at all, so the bead goes by
	// its routes as if its flow named no role.
	ByRoute bool `json:"by_route,omitempty"`
}

// String is the path in words: "role strong-builders (for label=eyes) of flow
// starter.default, stage new".
func (p SeatPath) String() string {
	entry := ""
	if p.For != "" {
		entry = " (for " + p.For + ")"
	}
	return fmt.Sprintf("role %s%s of flow %s, stage %s", p.Role, entry, p.Flow, p.Stage)
}

// Unseated says why nobody works a bead whose role has no row for it.
func (p SeatPath) Unseated() string {
	return fmt.Sprintf("%s: its seat has no row for originator %s, and none for any originator (yardr seat list %s)", p, p.NoRowFor, p.Role)
}

// NoSeats is what a ByRoute path says.
const NoSeats = "the yard has no seats yet: routed by routes"

// Routed is r, what a claim says of its route, with the role the bead came by.
func (p *SeatPath) Routed(r Routed) Routed {
	if p != nil && !p.ByRoute {
		r.Role, r.For = p.Role, p.For
	}
	return r
}

func namesRoles(flows []Flow) bool {
	return slices.ContainsFunc(flows, func(f Flow) bool { return len(f.Roles) > 0 })
}

// ReadSeating reads the yard's Seating through its API.
func ReadSeating(ctx context.Context, st API) (*Seating, error) {
	flows, err := st.ListFlows(ctx)
	if err != nil || !namesRoles(flows) {
		return nil, err
	}
	s := &Seating{flows: flows}
	if s.pointers, err = st.FlowPointers(ctx); err != nil {
		return nil, err
	}
	s.packs, err = st.Packs(ctx)
	return s, err
}

// seatingIn is ReadSeating inside a transaction.
func seatingIn(tx *bolt.Tx) (*Seating, error) {
	s := new(Seating)
	err := each(tx, bFlows, "", func(_ []byte, f *Flow) error { s.flows = append(s.flows, *f); return nil })
	if err != nil || !namesRoles(s.flows) {
		return nil, err
	}
	if err := each(tx, bFlowPtrs, "", func(_ []byte, p *FlowPointer) error { s.pointers = append(s.pointers, *p); return nil }); err != nil {
		return nil, err
	}
	return s, each(tx, bPacks, "", func(_ []byte, p *PackImport) error { s.packs = append(s.packs, *p); return nil })
}

// flowOf is the stored flow governing b, as resolveFlow finds it: a pin, else
// the depot's pointer for the type, else its own. Nil where that is a flow of
// the repository, which names no roles, or none.
func (s *Seating) flowOf(b Bead) *Flow {
	if s == nil || NotWork[b.Type] {
		return nil
	}
	name := PinnedFlow(&b)
	if name == "" && b.Depot != nil {
		for _, typ := range []string{b.Type, ""} {
			i := slices.IndexFunc(s.pointers, func(p FlowPointer) bool { return p.Depot == *b.Depot && p.Type == typ })
			if i >= 0 {
				name = s.pointers[i].Flow
				break
			}
		}
	}
	for _, n := range flowNames(name) {
		if i := slices.IndexFunc(s.flows, func(f Flow) bool { return f.Name == n }); i >= 0 {
			return &s.flows[i]
		}
	}
	return nil
}

// forKeys are the words a for entry may ask of a bead, each with what the
// bead says of it.
var forKeys = map[string]func(b Bead, operator string) []string{
	"label":    func(b Bead, _ string) []string { return b.Labels },
	"type":     func(b Bead, _ string) []string { return []string{b.Type} },
	"priority": func(b Bead, _ string) []string { return []string{strconv.Itoa(b.Priority)} },
	"originator": func(b Bead, operator string) []string {
		return []string{BeadOriginator(b, operator)}
	},
}

// CheckForWhen refuses a when that no bead could match: words that are no
// key=value, or a key a bead does not answer, as a misspelt one is.
func CheckForWhen(when string) error {
	where, err := ParseWhere(when)
	for key := range where {
		if forKeys[key] == nil {
			return fmt.Errorf("%s: %s is nothing a for entry asks of a bead (label, type, priority, originator)", when, key)
		}
	}
	return err
}

// matches reports whether e is for b: each key it names holds, a key given
// several values by any one of them, as in a hook's says lines.
func (e ForEntry) matches(b Bead, operator string) bool {
	where, err := ParseWhere(e.When)
	if err != nil {
		return false
	}
	for key, want := range where {
		says, ok := forKeys[key]
		if !ok || !slices.ContainsFunc(says(b, operator), func(v string) bool { return slices.Contains(WhereValues(want), v) }) {
			return false
		}
	}
	return true
}

// seatPath is the role f gives b in its stage: the first for entry that
// matches it, else the stage's own; nil where the stage has none.
func (f *Flow) seatPath(b Bead, operator string) *SeatPath {
	if f == nil {
		return nil
	}
	r := f.Roles[b.Stage]
	p := &SeatPath{Flow: f.Name, Stage: b.Stage, Role: r.Role, Pace: r.Pace}
	if i := slices.IndexFunc(r.For, func(e ForEntry) bool { return e.matches(b, operator) }); i >= 0 {
		p.For, p.Role, p.Pace = r.For[i].When, or(r.For[i].Role, p.Role), or(r.For[i].Pace, p.Pace)
	}
	if p.Role == "" {
		return nil
	}
	return p
}

// Route is the route b takes and, where its flow names a role for its stage,
// how it came to it. A role is resolved by what the line declares it as, which
// the import record's binding shows: one bound to a group that starts no
// agents, a script's or people's, is that group; one bound to an agent group,
// or to none, is the role's seat, so the binding never picks who the agent is.
// A role with no row for the bead's originator is the people group of its
// name, else the route is nil: nobody works the bead.
func (s *Seating) Route(routes []Route, b Bead, operator string, groups map[string]Group) (*Route, *SeatPath) {
	f := s.flowOf(b)
	p := f.seatPath(b, operator)
	if p == nil {
		return MatchRoute(routes, b, operator, groups), nil
	}
	everyone := OriginatorAny
	if b.Depot != nil {
		if rec := flowPack(s.packs, *b.Depot, f.Name); rec != nil {
			p.Pace = or(rec.Pace[b.Stage], p.Pace)
			if g, ok := groups[rec.Groups[p.Role]]; ok && g.Runner != "herdr" {
				return &Route{Role: p.Role, Group: g.Name, Originator: &everyone}, p
			}
		}
	}
	row := seatRow(routes, p.Role, BeadOriginator(b, operator), operator)
	switch g := groups[p.Role]; {
	case row != nil && p.Pace == PaceOff:
		return row.withoutPace(), p
	case row != nil:
		return row, p
	case g.Runner == "manual":
		return &Route{Role: p.Role, Group: g.Name, Originator: &everyone}, p
	case !slices.ContainsFunc(routes, func(r Route) bool { return r.Role != "" }):
		// A bridge to a yard with seats (yardr-4216), and no second way to
		// route: take this case out, with ByRoute, once every yard has them.
		p.ByRoute = true
		return MatchRoute(routes, b, operator, groups), p
	}
	p.NoRowFor = BeadOriginator(b, operator)
	return nil, p
}

// Match is Route without how the bead came to it.
func (s *Seating) Match(routes []Route, b Bead, operator string, groups map[string]Group) *Route {
	r, _ := s.Route(routes, b, operator, groups)
	return r
}

// matchIn is Seating.Match inside a transaction, for one bead.
func matchIn(tx *bolt.Tx, routes []Route, b Bead, operator string, groups map[string]Group) (*Route, error) {
	s, err := seatingIn(tx)
	if err != nil {
		return nil, err
	}
	return s.Match(routes, b, operator, groups), nil
}

// seatRow is the row of role's seat that takes originator's beads: the one
// naming them, else the one for any, else, for the operator's, the one naming
// no one.
func seatRow(routes []Route, role, originator, operator string) (row *Route) {
	rank := 0
	for i, r := range routes {
		at := 0
		switch {
		case r.Role != role:
		case r.Originator == nil && originator == operator:
			at = 1
		case r.Originator == nil:
		case *r.Originator == OriginatorAny:
			at = 2
		case *r.Originator == originator:
			at = 3
		}
		if at > rank {
			row, rank = &routes[i], at
		}
	}
	return row
}

// withoutPace is the seat with its order kept and its comparisons left out.
func (r Route) withoutPace() *Route {
	r.When, r.Else = "", slices.Clone(r.Else)
	for i := range r.Else {
		r.Else[i].When = ""
	}
	return &r
}

// Word names the route as a sentence says it: "seat builders", "role
// decisions" for a role the line's import binds, or "route <name or id>".
func (r Route) Word() string {
	switch {
	case r.Role != "" && r.ID == "":
		return "role " + r.Role
	case r.Role != "":
		return "seat " + r.Role
	}
	return "route " + or(r.Name, r.ID)
}
