// Saving a depot's flow in the yard. A person edits a line and saves it: the
// whole flow, the stage texts that changed and the pointer that puts them in
// force are one write, whether the depot followed its repository before or
// not (design yardr-8vn5). The save is held to one digest of what the person
// read (flowRead), and the flow it replaces is kept, since no review stands
// before it.
package store

import (
	"context"
	"fmt"
	"slices"
	"strings"

	bolt "go.etcd.io/bbolt"
)

// StageSave is the text of one stage in a save of a depot's flow.
type StageSave struct {
	Stage string `json:"stage"`
	Text  string `json:"text"`
	// Read is the digest of the text the person read, as PutStageFile takes
	// its expectDigest: "" for none held, "none" where the stage had no file.
	Read string `json:"read,omitempty"`
}

// PutDepotFlow saves the flow of depot, or with typ of its beads of that type:
// flow whole, with its roles, and the texts of files, in one write that is in
// force at once. Without flow the texts alone are saved, and with neither the
// depot goes back (goBack). A place with no flow of its own gets one, named
// <depot>.default or <depot>.<type>, and its pointer. The first save on a place
// the repository governs takes every flow the repository governs into the store
// with it (planCopy), since a pointer of the depot stands in front of all of
// its files; a save on a flow of the store writes that flow alone, for every
// depot that follows it.
//
// read is the digest the Line gave for the place (LineFlow.Digest), or "none"
// where it had no flow: a flow, a pointer or a repository file that moved since
// refuses the save, saying which, as does a stage's text that did. So does a
// flow that would strand an open bead, and a new role that nobody works.
//
// It is the operator's (ActChangeFlow) and weighty code, as a stage file's save
// is: a call without weighed is refused before anything is read, a paired
// device of the operator makes it (writeVia), and from a pane the actor is the
// pane's (paneAuthor). It answers the flow that governs the place now, as the
// Line has it.
func (s *Store) PutDepotFlow(ctx context.Context, depot, typ string, flow *Flow, read string, files []StageSave, actor string, weighed bool) (*LineFlow, error) {
	if err := weighedWriteRefusal("saving a depot's flow", weighed); err != nil {
		return nil, err
	}
	switch {
	case read == "":
		return nil, fmt.Errorf("a save of a depot's flow says what it was made from: give read, the digest the Line has for the flow, or %s where no flow governs", stageNone)
	case NotWork[typ]:
		return nil, fmt.Errorf("beads of type %s are no work, so no flow governs them", typ)
	case s.home == "":
		return nil, errNoStageHome
	}
	files = slices.Clone(files)
	for i, f := range files {
		if _, err := stageRel(f.Stage); err != nil {
			return nil, err
		} else if err := stageText(f.Text); err != nil {
			return nil, fmt.Errorf("stage %s: %w", f.Stage, err)
		} else if files[i].Read, err = stageExpect(f.Read); err != nil {
			return nil, fmt.Errorf("stage %s: %w", f.Stage, err)
		} else if slices.ContainsFunc(files[:i], func(o StageSave) bool { return o.Stage == f.Stage }) {
			return nil, fmt.Errorf("stage %s is given two texts", f.Stage)
		}
	}
	if flow != nil {
		flow = flow.clone()
		if err := flow.normalize(); err != nil {
			return nil, err
		}
	}
	// Read before the transaction: git must not run inside one.
	repo, err := s.RepoFlows(ctx, depot)
	if err != nil {
		return nil, err
	}
	err = s.writeVia(ctx, func(w *wtx) error {
		resolved, err := paneAuthor(w.Tx, callerOf(ctx), actor)
		if err != nil {
			return err
		}
		return w.putDepotFlow(ctx, repo, flowSave{typ, flow, files}, read, resolved)
	})
	if err != nil {
		return nil, err
	}
	line, err := s.Line(ctx, depot)
	if err != nil {
		return nil, fmt.Errorf("the flow of depot %s is saved, and reading it back failed: %w", depot, err)
	}
	for _, t := range []string{typ, ""} {
		if i := slices.IndexFunc(line.Flows, func(f LineFlow) bool { return f.Type == t }); i >= 0 {
			return &line.Flows[i], nil
		}
	}
	return nil, nil // the depot went back to a repository with no flow of its own
}

// flowSave is what a save gives for the place of typ.
type flowSave struct {
	typ   string
	flow  *Flow
	files []StageSave
}

// putDepotFlow is PutDepotFlow inside the write, as actor, whom the caller's
// pane has been resolved to.
func (w *wtx) putDepotFlow(ctx context.Context, repo *RepoFlows, save flowSave, read, actor string) error {
	if err := w.may(ctx, actor, ActChangeFlow, Object{Kind: KindDepot, Name: repo.Depot,
		Does: "save the flow of depot " + repo.Depot + " (propose a flow of the store on a card: R: flow set <name>)"}); err != nil {
		return err
	}
	governing, err := w.governingFlows(repo)
	if err != nil {
		return err
	}
	at := flowAt(governing, save.typ)
	now, _, err := flowRead(w.Tx, repo, at)
	if err != nil {
		return err
	} else if err := readMoved(FlowPointer{Depot: repo.Depot, Type: save.typ}, read, now); err != nil {
		return err
	}
	if save.flow == nil && len(save.files) == 0 {
		return w.goBack(repo, governing, save.typ, actor)
	}
	plan, err := w.planSave(repo, governing, at, save)
	if err != nil {
		return err
	}
	return w.copyRepoFlowsPlan(ctx, plan, actor)
}

// flowAt is the flow of governing that governs the beads of typ: the type's
// own, else the depot's, nil where neither has one.
func flowAt(governing []DepotFlow, typ string) *DepotFlow {
	for _, t := range []string{typ, ""} {
		if i := slices.IndexFunc(governing, func(df DepotFlow) bool { return df.Type == t }); i >= 0 {
			return &governing[i]
		}
	}
	return nil
}

// flowRead is what a change of df, a flow that governs repo's depot, is held
// to, and the other depots and types that follow df. The digest has three
// parts, so that a refusal can say which of them moved (readMoved): the flow by
// its name and Digest, the pointers of the depot with every one that leads to
// the flow, and the repository's flow and stage files. Those go by what they
// hold and not by their commit, since a landing that touches none of them
// changes nothing the person read. No flow at all is "none".
func flowRead(tx *bolt.Tx, repo *RepoFlows, df *DepotFlow) (read string, governs []FlowPointer, err error) {
	if df == nil {
		return stageNone, nil, nil
	}
	digest, err := df.Flow.Digest()
	if err != nil {
		return "", nil, fmt.Errorf("flow %s: %w", df.Flow.Name, err)
	}
	// A name is looked up in the store first, so a pointer to a flow of the
	// repository's name leads there only from its own depot, and only while the
	// store has none.
	follows := func(p *FlowPointer) bool {
		return p.Flow == df.Flow.Name && (df.Source.InStore() || p.Depot == repo.Depot && tx.Bucket(bFlows).Get([]byte(p.Flow)) == nil)
	}
	var pointers []FlowPointer
	err = each(tx, bFlowPtrs, "", func(_ []byte, p *FlowPointer) error {
		own := p.Depot == repo.Depot
		if own || follows(p) {
			pointers = append(pointers, *p)
		}
		if follows(p) && !(own && p.Type == df.Type) {
			// Who follows the flow, not how a pointer came about (From).
			governs = append(governs, FlowPointer{Depot: p.Depot, Type: p.Type, Flow: p.Flow})
		}
		return nil
	})
	return seen(df.Flow.Name, digest)[:32] + "-" + seen(pointers)[:32] + "-" + seen(repo.Flows, repo.StageFiles)[:32], governs, err
}

// readMoved refuses a change of place's flow that was made from read where it
// reads now otherwise, saying which part moved (flowRead).
func readMoved(place FlowPointer, read, now string) error {
	if read == now {
		return nil
	}
	was, is := strings.Split(read, "-"), strings.Split(now, "-")
	moved := []string{"the flow that governs it"}
	if len(was) == 3 && len(is) == 3 {
		moved = nil
		for i, part := range []string{"the flow", "a pointer to a flow", "a flow or stage file of the repository"} {
			if was[i] != is[i] {
				moved = append(moved, part)
			}
		}
	}
	return fmt.Errorf("the flow of %s is not as it was read: %s changed since, so nothing is saved: read the Line again", place, strings.Join(moved, " and "))
}

// planSave is what a save would write: the flow of the store that governs the
// place, where it stands, or the copy of what the repository governs (planCopy)
// with the save in it. at is the flow that governs the place now.
func (w *wtx) planSave(repo *RepoFlows, governing []DepotFlow, at *DepotFlow, save flowSave) (*copyPlan, error) {
	own := at != nil && at.Type == save.typ
	place := FlowPointer{Depot: repo.Depot, Type: save.typ}
	has := save.flow
	if has == nil && !own {
		return nil, fmt.Errorf("%s has no flow of its own for these stage texts: save them with one", place)
	} else if has == nil {
		has = at.Flow
	}
	for _, f := range save.files {
		if !slices.Contains(has.Stages, f.Stage) {
			return nil, fmt.Errorf("the flow of %s has no stage %s; stages: %s", place, f.Stage, strings.Join(has.Stages, ", "))
		}
	}
	plan := &copyPlan{repo: repo, was: &Flow{}}
	if at != nil {
		plan.was = at.Flow
	}
	if own && at.Source.InStore() {
		it := copyItem{df: *at, target: at.Flow.Name, stands: true, want: save.flow, saved: true}
		for _, f := range save.files {
			st, err := standStage(w.home, it.target, f.Stage)
			if err != nil {
				return nil, err
			}
			// The Line shows no file of a stage the flow lacks, though one may
			// have been left there: none is what the person read of it.
			read := *st
			if !slices.Contains(at.Flow.Stages, f.Stage) {
				read.digest = stageNone
			}
			// A retried write finds its first run's file (stageWriteState).
			if !w.copyRetried(repo.Depot) || st.digest != stageDigest([]byte(f.Text)) {
				if err := read.held(f.Read); err != nil {
					return nil, err
				}
			}
			it.files = append(it.files, copyFile{stage: f.Stage, text: f.Text, st: st, saved: true})
		}
		plan.items = []copyItem{it}
	} else if err := w.planCopy(plan, governing, save); err != nil {
		return nil, err
	}
	if save.flow != nil {
		i := slices.IndexFunc(plan.items, func(it copyItem) bool { return it.saved })
		if err := w.unworkedRole(repo.Depot, plan.items[i].target, plan.was, save.flow); err != nil {
			return nil, err
		}
	}
	return plan, nil
}

// roleNames are the roles f names, each after its stage, in the flow's order.
func (f *Flow) roleNames() (out [][2]string) {
	for _, s := range f.Stages {
		out = append(out, [2]string{s, f.Roles[s].Role})
		for _, e := range f.Roles[s].For {
			out = append(out, [2]string{s, e.Role})
		}
	}
	return slices.DeleteFunc(out, func(n [2]string) bool { return n[1] == "" })
}

// unworkedRole refuses a role of want that was, the flow it is saved over,
// does not name and that nobody works, since beads there would wait for nobody.
// Who works a role is what routeBy finds for it: a seat's row, the people group
// of its name, or the group an import's record binds it to; a yard with no
// seats at all goes by its routes. target is want's name in the store.
func (w *wtx) unworkedRole(depot, target string, was, want *Flow) error {
	var seats []Route
	var packs []PackImport
	if err := each(w.Tx, bRoutes, "", func(_ []byte, r *Route) error {
		if r.Role != "" {
			seats = append(seats, *r)
		}
		return nil
	}); err != nil || len(seats) == 0 {
		return err
	}
	if err := each(w.Tx, bPacks, "", func(_ []byte, p *PackImport) error { packs = append(packs, *p); return nil }); err != nil {
		return err
	}
	had := was.roleNames()
	for _, n := range want.roleNames() {
		stage, role := n[0], n[1]
		if HasSeat(seats, role) || slices.ContainsFunc(had, func(h [2]string) bool { return h[1] == role }) {
			continue
		}
		var people, bound Group
		if _, err := get(w.Tx, bGroups, role, &people); err != nil {
			return err
		}
		if rec := bindingPack(packs, depot, target, role); rec != nil {
			if _, err := get(w.Tx, bGroups, rec.Groups[role], &bound); err != nil {
				return err
			}
		}
		if people.Runner != "manual" && (bound.Name == "" || bound.Runner == "herdr") {
			return fmt.Errorf("nobody works the role %s of stage %s, so its beads would wait for nobody: it has no seat (yardr seat list), no people group has its name, and no line imported into depot %s binds it", role, stage, depot)
		}
	}
	return nil
}

// dropOwnNumbers takes away the depot's own max and pace (line apply --max,
// --pace) of each stage whose number in want is another than in was: they stand
// in front of the flow's, and the number just saved is the one that is meant.
// target is want's name in the store, by which they are read.
func (w *wtx) dropOwnNumbers(depot, target string, was, want *Flow) error {
	var recs []PackImport
	if err := each(w.Tx, bPacks, join(depot, ""), func(_ []byte, p *PackImport) error { recs = append(recs, *p); return nil }); err != nil {
		return err
	}
	rec := flowPack(recs, depot, target)
	if rec == nil {
		return nil
	}
	for _, s := range want.Stages {
		if was.Roles[s].Max != want.Roles[s].Max {
			delete(rec.Max, s)
		}
		if was.Roles[s].Pace != want.Roles[s].Pace {
			delete(rec.Pace, s)
		}
	}
	return put(w.Tx, bPacks, join(depot, rec.Pack), rec)
}

// setPointer writes p, or clears its place where it names no flow, and says so.
func (w *wtx) setPointer(p FlowPointer, actor string) error {
	key, data := join(p.Depot, p.Type), map[string]any{"depot": p.Depot, "type": p.Type}
	if p.Flow == "" {
		if err := w.Bucket(bFlowPtrs).Delete([]byte(key)); err != nil {
			return err
		}
		return w.event("", "flow_pointer_cleared", actor, data)
	}
	data["flow"] = p.Flow
	if err := put(w.Tx, bFlowPtrs, key, p); err != nil {
		return err
	}
	return w.event("", "flow_pointer_set", actor, data)
}

// goBack gives the yard's flow of a place up. With no typ, every flow of the
// store that stands in front of a file of the repository (ShadowedRepoFlow)
// gives way to it, and one that only the yard has stays; with typ, the beads of
// that type follow the depot's own flow. The flow given up stays in the store,
// unused.
func (w *wtx) goBack(repo *RepoFlows, governing []DepotFlow, typ, actor string) error {
	depot, place := repo.Depot, FlowPointer{Depot: repo.Depot, Type: typ}
	var to []FlowPointer // with no Flow, the pointer is cleared
	if typ == "" {
		for _, df := range governing {
			p, rf := FlowPointer{Depot: depot, Type: df.Type}, ShadowedRepoFlow(repo, df)
			if rf == nil {
				continue
			}
			if backByPointer(rf, df.Type) {
				// A named flow is gone back to by a pointer, which a store flow
				// of that name would take: the Line gives no way back there.
				if slices.ContainsFunc(flowNames(rf.Name), func(n string) bool { return w.Bucket(bFlows).Get([]byte(n)) != nil }) {
					continue
				}
				p.Flow = rf.Name
			}
			to = append(to, p)
		}
		if len(to) == 0 {
			return fmt.Errorf("no flow of the yard stands in front of a file of depot %s's repository, so there is nothing to go back to", depot)
		}
	} else {
		df := flowAt(governing, typ)
		if df == nil || df.Type != typ {
			return fmt.Errorf("%s has no flow of its own to give up", place)
		}
		// What the yard's flow stands in front of comes first, since it is what
		// a go back for the whole depot leads to.
		rf := ShadowedRepoFlow(repo, *df)
		if rf == nil {
			rf = repo.find("", typ)
		}
		if rf != nil {
			return fmt.Errorf("%s has a flow in the repository, %s, so it does not go back to the depot's own flow: go back for the whole depot, with no type, and it follows that file", place, rf.Path)
		} else if governing[0].Type != "" {
			return fmt.Errorf("depot %s has no flow of its own for %s to follow (yardr depot flow %s --type %s --clear leaves those beads with none)", depot, place, depot, typ)
		}
		to = []FlowPointer{place}
	}
	for _, p := range to {
		if err := w.setPointer(p, actor); err != nil {
			return err
		}
	}
	// With every pointer moved, each file has to read, and each bead resolves to
	// the flow that would govern it; an error here rolls the change back.
	now, err := w.governingFlows(repo)
	if err != nil {
		return err
	}
	var strays []string
	for _, p := range to {
		if typ == "" && !slices.ContainsFunc(now, func(df DepotFlow) bool { return df.Type == p.Type }) {
			return fmt.Errorf("the pointer of depot %s to its own flow, %s, stays, since the repository has no file for it, and it stands in front of the repository's file for type %s: put a default.flow in the repository too, or keep the yard's", depot, now[0].Flow.Name, p.Type)
		}
		more, err := strayBeads(w.Tx, depot, p.Type, true, repo, nil)
		if err != nil {
			return err
		}
		strays = append(strays, more...)
	}
	if len(strays) > 0 {
		slices.Sort(strays)
		return fmt.Errorf("%s: %s; advance them to a stage the flow has, or pin them to the flow they follow now (yardr bead update <id> --meta flow=<name>), then go back again",
			place.change(), strings.Join(slices.Compact(strays), ", "))
	}
	return nil
}
