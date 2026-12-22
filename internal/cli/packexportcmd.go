package cli

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"io"
	"yardr.dev/yardr/internal/pack"
)

// packExportCmd is yardr pack export: the one verb that writes a pack
// where the others read one. use is the family whose help it is.
func (a *app) packExportCmd(use string) *cobra.Command {
	var o pack.ExportOptions
	c := &cobra.Command{
		Use:   "export --depot <depot> [--name <name>] <dir>",
		Short: "Write a depot's way of working out as a line directory",
		Long: `Writes the way of working of one depot to <dir> as a line: a directory
another yard can import (yardr ` + use + ` check, yardr ` + use + ` apply), or that you
can share. <dir> must be new or empty: a line is edited by hand once it is
written, and an export never merges with what is there.

What is written:

  line.yaml       the line's name (--name, else the depot's), the depot's
                  kind, and the flows that govern the depot: its own and
                  each bead type's, with their stages, outcomes and manual
                  moves, however the depot came by them (a line, the
                  store, or .yardr/flows in its repository)
  flows/          the stage file of each stage, as a brief shows it
  groups          in line.yaml, the groups that work those stages: an
                  agent group with its role and limit, a script group with
                  its script and limit, a people group; a group's calls of
                  a source are requests only, never permission grants
  roles/          the role of each agent group, as a brief reads it
  scripts/        the script of each script group: the file its command
                  names by its full path, byte for byte; or, where the
                  command starts with a file of the depot by its path there
                  (scripts/deploy $YARDR_STAGE), a script holding that
                  command and its arguments, so the depot's script stays
                  the one copy

In the role and stage files the operator's name becomes {{operator}}
again, wherever it stands as a whole word; an import puts the importing
yard's operator there. Each such line is printed: a word that only equals
the name is rewritten too, so read them.

What is never written, whatever the depot holds: a bead, a note, a
message or an inbox; a setting; a file of the depot other than its flows
and roles under .yardr/; its test command; an agent product, a model or an
agent's argument; a variable set before a group's command; an environment
file or a secret; the members of a people group; a user, a device or a
linked yard. This version writes no crew member, source definition or hook.
A group's calls of a source are written only as requests; no permission
grant is exported.

What the depot has and a line cannot say is not dropped silently: it is
printed under "left out", each with why. A group's agent, model and
arguments stay in the yard, and an import asks for them. A flow keeps the
roles, max, pace and for entries it already names. Otherwise the first
route for the whole stage gives its role. Earlier routes for a label,
type or bead priority become for entries in match order. An agent chain
uses a matching seat or gets a role of its own. Read "left out" for
yardr seat add commands, labels that take a seat and routes the line
cannot express, such as one requiring two labels at once.

A line names no yard. A route that sends a builders stage's beads of one
label to another yard's group (runner peer), asking no type or priority,
is a yardr seat add for the seat of that label, which the label on a bead
then wishes for. Any other filtered route to such a group is left out.

A crew member is not exported: where a role or stage
file names one of the yard's, the name stays as plain text and the line is
listed.

The export refuses, and writes nothing, where the line would be wrong
without saying so: a whole stage given to another yard's group (runner
peer), two groups or two flows that would get one name in the line, a
script group with a command no line can carry, an agent group with no
prompt or one whose prompt cannot be read, and a role or stage file that
already holds a {{placeholder}}. A line carries a command that names a
script by its full path, or one that starts with a file of the depot by its
path there and sets no variable from a command before it: put any other
command in a script of the depot, or name a script by its full path.

Nothing in the yard is changed, and nothing is asked. What was written is
read back as yardr ` + use + ` check reads a line, and the verdict is printed.`,
		Example: examplesOf(use,
			example{"line", "export --depot essays ./essays-line"},
			example{"line", "export --depot web --name team ~/lines/team"},
			example{"line", "check ./essays-line --depot <a depot of another yard>"}),
		Args: cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			st, err := a.store(c.Context())
			if err != nil {
				return err
			}
			// The operator as an import of this yard is told it (packOptions).
			o.Home, o.Dir, o.Operator = a.cfg.Home, args[0], yardOperator(c.Context(), st)
			ex, err := pack.Export(c.Context(), st, o)
			if err != nil {
				return err
			}
			return a.out(c.OutOrStdout(), ex, func(w io.Writer) { printExported(w, ex) })
		},
	}
	c.Flags().StringVar(&o.Depot, "depot", "", "the depot whose way of working is written")
	c.Flags().StringVar(&o.Name, "name", "", "what the line calls itself (default: the depot's name)")
	_ = c.MarkFlagRequired("depot")
	return c
}

func printExported(w io.Writer, ex *pack.Exported) {
	kind := ""
	if ex.Kind != "" {
		kind = ", kind " + ex.Kind
	}
	fmt.Fprintf(w, "line %s%s, written to %s from depot %s\n", ex.Pack, kind, ex.Dir, ex.Depot)
	fmt.Fprintln(w, "flows")
	for _, f := range ex.Flows {
		typ := ""
		if f.Type != "" {
			typ = "type " + f.Type + ", "
		}
		fmt.Fprintf(w, "  %-16s %s%d stages, from %s\n", f.Name, typ, f.Stages, f.From)
	}
	if len(ex.Groups) > 0 {
		fmt.Fprintln(w, "groups")
	}
	for _, g := range ex.Groups {
		fmt.Fprintf(w, "  %-16s %-7s %s\n", g.Name, g.Kind, strings.TrimSpace(g.File+"  (the yard's "+g.Yard+")"))
	}
	fmt.Fprintln(w, "files")
	for _, f := range ex.Files {
		fmt.Fprintln(w, "  "+f)
	}
	if len(ex.Restored) > 0 {
		fmt.Fprintf(w, "{{operator}} stands where the yard's files said %s; read each line, a word that only equals the name was rewritten too\n", ex.Operator)
		for _, p := range ex.Restored {
			fmt.Fprintf(w, "  %s:%d\n", p.File, p.Line)
		}
	}
	if len(ex.Left) > 0 {
		fmt.Fprintln(w, "left out")
		for _, l := range ex.Left {
			fmt.Fprintln(w, "  "+l)
		}
	}
	fmt.Fprintln(w, "never written: beads, notes, mail, settings, the depot's own files beside its flows and roles, its test command, crew members, source definitions, hooks or permission grants (group calls are requests only)")
	fmt.Fprintf(w, "checked: %s reads back as a line (yardr line check %s --depot <depot> shows what importing it would change)\n", ex.Dir, ex.Dir)
}
