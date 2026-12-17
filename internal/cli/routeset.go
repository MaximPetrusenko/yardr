package cli

import (
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"yardr.dev/yardr/internal/store"
)

// routeSetCmd is yardr route set: where a route's beads go changed, which
// beads they are kept, as group set does for a group. The route keeps its
// id, so events and bead show lines that cite it still name this route.
func (a *app) routeSetCmd() *cobra.Command {
	var group, note, name string
	var further []string
	cmd := &cobra.Command{
		Use:   "set <id|name>",
		Short: "Change where a route's beads go and keep the rest",
		Long: `Changes where a route's beads go and keeps which beads they are:
--group with its quota condition, the further groups with --else, and
--note. What is not named is kept, and the route keeps its
id, so events and bead show lines that cite it still name this route.
--else replaces the further groups, so name every one wanted; --else ''
drops them, and --note '' drops the note. A set that changes nothing
writes nothing. A set that would tie a route of the same scope already
standing is refused, as an add is.

The stage, type, depot, labels, bead priority and originator are the
route's identity, and are not changed here: restate them with yardr route
rm <id|name> and yardr route add. A bead claimed through the route keeps its
group until its session ends; the next claim takes the new chain.`,
		Example: `  yardr route set 57h28dx9dx9cmydnrzj9 --group 'yardr-builders@Weekly<target' --else muse-builders
  yardr route set 57h28dx9dx9cmydnrzj9 --note "P0 reserve: strong group whatever the week says"`,
		Args: cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			fl := c.Flags()
			if !fl.Changed("group") && !fl.Changed("else") && !fl.Changed("note") && !fl.Changed("name") {
				return fmt.Errorf("nothing to set: give --group, --else, --note or --name")
			}
			var e store.RouteEdit
			if fl.Changed("group") {
				if strings.TrimSpace(group) == "" {
					return fmt.Errorf("give a group: --group <group>[@<condition>]")
				}
				g := store.ParseRouteGroup(group)
				e.Group = &g
			}
			if fl.Changed("else") {
				tail := []store.RouteGroup{}
				for _, s := range further {
					if strings.TrimSpace(s) == "" {
						continue
					}
					tail = append(tail, store.ParseRouteGroup(s))
				}
				e.Else = &tail
			}
			if fl.Changed("note") {
				e.Note = &note
			}
			if fl.Changed("name") {
				e.Name = &name
			}
			st, err := a.store(c.Context())
			if err != nil {
				return err
			}
			routes, err := st.Routes(c.Context())
			if err != nil {
				return err
			}
			r, err := routeByRef(routes, args[0])
			if err != nil {
				return err
			}
			ch, err := st.SetRoute(c.Context(), r.ID, e, a.who())
			if err != nil {
				return err
			}
			for _, w := range routeWarnings(c.Context(), st, ch.Is) {
				fmt.Fprintf(c.ErrOrStderr(), "warning: route %s: %s\n", ch.Is.ID, w)
			}
			changes := routeChanges(ch.Was, ch.Is)
			return a.out(c.OutOrStdout(), ch.Is, func(w io.Writer) {
				if len(changes) == 0 {
					fmt.Fprintf(w, "route %s unchanged: it is set so already\n", args[0])
					return
				}
				fmt.Fprintf(w, "route %s saved\n%s\n", args[0], changeLines(changes))
			})
		},
	}
	f := cmd.Flags()
	f.StringVarP(&group, "group", "g", "", "the group to send to, with an optional quota condition: 'builders@Weekly<80'")
	f.StringArrayVar(&further, "else", nil, "a further group, tried when the ones before it are passed over; replaces the further groups, so name every one wanted (--else '' drops them)")
	f.StringVar(&note, "note", "", "why this route ranks as it does, in words (--note '' drops it)")
	f.StringVar(&name, "name", "", "a short name a person can say instead of the route id (--name '' clears it)")
	cmd.SetFlagErrorFunc(func(c *cobra.Command, err error) error {
		name, ok := strings.CutPrefix(err.Error(), "unknown flag: --")
		if !ok || !slices.Contains([]string{"stage", "type", "depot", "label", "bead-priority", "originator"}, name) {
			return err
		}
		id := "<id>"
		if args := c.Flags().Args(); len(args) == 1 {
			id = args[0]
		}
		return fmt.Errorf("--%s is which beads the route takes, which route set does not change; restate the route with yardr route rm %s and yardr route add", name, id)
	})
	return cmd
}
