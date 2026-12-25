package pack

import (
	"fmt"
	"path"
	"slices"
	"strings"

	"yardr.dev/yardr/internal/store"
)

// warnings says what an import goes through with and the yard then fails at:
// the assembly a line brings can land nothing in a git depot whose base is not
// a local branch. A line's script named merge-local lands on local branches
// only, and holds every approved bead of a depot whose base is not one, such as
// the origin/main of a clone. It is said in the plan, so before any yes, and
// refuses nothing: a yard that lands by pull request wants that base.
func (b *planner) warnings() error {
	lands := slices.ContainsFunc(b.p.Groups, func(g Group) bool { return path.Base(g.Run) == "merge-local" })
	// merge-local's own test of its base.
	local := func(branch string) bool {
		_, err := store.ResolveRef(b.ctx, b.depot.Path, "refs/heads/"+branch)
		return err == nil
	}
	if b.depot.IsDir() || !lands || local(b.depot.Base) {
		return nil
	}
	// One sentence, with the command last so that nothing follows it in a paste.
	warning := fmt.Sprintf("the base of %s, %s, is not a local branch: the line's assembly lands on local branches only and would hold every approved bead (docs/line.md, section 4)", b.depot.Name, b.depot.Base)
	// What follows the remote in <remote>/<branch> names the local branch to
	// offer, where the checkout has it: a clone has its remote's default.
	if _, name, ok := strings.Cut(strings.TrimPrefix(b.depot.Base, "refs/remotes/"), "/"); ok && local(name) {
		warning += fmt.Sprintf("; to land on the local branch %s instead: yardr depot base %s %s", name, b.depot.Name, shellQuote(name))
	}
	b.plan.Warnings = append(b.plan.Warnings, warning)
	return nil
}
