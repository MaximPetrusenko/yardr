package pack

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"yardr.dev/yardr/internal/store"
)

func (b *planner) flows(flows []Flow) error {
	have, err := b.st.ListFlows(b.ctx)
	if err != nil {
		return err
	}
	pointers, err := b.st.FlowPointers(b.ctx)
	if err != nil {
		return err
	}
	// The flows that govern the depot now. A checkout git cannot read has
	// none to show; the import does not need it, so it is a note.
	now := map[string]string{}
	depotFlows, err := b.st.DepotFlows(b.ctx, b.o.Depot)
	if err != nil {
		b.plan.Notes = append(b.plan.Notes, fmt.Sprintf("the flows governing depot %s now could not be read: %v", b.o.Depot, err))
	}
	for _, rf := range depotFlows {
		now[rf.Type] = rf.Flow.Name + " (" + rf.Source.String() + ")"
	}

	if b.p.repo != nil {
		return b.repoFlows(have, pointers, now)
	}
	want := map[string]store.Flow{} // by store name
	after := slices.Clone(pointers)
	var ptrObjects []Object
	for _, f := range flows {
		sf := f.StoreFlow(FlowName(b.p.Name, f.Name))
		i := slices.IndexFunc(have, func(h store.Flow) bool { return h.Name == sf.Name })
		if i < 0 {
			want[sf.Name] = sf
			b.add(Object{Kind: "flow", Name: sf.Name, Action: Create, Flow: &sf})
		} else {
			// A flow the yard already has stays as it is, and what stays is
			// what the beads that follow it are held to below.
			want[sf.Name] = have[i]
			hd, _ := have[i].Digest()
			wd, _ := sf.Digest()
			if hd == wd {
				b.add(Object{Kind: "flow", Name: sf.Name, Action: Unchanged, Flow: &sf})
			} else {
				changes := flowDiff(have[i], sf)
				if len(changes) == 0 && hd != "" && wd != "" {
					changes = []Diff{{"flow", "digest " + hd[:min(12, len(hd))], "digest " + wd[:min(12, len(wd))]}}
				}
				obj := Object{Kind: "flow", Name: sf.Name, Action: Differs, Changes: changes, Flow: &sf}
				setTextDiff(&obj, have[i].String(), sf.String())
				b.add(obj)
			}
		}

		ptr := store.FlowPointer{Depot: b.o.Depot, Type: f.Type, Flow: sf.Name}
		j := slices.IndexFunc(after, func(p store.FlowPointer) bool { return p.Depot == ptr.Depot && p.Type == ptr.Type })
		var g Governs
		if j < 0 {
			after = append(after, ptr)
			ptrObjects = append(ptrObjects, Object{Kind: "pointer", Name: ptr.String() + " -> " + ptr.Flow, Action: Create, Pointer: &ptr})
			g = Governs{Type: f.Type, Flow: sf.Name, Source: "store", Now: now[f.Type], InPack: true}
		} else {
			// Where the depot already follows a flow for this type, that
			// pointer stays and nothing is written.
			cur := after[j]
			if cur.Flow == ptr.Flow {
				ptrObjects = append(ptrObjects, Object{Kind: "pointer", Name: cur.String() + " -> " + cur.Flow, Action: Unchanged, Pointer: &cur})
				g = Governs{Type: f.Type, Flow: cur.Flow, Source: "store", Now: now[f.Type], InPack: true}
			} else {
				obj := Object{Kind: "pointer", Name: cur.String() + " -> " + cur.Flow, Action: Differs, Changes: []Diff{{"flow", cur.Flow, ptr.Flow}}, Pointer: &cur}
				setChangesDiff(&obj)
				ptrObjects = append(ptrObjects, obj)
				g = Governs{Type: f.Type, Flow: cur.Flow, Source: "store", Now: now[f.Type], InPack: false}
			}
		}
		if g.Now == "" {
			g.Now = "none"
			if f.Type != "" {
				g.Now = "the depot's flow"
			}
		}
		b.plan.Governs = append(b.plan.Governs, g)
	}
	for _, o := range ptrObjects {
		b.add(o)
	}
	for _, p := range pointers {
		if p.Depot != b.o.Depot || slices.ContainsFunc(flows, func(f Flow) bool { return f.Type == p.Type }) {
			continue
		}
		b.plan.Governs = append(b.plan.Governs, Governs{Type: p.Type, Flow: p.Flow, Source: "store", Now: now[p.Type]})
	}
	// A depot pointer in the store wins over the repository as a whole: its
	// default.flow and its type files stop governing, though they stay.
	own := slices.IndexFunc(after, func(p store.FlowPointer) bool { return p.Depot == b.o.Depot && p.Type == "" })
	// A dir depot is no repository: its flow files are in the directory.
	where := "repository"
	if b.depot.IsDir() {
		where = "directory"
	}
	for _, rf := range depotFlows {
		if own < 0 || len(flows) == 0 || rf.Source.Kind != "repo" {
			continue
		}
		what := "the depot's beads"
		if rf.Type != "" {
			what = "beads of type " + rf.Type
			// The depot's flow takes the type over, unless the type has a
			// pointer of its own afterwards: that one governs it, and is
			// listed above.
			if !slices.ContainsFunc(after, func(p store.FlowPointer) bool { return p.Depot == b.o.Depot && p.Type == rf.Type }) {
				b.plan.Governs = append(b.plan.Governs, Governs{Type: rf.Type, Flow: after[own].Flow, Source: "store", Now: now[rf.Type]})
			}
		}
		b.plan.Notes = append(b.plan.Notes, fmt.Sprintf("depot %s's %s carries %s (%s), which governs %s now. The import points the depot at a flow in the store, and a store pointer wins over the %s's flow files: the file stays where it is and governs nothing until the pointer is cleared (yardr depot flow %s --clear).",
			b.o.Depot, where, rf.Source.Path, rf.Source.String(), what, where, b.o.Depot))
	}
	return b.strays(want, after)
}

// flowDiff compares a stored flow with the pack's, stage by stage in the
// line format a flow file is written in.
func flowDiff(old, new store.Flow) []Diff {
	var out []Diff
	if !slices.Equal(old.Stages, new.Stages) {
		out = append(out, Diff{"stages", strings.Join(old.Stages, ", "), strings.Join(new.Stages, ", ")})
	}
	line := func(f store.Flow, s string) string {
		switch {
		case f.IsTerminal(s):
			return "terminal"
		case !slices.Contains(f.Stages, s):
			return "no such stage"
		case len(f.Transitions[s]) == 0:
			return "no way out"
		}
		return "-> " + strings.Join(f.Edges(s), " | ")
	}
	stages := slices.Clone(new.Stages)
	for _, s := range old.Stages {
		if !slices.Contains(stages, s) {
			stages = append(stages, s)
		}
	}
	for _, s := range stages {
		if o, n := line(old, s), line(new, s); o != n {
			out = append(out, Diff{"stage " + s, o, n})
		}
	}
	// A stage's role and settings are no part of the line format, so they
	// are compared apart, as the stored flow keeps them.
	for _, s := range stages {
		if o, n := old.Roles[s].String(), new.Roles[s].String(); o != n {
			out = append(out, Diff{"stage " + s + " role", or(o, "none"), or(n, "none")})
		}
	}
	return out
}

// strays refuses the plan while an open bead that would follow one of the
// pack's flows sits in a stage that flow lacks: the store refuses the
// pointer and the flow for the same reason (store.SetFlowPointer,
// store.PutFlow), and an import that stopped halfway there would leave the
// yard between two states. want are the pack's flows by store name, after
// the pointers as the import would leave them.
func (b *planner) strays(want map[string]store.Flow, after []store.FlowPointer) error {
	beads, err := b.st.ListBeads(b.ctx, store.BeadFilter{})
	if err != nil {
		return err
	}
	pointer := func(depot, typ string) string {
		for _, p := range after {
			if p.Depot == depot && p.Type == typ {
				return p.Flow
			}
		}
		return ""
	}
	lost := map[string][]string{}
	for _, bead := range beads {
		if bead.Status == "closed" || store.NotWork[bead.Type] {
			continue
		}
		// A repository's flow is its own depot's alone, whoever pins the name.
		if b.p.repo != nil && (bead.Depot == nil || *bead.Depot != b.o.Depot) {
			continue
		}
		name := store.PinnedFlow(&bead)
		if name == "" && bead.Depot != nil {
			if name = pointer(*bead.Depot, bead.Type); name == "" {
				name = pointer(*bead.Depot, "")
			}
		}
		if f, ok := want[name]; ok && !slices.Contains(f.Stages, bead.Stage) {
			lost[name] = append(lost[name], fmt.Sprintf("%s (%s)", bead.ID, bead.Stage))
		}
	}
	for _, name := range slices.Sorted(maps.Keys(lost)) {
		b.plan.Refused = append(b.plan.Refused, fmt.Sprintf("flow %s lacks the stage of open beads that would follow it: %s; advance them to a stage the flow has, or pin them to the flow they follow now (yardr bead update <id> --meta flow=<name>)",
			name, strings.Join(lost[name], ", ")))
	}
	return nil
}

func (b *planner) routes(flows []Flow) error {
	if b.p.repo != nil {
		return nil // its roles are worked by seats, and by the record's bindings
	}
	have, err := b.st.Routes(b.ctx)
	if err != nil {
		return err
	}
	store.SortRoutes(have)
	settings, err := b.st.Settings(b.ctx)
	if err != nil {
		return err
	}
	operator := settings[store.OperatorSetting]
	listed, err := b.st.Groups(b.ctx)
	if err != nil {
		return err
	}
	byName := make(map[string]store.Group, len(listed))
	for _, g := range listed {
		byName[g.Name] = g
	}
	// winner is what this depot's effective routes do with a plain bead
	// of the stage (and the flow's type): no labels, the default bead
	// priority, the operator's beads, as the flow view's probe bead is.
	// It is the planner's one question for a stage (design yardr-w6mh
	// section 3.8), asked through MatchRoute, which resolves inside
	// EffectiveRoutes, so the plan, the dispatcher and every view agree.
	winner := func(f Flow, s Stage) *store.Route {
		depot := b.o.Depot
		return store.MatchRoute(have, store.Bead{Stage: s.Name, Type: f.Type, Depot: &depot, Priority: store.DefaultPriority}, operator, byName)
	}
	for _, f := range flows {
		for _, s := range f.Stages {
			if s.Group == "" {
				if !s.End {
					b.plan.Notes = append(b.plan.Notes, fmt.Sprintf("stage %s of flow %s names no group: the line routes it to nobody, and a bead there waits for a hand", s.Name, f.Name))
				}
				// A pack import may never remove a yard default: a stage
				// the pack routes to nobody that a default works can only
				// be cleared by a hand removing that default, so the plan
				// stops and says so instead of writing over it.
				if !s.End {
					if w := winner(f, s); w != nil && w.Depot == nil {
						b.plan.Refused = append(b.plan.Refused, fmt.Sprintf("stage %s of flow %s: the line routes it to nobody, but yard default %s works it to %s; an import may not remove a yard default: remove it by hand (yardr route rm %s), or give the stage a group in the line", s.Name, f.Name, w.ID, w.GroupList(), w.ID))
						continue
					}
				}
				// A stage the line routes to nobody leaves any existing route
				// of the depot standing and reports it as differs.
				var old []store.Route
				for _, r := range have {
					if r.Stage == s.Name && r.Depot != nil && *r.Depot == b.o.Depot && packRouteScope(r, operator) && deref(r.Type) == f.Type {
						old = append(old, r)
					}
				}
				if len(old) > 0 {
					name := "depot " + b.o.Depot + " stage " + s.Name
					if f.Type != "" {
						name += " type " + f.Type
					}
					changes := []Diff{{"group", old[0].Group, "(no route)"}}
					if len(old) > 1 {
						changes = append(changes, Diff{"routes", fmt.Sprintf("%d for this stage", len(old)), "0"})
					}
					obj := Object{Kind: "route", Name: name + " -> (no route)", Action: Differs, Changes: changes,
						Route: &RouteOp{Stage: s.Name, Depot: b.o.Depot, Type: f.Type}}
					setChangesDiff(&obj)
					b.add(obj)
				}
				continue
			}
			g := b.p.Groups[slices.IndexFunc(b.p.Groups, func(g Group) bool { return g.Name == s.Group })]
			op := &RouteOp{Stage: s.Name, Depot: b.o.Depot, Type: f.Type, Group: b.plan.Groups[g.Name]}
			// A stage a script or people work takes every originator's
			// beads, since none burns a local subscription; an agent stage
			// takes the operator's alone, and each person's route is added
			// by hand.
			if g.People || g.Run != "" {
				op.Originator = store.OriginatorAny
			}
			w := winner(f, s)
			// A winner with a condition or further groups is left to its
			// chain: a pack names one group for a stage and cannot say a
			// condition, so it writes no route over it, of either scope.
			if w != nil && w.Quotaed() {
				scope := "own route"
				if w.Depot == nil {
					scope = "yard default"
				}
				b.plan.Notes = append(b.plan.Notes, fmt.Sprintf("stage %s of flow %s: worked by %s %s to %s, which has a condition or further groups a line cannot say; no route written", s.Name, f.Name, scope, w.ID, w.GroupList()))
				continue
			}
			// A plain yard default that already works the stage for the
			// group the pack binds leaves the stage to it: no own route
			// is written, so a fresh depot inherits the default and a
			// re-apply resurrects no copy the migration removed.
			if w != nil && w.Depot == nil && w.Worker() == op.Group && plainRouteForStage(*w, f.Type, operator, op.Originator) {
				b.plan.Notes = append(b.plan.Notes, fmt.Sprintf("stage %s of flow %s: worked by yard default %s to %s; no route written", s.Name, f.Name, w.ID, w.Worker()))
				continue
			}
			// A typed stage the depot's own plain route already works, or
			// will work once the plan's own plain route for the stage is
			// written, leaves the stage to it: no typed route is written,
			// so a fresh import writes one route for the stage and a
			// re-apply resurrects no copy the migration removed
			// (yardr-3jst). Only a plain route with no other key differing
			// covers.
			if f.Type != "" {
				if plain := plainOwnForTyped(have, b.o.Depot, s.Name, op.Group, operator, op.Originator); plain != nil {
					b.plan.Notes = append(b.plan.Notes, fmt.Sprintf("stage %s of flow %s: worked by own plain route %s to %s; no route written", s.Name, f.Name, plain.ID, plain.Worker()))
					continue
				}
				if plannedPlainCovers(b.plan.Objects, b.o.Depot, s.Name, op.Group, op.Originator) {
					b.plan.Notes = append(b.plan.Notes, fmt.Sprintf("stage %s of flow %s: worked by own plain route to %s; no route written", s.Name, f.Name, op.Group))
					continue
				}
			}
			// The depot's routes for the stage (and type), routes by label,
			// bead priority or an originator other than the operator aside:
			// those say something the pack does not.
			var old []store.Route
			for _, r := range have {
				if r.Stage == s.Name && r.Depot != nil && *r.Depot == b.o.Depot && packRouteScope(r, operator) && deref(r.Type) == f.Type {
					old = append(old, r)
				}
			}
			var changes []Diff
			if len(old) > 0 {
				// The first route to another group, whichever ranks first:
				// two routes of the stage that ask as much are ranked by
				// id, which says nothing of which one the pack names.
				if i := slices.IndexFunc(old, func(r store.Route) bool { return r.Group != op.Group }); i >= 0 {
					changes = append(changes, Diff{"group", old[i].Group, op.Group})
				}
				wantOriginator := plannedOriginator(op.Originator, operator)
				if i := slices.IndexFunc(old, func(r store.Route) bool { return routeOriginator(r, operator) != wantOriginator }); i >= 0 {
					changes = append(changes, Diff{"originator", originatorName(routeOriginator(old[i], operator), operator), originatorName(wantOriginator, operator)})
				}
				if len(old) > 1 {
					changes = append(changes, Diff{"routes", fmt.Sprintf("%d for this stage", len(old)), "1"})
				}
			}
			name := "depot " + b.o.Depot + " stage " + s.Name
			if f.Type != "" {
				name += " type " + f.Type
			}
			obj := Object{Kind: "route", Name: name + " -> " + op.Group, Action: kept(len(old) > 0, changes), Changes: changes, Route: op}
			setChangesDiff(&obj)
			b.add(obj)
		}
	}
	return nil
}

// packRouteScope reports whether a route's keys are ones a line can compare:
// no bead labels or priority, and the operator, any originator or no explicit
// originator. A route for another named person is left to that person.
func packRouteScope(r store.Route, operator string) bool {
	if len(r.Labels()) > 0 || r.BeadPriority != nil {
		return false
	}
	if r.Originator == nil || *r.Originator == "" || *r.Originator == store.OriginatorAny {
		return true
	}
	return *r.Originator == operator
}

// routeOriginator is the originator key a route states: an empty or absent
// name is the operator, while any is every originator.
func routeOriginator(r store.Route, operator string) string {
	if r.Originator == nil || *r.Originator == "" {
		return operator
	}
	return *r.Originator
}

// plannedOriginator resolves RouteOp's empty originator to the operator,
// matching the route the store writes for a pack's operator-only stage.
func plannedOriginator(originator, operator string) string {
	if originator == "" {
		return operator
	}
	return originator
}

// originatorName is the route key as a plan explains it.
func originatorName(originator, operator string) string {
	if originator == store.OriginatorAny {
		return "any"
	}
	if originator == operator {
		return "operator"
	}
	return originator
}

// plainRouteForStage reports whether r has no quota chain or bead filter
// and covers every originator the pack's route covers. A default may cover
// more types or, for an operator-only pack route, more originators; if it
// works the stage for the same group, the pack can leave it in place.
func plainRouteForStage(r store.Route, typ, operator, originator string) bool {
	if r.Quotaed() || len(r.Labels()) > 0 || r.BeadPriority != nil {
		return false
	}
	if r.Type != nil && *r.Type != typ {
		return false
	}
	if originator == store.OriginatorAny {
		return r.Originator != nil && *r.Originator == store.OriginatorAny
	}
	return r.Originator == nil || *r.Originator == store.OriginatorAny || *r.Originator == operator
}

// plainOwnForTyped is the depot's own plain route that already works a
// typed stage for the group the pack binds: the same stage, no type, the
// same group, and no other key differing (no labels, no bead priority, no
// chain, the same resolved originator). A plain route matches beads of
// every type, so the typed copy is redundant. Nil when no such route
// covers the stage.
func plainOwnForTyped(have []store.Route, depot, stage, group, operator, originator string) *store.Route {
	wantOriginator := operator
	if originator != "" {
		wantOriginator = originator
	}
	for i := range have {
		r := &have[i]
		if r.Depot == nil || *r.Depot != depot {
			continue
		}
		if r.Stage != stage || r.Type != nil {
			continue
		}
		if r.Quotaed() || len(r.Labels()) > 0 || r.BeadPriority != nil {
			continue
		}
		if r.Worker() != group {
			continue
		}
		gotOriginator := operator
		if r.Originator != nil {
			gotOriginator = *r.Originator
		}
		if gotOriginator != wantOriginator {
			continue
		}
		return r
	}
	return nil
}

// plannedPlainCovers reports whether the plan already carries the depot's
// own plain route for the stage to the group: the default flow's stage of
// the same name, planned before the typed flow's, with no other key
// differing. A fresh import then writes one route for the stage, and no
// typed copy.
func plannedPlainCovers(objects []Object, depot, stage, group, originator string) bool {
	for _, o := range objects {
		if o.Kind != "route" || o.Route == nil {
			continue
		}
		if o.Action != Create && o.Action != Change && o.Action != Unchanged {
			continue
		}
		r := o.Route
		if r.Depot == depot && r.Stage == stage && r.Type == "" && r.Group == group && r.Originator == originator {
			return true
		}
	}
	return false
}

func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// PaceOn is what --pace takes to clear a depot's own pace for a stage, so
// the flow's holds again; it is never kept.
const PaceOn = "on"

// numbers settles the depot's own max and pace by stage: the last import's,
// with what this one is told over them (Options.Max, Options.Pace), as the
// groups are kept. A stage is one of the flows the import applies, and a
// number told for any other is refused, since nothing would read it.
func (b *planner) numbers(flows []Flow) error {
	has := func(stage string) bool {
		return slices.ContainsFunc(flows, func(f Flow) bool {
			return slices.ContainsFunc(f.Stages, func(s Stage) bool { return s.Name == stage && !s.End })
		})
	}
	var names []string
	for _, f := range flows {
		names = append(names, f.Name)
	}
	refuse := func(flag, stage string) error {
		return fmt.Errorf("--%s %s: no stage %s that a bead is worked in, in the %s's flows %s", flag, stage, stage, b.p.Noun(), strings.Join(names, ", "))
	}
	if b.rec != nil {
		b.plan.Max, b.plan.Pace = maps.Clone(b.rec.Max), maps.Clone(b.rec.Pace)
	}
	for _, stage := range slices.Sorted(maps.Keys(b.o.Max)) {
		n := b.o.Max[stage]
		switch {
		case !has(stage):
			return refuse("max", stage)
		case n < 0:
			return fmt.Errorf("--max %s=%d: a stage takes 1 bead at once or more; 0 takes the depot's own max away", stage, n)
		case n == 0:
			delete(b.plan.Max, stage)
		default:
			if b.plan.Max == nil {
				b.plan.Max = map[string]int{}
			}
			b.plan.Max[stage] = n
		}
	}
	for _, stage := range slices.Sorted(maps.Keys(b.o.Pace)) {
		v := b.o.Pace[stage]
		switch {
		case !has(stage):
			return refuse("pace", stage)
		case v == PaceOn:
			delete(b.plan.Pace, stage)
		case v != store.PaceOff:
			return fmt.Errorf("--pace %s=%s: want %s, which waives the seat's comparisons for the depot's beads there, or %s, which takes that away", stage, v, store.PaceOff, PaceOn)
		default:
			if b.plan.Pace == nil {
				b.plan.Pace = map[string]string{}
			}
			b.plan.Pace[stage] = v
		}
	}
	// Nil, not empty, where none is left: the record stores an empty map as
	// none, and reads it back so.
	if len(b.plan.Max) == 0 {
		b.plan.Max = nil
	}
	if len(b.plan.Pace) == 0 {
		b.plan.Pace = nil
	}
	var was PackNumbers
	if b.rec != nil {
		was = PackNumbers{b.rec.Max, b.rec.Pace}
	}
	if now := (PackNumbers{b.plan.Max, b.plan.Pace}); now.String() != was.String() {
		b.plan.NumbersChange = fmt.Sprintf("depot %s's own numbers: %s (were %s)", b.o.Depot, or(now.String(), "none"), or(was.String(), "none"))
		b.plan.Notes = append(b.plan.Notes, b.plan.NumbersChange)
	}
	return nil
}

// PackNumbers are a depot's own max and pace by stage, as its import record
// keeps them.
type PackNumbers struct {
	Max  map[string]int
	Pace map[string]string
}

// String is the numbers as line show and a plan's note print them, by
// stage: "approved max 1, new pace off"; "" for none.
func (n PackNumbers) String() string {
	var parts []string
	for _, stage := range slices.Sorted(maps.Keys(n.Max)) {
		parts = append(parts, fmt.Sprintf("%s max %d", stage, n.Max[stage]))
	}
	for _, stage := range slices.Sorted(maps.Keys(n.Pace)) {
		parts = append(parts, stage+" pace "+n.Pace[stage])
	}
	return strings.Join(parts, ", ")
}
