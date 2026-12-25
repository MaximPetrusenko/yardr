package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"yardr.dev/yardr/internal/store"
)

// seatCmd is yardr seat: who works a role, for every depot whose line names
// it. A seat's row is a route keyed by a role and an originator alone
// (store.Route.Role), so it is written through the routes' calls.
func (a *app) seatCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "seat",
		Short: "Who works each role, for every depot whose line names it",
		Long: `A line's stages name roles (docs/lines.md), and a seat says which groups work
a role, in order, on every depot of the yard: one row for each role and
originator. A bead takes the row that names its originator, else the row for
any, else, for the operator's own beads, the row that names no one; a bead
with none of these waits, and an unrouted event names its originator. Until
the yard has its first row, beads go by the routes whatever their flows name.

At a stage whose own role is builders, the first bead label naming a seat
pins the build to that seat before any for entry. Its conditions still hold
even with pace off. Give a label a seat with yardr seat add.

The bead goes to the first group whose condition holds. A paused group (limit
0) is passed over; a group at its limit is waited for. A seat is for agents:
a role the line gives to people or to a script is bound by yardr line apply.
A flow that names no roles goes by the routes (yardr route).`,
	}
	cmd.AddCommand(a.seatListCmd(), a.seatAddCmd(), a.seatSetCmd(), a.seatRmCmd())
	return cmd
}

const seatChainHelp = `
<group> is a group that starts agents, or one at a linked yard, with an
optional condition after @ in the words of yardr route add: a further group
follows the word else, and "else wait" ends the row, so the bead waits. Quote
a chain with a condition, since a shell reads < as its own.`

func (a *app) seatListCmd() *cobra.Command {
	return &cobra.Command{
		Use: "list [role]", Short: "List the seats: each role's groups by originator", Args: cobra.MaximumNArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			st, err := a.store(c.Context())
			if err != nil {
				return err
			}
			settings, err := st.Settings(c.Context())
			if err != nil {
				return err
			}
			routes, err := st.Routes(c.Context())
			if err != nil {
				return err
			}
			seats := slices.DeleteFunc(routes, func(r store.Route) bool {
				return r.Role == "" || len(args) > 0 && r.Role != args[0]
			})
			operator := settings[store.OperatorSetting]
			who := func(r store.Route) string { return store.ResolvedOriginator(r.Originator, operator) }
			slices.SortFunc(seats, func(x, y store.Route) int {
				return strings.Compare(x.Role+"\x00"+who(x), y.Role+"\x00"+who(y))
			})
			return a.out(c.OutOrStdout(), seats, func(w io.Writer) {
				rows := make([][]string, 0, len(seats))
				for _, r := range seats {
					rows = append(rows, []string{r.Role, or(who(r), "-"), r.GroupList(), store.OneLine(r.Note)})
				}
				table(w, "ROLE\tORIGINATOR\tGROUPS\tNOTE", rows)
			})
		},
	}
}

func (a *app) seatAddCmd() *cobra.Command {
	var originator, note string
	cmd := &cobra.Command{
		Use:   "add <role> <group>[@<condition>] [else <group>[@<condition>]]... [else wait]",
		Short: "Give a role's seat a row: who works it for an originator's beads",
		Long: `Gives a role's seat a row: who works the role, in order, for the operator's
beads, or for those of --originator, a user or any. There is one row for each
role and originator: change one with yardr seat set.
` + seatChainHelp + `

It warns where the first group burns another login than the bead's own: a
group on a user's login that takes the operator's beads, and a subsidy, a
group on the operator's account that takes another's; and it names the agent
roles of the yard's flows that have no row yet, whose stages wait unrouted.
The row is added.`,
		Example: `  yardr seat add builders opus-builders
  yardr seat add builders 'opus-builders@Weekly<target+10 else spare-builders else wait'
  yardr seat add builders --originator hal hal-builders`,
		Args: cobra.MinimumNArgs(2),
		RunE: func(c *cobra.Command, args []string) error {
			chain, err := store.ParseSeatChain(strings.Join(args[1:], " "))
			if err != nil {
				return err
			}
			r := store.Route{Role: args[0], Note: note, Group: chain[0].Name, When: chain[0].When, Else: chain[1:]}
			if c.Flags().Changed("originator") {
				r.Originator = &originator
			}
			st, err := a.store(c.Context())
			if err != nil {
				return err
			}
			saved, err := st.AddRoute(c.Context(), r, a.who())
			if err != nil {
				return err
			}
			a.warnSeat(c, st, *saved)
			if roles := unseatedRoles(c.Context(), st); len(roles) > 0 {
				fmt.Fprintf(c.ErrOrStderr(), "warning: no seat row yet for: %s: their stages wait unrouted\n", strings.Join(roles, ", "))
			}
			return a.out(c.OutOrStdout(), saved, func(w io.Writer) {
				fmt.Fprintf(w, "seat %s: %s\n", saved.Role, saved.GroupList())
			})
		},
	}
	cmd.Flags().StringVar(&originator, "originator", "", "whose beads the row takes: a user, or any; unset: the operator's")
	cmd.Flags().StringVar(&note, "note", "", "why these groups in this order, in words; seat list prints it")
	return cmd
}

func (a *app) seatSetCmd() *cobra.Command {
	var originator string
	cmd := &cobra.Command{
		Use:   "set <role> <group>[@<condition>] [else <group>[@<condition>]]... [else wait]",
		Short: "Change who sits in a seat, for every depot whose line names the role",
		Long: `Changes who works a role, in order, for every depot whose line names it: the
operator's row, or that of --originator. The groups given replace the row's.
A bead a group has claimed keeps it until its session ends.

It is the operator's. Another asks for it with yardr bead ask --run 'seat set
...', and the card shows the seat as it is and as it would be.
` + seatChainHelp,
		Example: `  yardr seat set builders spare-builders else opus-builders
  yardr seat set builders --originator any 'opus-builders@Weekly<80 else wait'`,
		Args: cobra.MinimumNArgs(2),
		RunE: func(c *cobra.Command, args []string) error {
			chain, err := store.ParseSeatChain(strings.Join(args[1:], " "))
			if err != nil {
				return err
			}
			st, r, err := a.seatRow(c, args[0], originator)
			if err != nil {
				return err
			}
			further := chain[1:]
			ch, err := st.SetRoute(c.Context(), r.ID, store.RouteEdit{Group: &chain[0], Else: &further}, a.who())
			if err != nil {
				return err
			}
			a.warnSeat(c, st, ch.Is)
			return a.out(c.OutOrStdout(), ch.Is, func(w io.Writer) {
				if was := ch.Was.GroupList(); was != ch.Is.GroupList() {
					fmt.Fprintf(w, "seat %s: %s -> %s\n", r.Role, was, ch.Is.GroupList())
					return
				}
				fmt.Fprintf(w, "seat %s unchanged: it is set so already\n", r.Role)
			})
		},
	}
	cmd.Flags().StringVar(&originator, "originator", "", "whose row: a user, or any; unset: the operator's")
	return cmd
}

func (a *app) seatRmCmd() *cobra.Command {
	var originator string
	cmd := &cobra.Command{
		Use: "rm <role>", Short: "Remove a row of a role's seat", Args: cobra.ExactArgs(1),
		Long: `Removes the operator's row of a role's seat, or that of --originator. The
beads it took go by the row for any, where there is one, else they wait
unrouted. With the yard's last row every line goes by the routes again, and
the command warns of it.`,
		RunE: func(c *cobra.Command, args []string) error {
			st, r, err := a.seatRow(c, args[0], originator)
			if err != nil {
				return err
			}
			if err := st.DeleteRoute(c.Context(), r.ID, a.who()); err != nil {
				return err
			}
			if left, err := st.Routes(c.Context()); err == nil && !hasSeats(left) {
				fmt.Fprintln(c.ErrOrStderr(), "warning: that was the yard's last seat row: every line goes by the routes again (yardr route list)")
			}
			return a.out(c.OutOrStdout(), r, func(w io.Writer) {
				fmt.Fprintf(w, "seat %s: removed %s\n", r.Role, r.GroupList())
			})
		},
	}
	cmd.Flags().StringVar(&originator, "originator", "", "whose row: a user, or any; unset: the operator's")
	return cmd
}

// seatRow is the row of role's seat for originator, with the store it is in.
func (a *app) seatRow(c *cobra.Command, role, originator string) (store.API, *store.Route, error) {
	st, err := a.store(c.Context())
	if err != nil {
		return nil, nil, err
	}
	settings, err := st.Settings(c.Context())
	if err != nil {
		return nil, nil, err
	}
	routes, err := st.Routes(c.Context())
	if err != nil {
		return nil, nil, err
	}
	r, err := store.SeatRow(routes, role, originator, settings[store.OperatorSetting])
	return st, r, err
}

func (a *app) warnSeat(c *cobra.Command, st store.API, r store.Route) {
	for _, w := range routeWarnings(c.Context(), st, r) {
		fmt.Fprintf(c.ErrOrStderr(), "warning: seat %s: %s\n", r.Role, w)
	}
}

// unseatedRoles are the agent roles the yard's stored flows name that no seat
// row is for, sorted: every one but those an import bound to people or a
// script, and those a people group is named after. A yard that cannot be read
// names none, since the row is added either way.
func unseatedRoles(ctx context.Context, st store.API) []string {
	flows, ferr := st.ListFlows(ctx)
	packs, perr := st.Packs(ctx)
	groups, gerr := st.Groups(ctx)
	routes, rerr := st.Routes(ctx)
	if errors.Join(ferr, perr, gerr, rerr) != nil {
		return nil
	}
	runner := map[string]string{}
	for _, g := range groups {
		runner[g.Name] = g.Runner
	}
	missing := map[string]bool{}
	for _, f := range flows {
		for _, s := range f.Roles {
			missing[s.Role] = true
			for _, e := range s.For {
				missing[e.Role] = true
			}
		}
	}
	delete(missing, "")
	for _, p := range packs {
		for role, group := range p.Groups {
			if have := runner[group]; have != "" && have != "herdr" {
				delete(missing, role)
			}
		}
	}
	for _, r := range routes {
		delete(missing, r.Role)
	}
	maps.DeleteFunc(missing, func(role string, _ bool) bool { return runner[role] == "manual" })
	return slices.Sorted(maps.Keys(missing))
}

// hasSeats reports whether the yard has a seat row, from the first of which on
// beads are routed by role.
func hasSeats(routes []store.Route) bool {
	return slices.ContainsFunc(routes, func(r store.Route) bool { return r.Role != "" })
}

// withoutSeats is routes as route list lists them, in match order: a seat's row
// takes no stage and is seat list's.
func withoutSeats(routes []store.Route) []store.Route {
	store.SortRoutes(routes)
	return slices.DeleteFunc(routes, func(r store.Route) bool { return r.Role != "" })
}

// routedBy is what sends a bead to its group, in words: "route k2abc", or
// "seat strong-builders (for label=eyes)" with the flow's for entry.
func routedBy(r store.Route, entry string) string {
	return (store.SeatPath{For: entry}).Explain(r.Word())
}

// paused reports whether the yard's group g has limit 0.
func paused(groups map[string]store.Group, name string) bool {
	g, ok := groups[name]
	return ok && g.Limit == 0
}

func allPaused(r store.Route, groups map[string]store.Group) bool {
	return !slices.ContainsFunc(r.Groups(), func(g store.RouteGroup) bool {
		return g.Name != store.RouteWait && !paused(groups, g.Name)
	})
}

// unpaused is a seat without its paused groups, which it passes over as the
// dispatcher does; whole where all are paused, and any route that is no seat.
func unpaused(r store.Route, groups map[string]store.Group) store.Route {
	if r.Role == "" || allPaused(r, groups) {
		return r
	}
	kept := slices.DeleteFunc(slices.Clone(r.Groups()), func(g store.RouteGroup) bool { return paused(groups, g.Name) })
	r.Group, r.When, r.Else = kept[0].Name, kept[0].When, kept[1:]
	return r
}

// seatExceptions are the for entries of a stage that goes by a role, as flow
// show lists the routes that differ from a stage's plain one.
func seatExceptions(s store.StageRole) []flowException {
	var out []flowException
	for _, e := range s.For {
		out = append(out, flowException{Match: e.When, Groups: "role " + or(e.Role, s.Role)})
	}
	return out
}

// bySeat makes exp the explanation of a bead whose flow gives it a role: the
// role and its seat, and no route, except where the role has no seat row.
func (exp *routeExplanation) bySeat(seats *store.Seating, b store.Bead, routes []store.Route, groups map[string]store.Group, def, operator string) {
	r, path := seats.Route(routes, b, operator, groups)
	if exp.Role = path; path == nil || path.ByRoute {
		return
	}
	exp.Matches, exp.NonMatching, exp.SetAside, exp.Unserved = []routeExplainHit{}, []routeExplainMiss{}, []store.SetAside{}, []store.UnservedRoute{}
	exp.Winner, exp.Quota, exp.Seat = nil, nil, r
	if r == nil {
		return
	}
	if r.ID != "" {
		exp.Winner = &r.ID
	}
	exp.Quota = &routeExplainQuota{Groups: r.Groups(), ClaimTime: r.Gated(groups, def)}
	for _, g := range r.Groups() {
		if paused(groups, g.Name) {
			exp.Paused = append(exp.Paused, g.Name)
		}
	}
}

// printExplainSeat prints the role a bead's flow gives it and who works it.
func printExplainSeat(w io.Writer, exp routeExplanation, operator string) {
	fmt.Fprintln(w, exp.Role)
	r := exp.Seat
	switch {
	case exp.Role.ByRoute:
		fmt.Fprintln(w, store.NoSeats)
		return
	case r == nil:
		fmt.Fprintf(w, "the bead is unrouted: %s\n", exp.Role.Unseated())
		return
	case r.ID == "":
		fmt.Fprintf(w, "%s is worked by %s, bound by the line's import or its own name\n", r.Word(), r.GroupList())
	default:
		fmt.Fprintf(w, "%s, originator %s  -> %s\n", r.Word(), or(store.ResolvedOriginator(r.Originator, operator), "-"), r.GroupList())
	}
	if exp.Role.Pace == store.PaceOff {
		fmt.Fprintln(w, "pace: off, so the seat's conditions are waived and its order kept")
	}
	if len(exp.Paused) > 0 {
		fmt.Fprintf(w, "paused and passed over: %s\n", strings.Join(exp.Paused, ", "))
	}
	if exp.Quota.ClaimTime {
		fmt.Fprintln(w, "quota: the choice among the groups is made at the claim, from the windows then")
	}
}
