package cli

import (
	"context"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"yardr.dev/yardr/internal/config"
	"yardr.dev/yardr/internal/pack"
	"yardr.dev/yardr/internal/store"
)

// A move starts before the depot has a line. Only then can a check have
// just a before record. An explicit ref must always supply a line.
func (a *app) openCheck(c *cobra.Command, args []string, f *checkFlags) (store.API, *config.Config, *pack.Pack, error) {
	if c.Flags().Changed("ref") && (!f.probe || len(args) != 0 || f.ref == "" || strings.HasPrefix(f.ref, "-")) {
		return nil, nil, nil, fmt.Errorf("--ref requires a git ref, --probe and --depot without a line name")
	}
	if f.probe && f.opts.Depot == "" {
		return nil, nil, nil, fmt.Errorf("--probe requires --depot")
	}
	ctx := c.Context()
	if !f.probe || len(args) > 0 {
		return a.openPack(c.OutOrStdout(), c.ErrOrStderr(), ctx, firstArg(args), &f.packFlags, func() error { return a.onboard(c) }, true)
	}
	if err := a.onboard(c); err != nil {
		return nil, nil, nil, err
	}
	st, cfg, err := a.packOptions(c.ErrOrStderr(), ctx, &f.packFlags)
	if err != nil {
		return nil, nil, nil, err
	}
	d, err := st.GetDepot(ctx, f.opts.Depot)
	if err != nil {
		return nil, nil, nil, err
	}
	proposed := *d
	if f.ref != "" {
		if d.IsDir() {
			return nil, nil, nil, fmt.Errorf("--ref needs a git repository: depot %s is a directory", d.Name)
		}
		proposed.Base = f.ref
	} else if repo, err := st.RepoFlows(ctx, d.Name); err != nil || !repo.Line {
		return st, cfg, nil, err
	}
	p, err := pack.LoadRepo(ctx, proposed)
	p, err = a.checkedPack(c.OutOrStdout(), p, err)
	return st, cfg, p, err
}

func (a *app) probeBefore(c *cobra.Command, st store.API, depot string) error {
	p, err := probeLine(c.Context(), st, depot, a.who(), "", nil, nil)
	if err != nil {
		return err
	}
	return a.out(c.OutOrStdout(), map[string]any{"probe": p}, p.print)
}

type lineProbe struct {
	Depot      string              `json:"depot"`
	Ref        string              `json:"ref,omitempty"`
	Ticket     bool                `json:"compute_ticket"`
	Unrecorded []store.FlowPointer `json:"unrecorded_pointers,omitempty"`
	Covered    []string            `json:"covered_routes,omitempty"`
	Rows       []probeRow          `json:"rows"`
	Failed     bool                `json:"failed"`
}

type probeRow struct {
	From   string           `json:"from"`
	Bead   routeExplainBead `json:"bead"`
	Before probeWorker      `json:"before"`
	After  *probeWorker     `json:"after,omitempty"`
	Diff   string           `json:"diff,omitempty"`
}

type probeWorker struct {
	Flow  string             `json:"flow,omitempty"`
	Route string             `json:"route,omitempty"`
	Role  *store.SeatPath    `json:"role,omitempty"`
	Chain []store.RouteGroup `json:"chain,omitempty"`
}

func (w probeWorker) String() string {
	var parts []string
	if w.Role != nil {
		if w.Role.NoRowFor != "" {
			return "no worker: " + w.Role.Unseated()
		}
		parts = append(parts, w.Role.String())
		if w.Role.ByRoute {
			parts = append(parts, store.NoSeats)
		}
	} else if w.Flow != "" {
		parts = append(parts, "flow "+w.Flow)
	}
	if w.Route != "" {
		parts = append(parts, "route "+w.Route)
	}
	if len(w.Chain) == 0 {
		parts = append(parts, "no worker")
	} else {
		var chain []string
		for _, g := range w.Chain {
			chain = append(chain, g.String())
		}
		parts = append(parts, strings.Join(chain, " else "))
	}
	return strings.Join(parts, ", ")
}

func (p *lineProbe) print(w io.Writer) {
	fmt.Fprintf(w, "probe depot %s", p.Depot)
	if p.Ref != "" {
		fmt.Fprint(w, " at ref "+p.Ref)
	}
	fmt.Fprintln(w)
	if p.Ticket {
		fmt.Fprintln(w, "  test command takes its own compute ticket")
	} else {
		fmt.Fprintln(w, "  no compute ticket found in the test command")
	}
	for _, ptr := range p.Unrecorded {
		fmt.Fprintf(w, "  %s -> %s: no import record\n", ptr, ptr.Flow)
	}
	for _, row := range p.Rows {
		b := row.Bead
		fmt.Fprintf(w, "  %s: stage %s, type %s, P%d, originator %s", row.From, b.Stage, b.Type, b.Priority, b.Originator)
		if len(b.Labels) > 0 {
			fmt.Fprint(w, ", labels "+strings.Join(b.Labels, ", "))
		}
		if b.Pin != "" {
			fmt.Fprint(w, ", pinned to "+b.Pin)
		}
		fmt.Fprintf(w, "\n    before: %s\n", row.Before)
		if row.After != nil {
			fmt.Fprintf(w, "    after:  %s\n", row.After)
		}
		if row.Diff != "" {
			fmt.Fprintln(w, "    "+row.Diff)
		}
	}
}

// Only read the command and a local gate it names. A check never runs the
// gate or takes its word from a working copy of a git depot.
var computeCall = regexp.MustCompile(`(^|[[:space:]/])yardr[[:blank:]]+compute([[:blank:]]|$)`)

func probeTicket(ctx context.Context, d store.Depot, commit string) bool {
	has := func(text string) bool {
		for line := range strings.Lines(text) {
			cmd, _, _ := strings.Cut(line, "#")
			if computeCall.MatchString(cmd) && !strings.Contains(cmd, "compute --help") {
				return true
			}
		}
		return false
	}
	if has(d.Test) {
		return true
	}
	words := strings.Fields(d.Test)
	if len(words) > 0 && (words[0] == "sh" || words[0] == "bash") {
		words = words[1:]
	}
	if len(words) == 0 || !filepath.IsLocal(words[0]) {
		return false
	}
	path := filepath.Clean(words[0])
	if d.IsDir() {
		root, err := os.OpenRoot(d.Path)
		if err != nil {
			return false
		}
		defer root.Close()
		if info, err := root.Stat(path); err != nil || !info.Mode().IsRegular() {
			return false
		}
		data, err := root.ReadFile(path)
		return err == nil && has(string(data))
	}
	if commit == "" {
		return false
	}
	text, err := git(ctx, d.Path, "cat-file", "blob", commit+":"+path)
	return err == nil && has(text)
}

// plannedRouting follows the same objects as apply. A differing stored
// flow stays as it is. A repository line replaces the depot's files
// instead, and only the pointers the plan clears stop taking precedence.
func plannedRouting(before *routing, repo *store.RepoFlows, ptrs []store.FlowPointer, plan *pack.Plan, line *pack.Pack) *routing {
	after := *before
	after.byName = maps.Clone(before.byName)
	rec := plan.ImportRecord(pack.ApplyOptions{})
	if pack.FromRepo(rec) {
		repo = &store.RepoFlows{Depot: plan.Depot, Line: true}
		for _, f := range line.Flows {
			sf := f.StoreFlow(f.Name)
			repo.Flows = append(repo.Flows, store.RepoFlow{Name: f.Name, Type: f.Type, Flow: &sf})
		}
	}
	var added []store.Flow
	ptrs = slices.Clone(ptrs)
	for _, o := range plan.Objects {
		if o.Action != pack.Create && o.Action != pack.Change {
			continue
		}
		switch {
		case o.Group != nil:
			after.byName[o.Group.Name] = *o.Group
		case o.Flow != nil:
			added = append(added, *o.Flow)
		case o.Pointer != nil:
			ptrs = slices.DeleteFunc(ptrs, func(p store.FlowPointer) bool { return p.Depot == plan.Depot && p.Type == o.Pointer.Type })
			if o.Pointer.Flow != "" {
				ptrs = append(ptrs, *o.Pointer)
			}
		}
	}
	after.seats = before.seats.WithPlan(added, repo, ptrs, rec)
	return &after
}

func probeLine(ctx context.Context, st store.API, depot, viewer, ref string, plan *pack.Plan, line *pack.Pack) (*lineProbe, error) {
	d, err := st.GetDepot(ctx, depot)
	if err != nil {
		return nil, err
	}
	rt, err := readRoutesAndGroups(ctx, st)
	if err != nil {
		return nil, err
	}
	flows, err := st.ListFlows(ctx)
	if err != nil {
		return nil, err
	}
	repo, err := st.RepoFlows(ctx, depot)
	if err != nil {
		return nil, err
	}
	ptrs, err := st.FlowPointers(ctx)
	if err != nil {
		return nil, err
	}
	packs, err := st.Packs(ctx)
	if err != nil {
		return nil, err
	}
	users, err := st.Users(ctx)
	if err != nil {
		return nil, err
	}
	open, err := st.ListBeads(ctx, store.BeadFilter{Depot: depot, Viewer: viewer})
	if err != nil {
		return nil, err
	}
	beads, err := st.ListBeads(ctx, store.BeadFilter{Depot: depot, All: true, Since: time.Now().AddDate(0, 0, -90), Viewer: viewer})
	if err != nil {
		return nil, err
	}
	rt.seats = store.DepotSeating(flows, repo, ptrs, packs)
	p := &lineProbe{Depot: depot, Ref: ref, Ticket: probeTicket(ctx, *d, repo.Commit)}
	var src sourcer
	for _, rec := range packs {
		if rec.Depot == depot {
			src.packs = append(src.packs, rec)
		}
	}
	for _, ptr := range ptrs {
		if ptr.Depot == depot && src.flowPack(ptr.Flow) == "" {
			p.Unrecorded = append(p.Unrecorded, ptr)
		}
	}
	move := probeMove{lineProbe: p, before: rt, plan: plan}
	if plan != nil {
		move.after = plannedRouting(rt, repo, ptrs, plan, line)
		for _, r := range rt.routes {
			if r.Role != "" {
				move.seatRows = append(move.seatRows, r)
			}
		}
	}
	move.routes(users)
	move.stages(repo, ptrs, open, beads)
	return p, nil
}

type probeMove struct {
	*lineProbe
	before, after *routing
	plan          *pack.Plan
	seatRows      []store.Route
}

func (m *probeMove) routes(users []store.User) {
	rt := m.before
	other := "non-operator"
	for _, u := range users {
		if u.Name != rt.operator && !u.IsOperator() {
			other = u.Name
			break
		}
	}
	if other == rt.operator {
		other += "-2"
	}
	for _, r := range store.EffectiveRoutes(rt.routes, &m.Depot, rt.operator, rt.byName) {
		b := store.Bead{Depot: &m.Depot, Stage: r.Stage, Type: "task", Labels: r.Labels(), Priority: store.DefaultPriority}
		if r.Type != nil {
			b.Type = *r.Type
		}
		if r.BeadPriority != nil {
			b.Priority = *r.BeadPriority
		}
		who := []string{store.ResolvedOriginator(r.Originator, rt.operator)}
		if who[0] == store.OriginatorAny {
			who = []string{rt.operator, other}
		}
		covered := true
		for _, name := range who {
			b.Originator = name
			row := m.record("route "+r.ID, b, r.Depot != nil)
			if row.After == nil || row.After.Role == nil || row.Diff != "" {
				covered = false
			}
			if row.After != nil && len(row.After.Chain) == 0 {
				m.plan.Refused = append(m.plan.Refused, fmt.Sprintf("route %s, stage %s, originator %s: %s", r.ID, b.Stage, b.Originator, row.After))
			}
		}
		if covered && r.Depot != nil {
			m.Covered = append(m.Covered, r.ID)
			m.plan.Notes = append(m.plan.Notes, "covers depot route "+r.ID+" (kept)")
		}
	}
}

// A shape can reach a stage other than where its example bead happens
// to be today. Replay it at each working stage, keeping label order.
func (m *probeMove) stages(repo *store.RepoFlows, ptrs []store.FlowPointer, open, beads []store.Bead) {
	seen := map[string]bool{}
	walk := func(from string, b store.Bead) {
		pin := store.PinnedFlow(&b)
		key := fmt.Sprintf("%q %q %q %d %q %t", pin, b.Type, b.Labels, b.Priority, b.Originator, from == "plain bead")
		if seen[key] {
			return
		}
		seen[key] = true
		var stages []string
		for _, rt := range []*routing{m.before, m.after} {
			if rt == nil {
				continue
			}
			if f := rt.seats.FlowOf(b); f != nil {
				for _, stage := range f.Stages {
					if !f.IsTerminal(stage) && !slices.Contains(stages, stage) {
						stages = append(stages, stage)
					}
				}
			}
		}
		if len(stages) == 0 && b.Stage != "" {
			stages = append(stages, b.Stage)
		}
		for _, stage := range stages {
			b.Stage = stage
			m.record(from, b, false)
		}
	}
	plain := func(typ, pin string) {
		b := store.Bead{Depot: &m.Depot, Type: or(typ, "task"), Priority: store.DefaultPriority, Originator: m.before.operator}
		if pin != "" {
			b.Metadata = map[string]any{"flow": pin}
		}
		walk("plain bead", b)
	}
	plain("", "")
	pointed := map[string]bool{}
	for _, ptr := range ptrs {
		if ptr.Depot == m.Depot {
			pointed[ptr.Flow] = true
			plain(ptr.Type, "")
		}
	}
	for _, f := range repo.Flows {
		if f.Type == "" && f.Name != "default" {
			// A pin-only flow may be between beads when the move is checked.
			if !pointed[f.Name] {
				plain("", f.Name)
			}
		} else {
			plain(f.Type, "")
		}
	}
	if m.plan != nil {
		for _, g := range m.plan.Governs {
			plain(g.Type, "")
		}
		for _, o := range m.plan.Objects {
			if o.Flow != nil && !slices.ContainsFunc(m.plan.Governs, func(g pack.Governs) bool { return g.Flow == o.Flow.Name }) {
				plain("", o.Flow.Name)
			}
		}
	}
	for _, b := range open {
		if pin := store.PinnedFlow(&b); pin != "" {
			plain(b.Type, pin)
		}
	}
	for _, b := range beads {
		b.Originator = store.BeadOriginator(b, m.before.operator)
		walk("shape "+b.ID, b)
	}
}

func probeWho(rt *routing, b store.Bead) probeWorker {
	r, path := rt.seats.Route(rt.routes, b, rt.operator, rt.byName)
	w := probeWorker{Role: path}
	if f := rt.seats.FlowOf(b); f != nil {
		w.Flow = f.Name
	}
	if r != nil {
		w.Route, w.Chain = r.ID, r.Groups()
	}
	return w
}

func (m *probeMove) record(from string, b store.Bead, own bool) probeRow {
	row := probeRow{From: from, Bead: routeExplainBead{
		ID: b.ID, Stage: b.Stage, Type: b.Type, Depot: b.Depot, Labels: b.Labels, Priority: b.Priority,
		Originator: b.Originator, Pin: store.PinnedFlow(&b),
	}, Before: probeWho(m.before, b)}
	if m.after != nil {
		// Leftover routes must not cover themselves. Defaults for stages
		// outside both flows still serve other lines in the yard.
		after := *m.after
		f := after.seats.FlowOf(b)
		inPlan := f != nil && slices.ContainsFunc(m.plan.Objects, func(o pack.Object) bool {
			return o.Flow != nil && o.Flow.Name == f.Name
		})
		wasWorking := workingStage(m.before.seats.FlowOf(b), b.Stage)
		if own || f == nil && wasWorking || inPlan && (wasWorking || workingStage(f, b.Stage)) {
			after.routes = m.seatRows
		}
		w := probeWho(&after, b)
		row.After = &w
		switch {
		case len(w.Chain) == 0:
			row.Diff = "no worker after the plan"
		case !slices.Equal(row.Before.Chain, w.Chain):
			row.Diff = "worker chain changed"
			if w.Role != nil && m.after.byName[w.Chain[0].Name].Runner == "herdr" {
				row.Diff = "agent chain differs from seat " + w.Role.Role
			}
		}
		m.Failed = m.Failed || row.Diff != ""
	}
	m.Rows = append(m.Rows, row)
	return row
}

func workingStage(f *store.Flow, stage string) bool {
	return f != nil && slices.Contains(f.Stages, stage) && !f.IsTerminal(stage)
}
