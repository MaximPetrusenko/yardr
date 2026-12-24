package cli

import (
	"context"
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"yardr.dev/yardr/internal/pack"
	"yardr.dev/yardr/internal/server"
	"yardr.dev/yardr/internal/store"
)

// repoLineHelp is what check and apply say of a depot's own line.
const repoLineHelp = `
With --depot and no name, the line is the depot's own: ` + store.RepoLineFile + ` at the tip
of the depot's base branch, never of the working tree. Naming that depot's
.yardr directory reads the same line and implies its depot. The depot follows its
flows from there as soon as they land, each with its roles, max, pace and
for, and the yard stores none of them. What is left to apply is what the yard
keeps: its script groups and scripts, its people groups, and the depot's
flow pointers, which would win over the line and are cleared, each named in
the plan. Another line's import into the depot whose flows this one has now
is replaced: the script and people groups it bound are kept, in this line's
record. No agent group is made: a role is worked by its seat (yardr seat).
--max, --pace and --flow are refused, since the repository says them.
`

// lineName takes the name of check and apply: one, or none with --depot for
// the depot's own line.
func lineName(use string) cobra.PositionalArgs {
	return func(c *cobra.Command, args []string) error {
		if len(args) > 0 || use == "connector" {
			return cobra.ExactArgs(1)(c, args)
		}
		if depot, _ := c.Flags().GetString("depot"); depot == "" {
			return fmt.Errorf("name a line, or give --depot <depot> alone for the line in that depot's repository (%s)", store.RepoLineFile)
		}
		return nil
	}
}

// firstArg is the name given, "" for the depot's own line.
func firstArg(args []string) string {
	if len(args) == 0 {
		return ""
	}
	return args[0]
}

// loadRepoRecord reads again the line a depot's repository held when rec was
// recorded, and refuses one that has another name now.
func loadRepoRecord(ctx context.Context, st store.API, rec store.PackImport) (*pack.Pack, error) {
	p, err := pack.LoadRecord(ctx, st, rec)
	if err == nil && p.Name != rec.Pack {
		return nil, fmt.Errorf("line %s was imported from the repository of depot %s, whose line is called %s now: yardr line check --depot %s", rec.Pack, rec.Depot, p.Name, rec.Depot)
	}
	return p, err
}

// loadDir reads the pack in a directory as the server does.
func loadDir(dir string) (*pack.Pack, error) { return server.LoadDir(dir) }

// openPackDir asks an existing yard before reading a local directory.
// Even a missing or broken working copy can have a valid line on the base.
func (a *app) openPackDir(w io.Writer, ctx context.Context, arg string, f *packFlags) (*pack.Pack, error) {
	home := f.opts.Home
	cfg, err := a.configReadOnly()
	if pack.IsURL(arg) && f.auth != "" && home == "" {
		if err != nil {
			return nil, err
		}
		home = cfg.Home
	}
	// Without a usable home, check the files alone. A valid directory
	// will reach the yard's own diagnostic when it needs a plan.
	if err == nil && !pack.IsURL(arg) && f.auth == "" {
		st, err := a.storeIfAny(ctx, cfg)
		if err != nil {
			return nil, err
		}
		if st != nil {
			p, owner, err := server.LoadYardDir(ctx, st, arg, f.opts.Depot)
			if owner != nil {
				f.opts.Depot = owner.Name
			}
			return a.checkedPack(w, p, err)
		}
	}
	return a.loadPack(w, ctx, nil, arg, f.opts.Depot, f.auth, home)
}

// checkDepot holds --depot to the pack: a pack of kind source is imported
// into the yard, and refuses it; a pack that names a depot's own (flows,
// groups, crew) is imported into a depot, and requires it; a yard-wide
// pack, sources lines alone, is planned without one too, its lines waiting
// for the depot.
func checkDepot(p *pack.Pack, depot string) error {
	if p.Kind == pack.KindSource {
		if depot != "" {
			return fmt.Errorf("connector %s: it is imported into the yard, not into a depot (drop --depot)", p.Name)
		}
		return nil
	}
	if depot == "" && !p.YardWide() {
		return fmt.Errorf("%s %s is valid; it has flows, groups or crew, so it is checked and applied against a depot: name one with --depot <depot> (yardr depot list)", p.Noun(), p.Name)
	}
	return nil
}
