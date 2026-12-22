// group list and group show, as they say which line keeps a script group.

package cli

import (
	"context"
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"

	"yardr.dev/yardr/internal/pack"
	"yardr.dev/yardr/internal/store"
)

// lineScripts are the groups of the yard that a line keeps, by name.
func lineScripts(ctx context.Context, st store.API, groups []store.Group) (map[string]pack.LineScript, error) {
	records, err := st.Packs(ctx)
	if err != nil {
		return nil, err
	}
	return pack.LineScripts(records, groups), nil
}

// groupRow is a row of group list: the group, and the line and depot that
// keep it where a line does.
type groupRow struct {
	store.Group
	pack.LineScript
}

// groupRows are gs as group list's rows.
func groupRows(gs []store.Group, kept map[string]pack.LineScript) []groupRow {
	out := make([]groupRow, len(gs))
	for i, g := range gs {
		out[i] = groupRow{g, kept[g.Name]}
	}
	return out
}

// printGroups prints group list's table.
func printGroups(w io.Writer, rows []groupRow, grants []store.SourceGrant, words func(store.SourceGrant) string) {
	lines := [][]string{}
	for _, g := range rows {
		// What the group's sessions may call of the declared sources:
		// "crm: note (update), read; wiki: page".
		var calls []string
		for _, gr := range grantedTo(grants, store.Grantee{Group: g.Name}) {
			calls = append(calls, gr.Source+asSuffix(gr)+": "+words(gr))
		}
		limit := strconv.Itoa(g.Limit)
		if g.Limit == 0 {
			limit = "0 (paused)"
		}
		lines = append(lines, []string{g.Name, or(g.LineScript.Words(), "-"), g.Runner, limit, or(strings.Join(g.Members, ","), "-"), or(strings.Join(calls, "; "), "-"), fmtSets(g.Config)})
	}
	table(w, "NAME\tLINE\tRUNNER\tLIMIT\tMEMBERS\tCALLS\tCONFIG", lines)
}

// keptByLine are the script groups that the line named line keeps, by depot,
// as line show prints them; none with no yard to ask.
func keptByLine(ctx context.Context, st store.API, line string) (map[string][]string, error) {
	if st == nil {
		return nil, nil
	}
	gs, err := st.Groups(ctx)
	if err != nil {
		return nil, err
	}
	kept, err := lineScripts(ctx, st, gs)
	if err != nil {
		return nil, err
	}
	out := map[string][]string{}
	for _, name := range slices.Sorted(maps.Keys(kept)) {
		if l := kept[name]; l.Line == line {
			out[l.Depot] = append(out[l.Depot], name)
		}
	}
	return out, nil
}

// printKept prints the script groups a line keeps, a depot to a line.
func printKept(w io.Writer, noun string, kept map[string][]string) {
	fmt.Fprintf(w, "script groups the %s keeps, by depot:\n", noun)
	for _, depot := range slices.Sorted(maps.Keys(kept)) {
		fmt.Fprintf(w, "  %s: %s\n", depot, strings.Join(kept[depot], ", "))
	}
}
