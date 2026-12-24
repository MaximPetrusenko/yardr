// Copying a depot's repository flows into the yard store, the inside of the
// first save of a depot's flow in the yard (PutDepotFlow). A flow in a depot's
// repository is read from the tip of its base branch, so what it says changes
// on a branch and lands, and the yard writes the store's flows only: a flow
// that is changed in the yard has first to be there.
//
// The copy is one write. Every flow that governs the depot from its repository
// (the file DepotFlows lists with a path: default.flow, each type's file, and
// a named flow a pointer leads to) becomes a store flow, with its stage files
// under <home>/flows/<flow>/, and the depot, and each of those types, point at
// the copies together. Together, because a pointer in front of the repository
// is read before any file of it (resolveFlow): a depot pointed at its copy of
// default.flow alone would stop reading the type files it has not copied.
package store

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// copyFile is one stage file of a flow being written: its text, and what stands
// at its place in the home now. saved says the text is one the save gives, and
// not the repository's.
type copyFile struct {
	stage, text string
	st          *stageStand
	saved       bool
}

// copyItem is one flow a save writes into the store: a flow of the repository,
// copied, or the one the save is of.
type copyItem struct {
	df     DepotFlow
	target string // the store flow it is written as
	files  []copyFile
	// stale are the stage files of a replaced copy that the new copy has no
	// file for, as the stage names they stand under (strayHomeStageFiles), less
	// any that is the file of a stage it keeps (withoutKeptFiles): they are
	// removed, so that none of the old copy is read as the new one's.
	stale []string
	// saved says the item is the flow of the place that is saved, want the flow
	// the save gives it, nil where it keeps df's, and stands that it is a flow
	// of the store already, written where it stands with no pointer moved.
	saved, stands bool
	want          *Flow
	// prev is the stored flow the write put another over, as the store kept it.
	prev []byte
}

// flow is the flow the item leaves in the store.
func (it copyItem) flow() Flow {
	f := *it.df.Flow
	if it.want != nil {
		f = *it.want
	}
	f.Name = it.target
	return f
}

// copyPlan is what a save would write, read from the yard as it stands. was is
// the flow that governs the saved place until then, empty where none does.
type copyPlan struct {
	repo  *RepoFlows
	was   *Flow
	items []copyItem
}

// copyPlace names where a flow of typ governs in a depot: default, or
// type/<type>, the place a store pointer or a repository file has.
func copyPlace(typ string) string {
	if typ == "" {
		return "default"
	}
	return "type/" + typ
}

// copyBackCommand is the command that points depot's flow of typ back at the
// repository by clearing its pointer, as both a copy and the Line give it.
func copyBackCommand(depot, typ string) string {
	return "yardr depot source " + depot + " flow" + copyTypeFlag(typ) + " depot"
}

// pointerBackCommand is the command that points depot's flow of typ back at
// the repository's named flow, as both a copy of a pointer that led there and
// the Line give it: the pointer as it was, which clearing it does not restore.
func pointerBackCommand(depot, typ, flow string) string {
	return "yardr depot flow " + depot + copyTypeFlag(typ) + " " + flow
}

// copyTypeFlag is the --type argument that names typ in a depot flow command.
func copyTypeFlag(typ string) string {
	if typ == "" {
		return ""
	}
	return " --type " + typ
}

// governingFlows lists the flows that govern depot's beads, pins aside, as
// DepotFlows does: the depot's own first, then one per type that has a
// pointer or a file, by type, and not a type's file that a pointer of the
// depot stands in front of. It is the same walk inside the write, since
// flows.go is full: a copy is planned from the pointers the write holds.
func (w *wtx) governingFlows(repo *RepoFlows) ([]DepotFlow, error) {
	depot := repo.Depot
	var types []string
	if err := each(w.Tx, bFlowPtrs, join(depot, ""), func(_ []byte, p *FlowPointer) error {
		if p.Depot == depot && p.Type != "" {
			types = append(types, p.Type)
		}
		return nil
	}); err != nil {
		return nil, err
	}
	for _, rf := range repo.Flows {
		if rf.Type != "" {
			types = append(types, rf.Type)
		}
	}
	slices.Sort(types)
	var out []DepotFlow
	for _, t := range append([]string{""}, slices.Compact(types)...) {
		// A governing file that does not parse fails here, naming it, before
		// anything is written.
		f, src, err := resolveFlow(w.Tx, &depot, t, "", repo)
		if err != nil {
			return nil, err
		}
		if f != nil && src.Type == t {
			out = append(out, DepotFlow{Type: t, Flow: f, Source: *src})
		}
	}
	return out, nil
}

// planCopy adds to plan the copy of every flow of the repository that governs
// the depot, with save in the one of its place, or beside them where the place
// has no flow of its own. It refuses what a copy may not do: a target in use or
// a pack's, and a link where the copy would write. It writes nothing.
func (w *wtx) planCopy(plan *copyPlan, governing []DepotFlow, save flowSave) error {
	from := slices.DeleteFunc(slices.Clone(governing), func(df DepotFlow) bool { return df.Source.InStore() })
	if !slices.ContainsFunc(from, func(df DepotFlow) bool { return df.Type == save.typ }) {
		from = append(from, DepotFlow{Type: save.typ, Flow: &Flow{}})
	}
	for _, df := range from {
		it, err := w.planCopyItem(plan.repo, df, save)
		if err != nil {
			return err
		}
		if i := slices.IndexFunc(plan.items, func(o copyItem) bool { return o.target == it.target }); i >= 0 {
			return fmt.Errorf("the flows of %s and %s of depot %s would both be copied to the store flow %s: one name cannot hold two flows",
				copyPlace(plan.items[i].df.Type), copyPlace(df.Type), plan.repo.Depot, it.target)
		}
		plan.items = append(plan.items, it)
	}
	return nil
}

// planCopyItem plans the copy of the repository flow df, with the flow and the
// texts of save where it is of df's place. Its target is
// <depot>.default or <depot>.<type>, and with ".local" after it where a flow
// of the repository has that name: a store flow is looked up before the
// repository's (resolveFlow), so a copy under the repository flow's own name
// would stand in front of that flow wherever a pointer or a pin names it, and
// the command that points back at it would lead to the copy.
func (w *wtx) planCopyItem(repo *RepoFlows, df DepotFlow, save flowSave) (copyItem, error) {
	depot := repo.Depot
	it := copyItem{df: df, target: depot + "." + or(df.Type, "default"), saved: df.Type == save.typ}
	if repo.find(it.target, "") != nil {
		it.target += ".local"
	}
	switch {
	case !validFlowName.MatchString(it.target):
		return it, fmt.Errorf("the flow of %s of depot %s would be copied to %q, which is no name of a flow: use letters, digits, '.', '_' or '-'", copyPlace(df.Type), depot, it.target)
	case repo.find(it.target, "") != nil:
		return it, fmt.Errorf("the flow of %s of depot %s would be copied to %s, which the repository has a flow of too: a copy of that name would stand in front of it", copyPlace(df.Type), depot, it.target)
	}
	if it.saved {
		it.want = save.flow
	}
	keep := map[string]bool{}
	for _, stage := range it.flow().Stages {
		// Read now, so that a link or a file in the way refuses the copy
		// before it has written anything.
		st, err := standStage(w.home, it.target, stage)
		if err != nil {
			return it, err
		}
		f, read := copyFile{stage: stage, st: st}, stageStand{path: st.path, digest: stageNone}
		if sf := repo.StageFile(df.Flow.Name, stage); sf != nil {
			f.text, read.path, read.digest = sf.Text, sf.Path, stageDigest([]byte(sf.Text))
		}
		if i := slices.IndexFunc(save.files, func(s StageSave) bool { return it.saved && s.Stage == stage }); i >= 0 {
			// The person read the repository's text, whatever a leftover holds.
			if err := read.held(save.files[i].Read); err != nil {
				return it, err
			}
			f.text, f.saved = save.files[i].Text, true
		}
		if f.text != "" {
			it.files = append(it.files, f)
			keep[stage] = true
		}
	}
	dir, stands, err := w.homeFlowDir(it.target)
	if err != nil {
		return it, err
	}
	if err := w.copyTargetFree(it.target); err != nil {
		return it, err
	}
	if stands {
		if it.stale, err = strayHomeStageFiles(dir, "", keep); err != nil {
			return it, fmt.Errorf("flow %s: %w", it.target, err)
		}
		if it.stale, err = withoutKeptFiles(dir, it.stale, it.files); err != nil {
			return it, fmt.Errorf("flow %s: %w", it.target, err)
		}
	}
	return it, nil
}

// copyTargetFree holds a copy target to being unused: followed by no pointer or
// open bead's pin, which the save would write over a flow of, or make a broken
// one resolve, and managed by no pack.
func (w *wtx) copyTargetFree(target string) error {
	users, err := flowUsers(w.Tx, target)
	if err != nil {
		return err
	} else if len(users) > 0 {
		return fmt.Errorf("the save needs the name %s for a flow of the store, and it is in use by %s, so nothing is saved; point them at another flow first", target, strings.Join(users, ", "))
	}
	pack, depot, err := w.flowPackManaged(target)
	if err != nil || pack == "" {
		return err
	}
	into := "the yard"
	if depot != "" {
		into = "depot " + depot
	}
	return fmt.Errorf("the save needs the name %s for a flow of the store, and it is line %s's, imported into %s, so nothing is saved", target, pack, into)
}

// homeFlowDir is where the stage files of the store flow named flow stand in
// the home as the disk has the home, and whether that directory stands. The
// walk to it follows no symbolic link, and one in the way is refused.
func (w *wtx) homeFlowDir(flow string) (dir string, stands bool, err error) {
	_, real, err := homeDirsAt(w.home, "flow "+flow)
	if err != nil {
		return "", false, err
	}
	dir = HomeStageDir(real, flow)
	if stands, err = stageDirs(FlowsDir(real), dir, false); err != nil {
		return "", false, fmt.Errorf("flow %s: %w", flow, err)
	}
	return dir, stands, nil
}

// strayHomeStageFiles lists, as the stage names they stand under (the path
// from the flow's directory without .md; rel is dir's place in it), the
// markdown files under dir that are the stage file of no stage of keep: what is
// left of an earlier copy once the new one is written. A link met on the way is
// refused, not followed and not removed: the yard removes a stage file only
// where a plain file stands. So is a markdown file whose name no stage can have
// (stageRel): the text of a file the copy removes is kept first, which
// standStage reads under a stage's name alone, and a file whose text cannot be
// kept is not removed, so the copy stops here, before it has written anything.
func strayHomeStageFiles(dir, rel string, keep map[string]bool) ([]string, error) {
	ents, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range ents {
		p, name := filepath.Join(dir, e.Name()), path.Join(rel, e.Name())
		switch {
		case e.Type()&fs.ModeSymlink != 0:
			return nil, fmt.Errorf("%s is a symbolic link: the yard removes a stage file only where a plain file stands", p)
		case e.IsDir():
			sub, err := strayHomeStageFiles(p, name, keep)
			if err != nil {
				return nil, err
			}
			out = append(out, sub...)
		case e.Type().IsRegular() && filepath.Ext(e.Name()) == ".md" && !keep[strings.TrimSuffix(name, ".md")]:
			stage := strings.TrimSuffix(name, ".md")
			if _, err := stageRel(stage); err != nil {
				return nil, fmt.Errorf("%s has a name no stage can have (each slash-separated part starts with a letter or digit and holds only letters, digits, '.', '_' and '-'), so the yard cannot keep its text before the copy removes it with the files of the copy it replaces: move it out of the flow's directory, or rename it, then save again", p)
			}
			out = append(out, stage)
		}
	}
	return out, nil
}

// withoutKeptFiles drops from stale, the stage names strayHomeStageFiles listed
// under dir, each whose file is the file of one of the stages the copy keeps
// (files). A file system that folds case in file names answers the path of a
// kept stage with an entry of the earlier copy that differs from it only in case
// (Review.md for review): the write puts the new text in that entry, which keeps
// the name it has, so removing it as stale would remove the file just written.
// The files are compared, not their names, so that where the file system does
// not fold, and the two are two files, the earlier one stays stale.
func withoutKeptFiles(dir string, stale []string, files []copyFile) ([]string, error) {
	var kept []fs.FileInfo
	for _, f := range files {
		info, err := os.Stat(f.st.disk)
		if errors.Is(err, fs.ErrNotExist) {
			continue // no file stands at the stage's path yet, so no stale file is it
		} else if err != nil {
			return nil, err
		}
		kept = append(kept, info)
	}
	var out []string
	for _, stage := range stale {
		info, err := os.Stat(filepath.Join(dir, filepath.FromSlash(stage)+".md"))
		if err != nil {
			return nil, err
		}
		if !slices.ContainsFunc(kept, func(k fs.FileInfo) bool { return os.SameFile(info, k) }) {
			out = append(out, stage)
		}
	}
	return out, nil
}

// copyKey is what a save of depot's flow leaves in w.stageWrote, the note that
// outlives a transaction attempt of Store.write (a stage file's write keeps its
// own there): bbolt.Batch may run the write again after rolling its transaction
// back, and the files the first attempt wrote stay on disk.
func copyKey(depot string) string { return "flows " + depot }

// copyRetried says that an attempt of this save came before and went as far as
// its files.
func (w *wtx) copyRetried(depot string) bool {
	return w.stageWrote != nil && w.stageWrote.key == copyKey(depot)
}

// copyRepoFlowsPlan makes a planned save, as actor, whom the caller's pane has
// been resolved to: the flows and every pointer written, the operator's gate
// asked of each as it is (packPutFlow), before a bead is looked at, since the
// first pointer alone would hand a type's beads to the depot's flow (strayBeads
// skips a type only once its own pointer stands), then the files, which only a
// write that has passed all of that reaches. A retry finds the first attempt's
// files identical and leaves them, and records what they replaced from what its
// first attempt noted (stageWriteState.copyPrev).
func (w *wtx) copyRepoFlowsPlan(ctx context.Context, plan *copyPlan, actor string) error {
	depot := plan.repo.Depot
	for i := range plan.items {
		it := &plan.items[i]
		if it.stands && it.want == nil {
			continue // the texts alone: the flow stays as it is
		}
		f := it.flow()
		if raw, err := json.Marshal(f); err != nil {
			return err
		} else if was := w.Bucket(bFlows).Get([]byte(it.target)); !bytes.Equal(was, raw) {
			it.prev = bytes.Clone(was) // nil where none stood
		}
		if err := w.packPutFlow(ctx, f, actor); err != nil {
			return err
		}
		data := map[string]any{"flow": it.target}
		if it.prev != nil {
			data["prev_digest"] = stageDigest(it.prev)
		}
		if err := w.event("", "flow_set", actor, data); err != nil {
			return err
		}
		if !it.stands {
			if err := w.packDepotPointer(ctx, depot, it.df.Type, it.target, actor); err != nil {
				return err
			}
			p := FlowPointer{Depot: depot, Type: it.df.Type, Flow: it.target}
			// What is copied here is a flow of the repository (planCopy), so one
			// a pointer answered for is a named flow the pointer led to.
			if it.df.Source.Kind == "store" {
				p.From = it.df.Flow.Name
			}
			if err := w.setPointer(p, actor); err != nil {
				return err
			}
		}
		if it.want != nil {
			if err := w.dropOwnNumbers(depot, it.target, plan.was, it.want); err != nil {
				return err
			}
		}
	}
	for _, it := range plan.items {
		if it.stands && it.want == nil {
			continue
		}
		// With every pointer in place, each bead resolves to the flow that
		// governs it now; an error here rolls the whole save back.
		if strays, err := flowStrays(w.Tx, it.flow()); err != nil {
			return err
		} else if len(strays) > 0 {
			return fmt.Errorf("the new flow %s lacks the stage of open beads %s; advance them to a stage it has, or pin them to another flow (yardr bead update <id> --meta flow=<name>), then save again",
				it.target, strings.Join(strays, "; "))
		}
	}
	if w.stageWrote != nil {
		w.stageWrote.key = copyKey(depot)
	}
	return w.writeCopyFiles(plan, actor)
}

// writeCopyFiles keeps each flow the plan put another over (copyItem.prev) in
// the stage history, by its JSON, which yardr flow set reads back, and writes
// the stage files of every flow of the plan (copyItem.writeFiles). Then it
// records each text the save gives, and each that a file's write replaced or
// removed, as a save of a stage file does: a flow_set of the stage with the
// digest of the text that stands now (none for a file removed) and prev_digest,
// which is where the Line reads the text a stage file had before (stagePrior).
// They follow the files, since they say what the files did, and go by their
// "<flow> <stage>" names, so that a retry records what a single run does.
//
// A retry finds the files its first attempt wrote on disk already, and so
// replaces and removes nothing: what they replaced is what that attempt left in
// w.stageWrote.copyPrev. What each flow's writeFiles answers is added to it
// whether it went through or failed part way, since the files it did write stay
// on disk either way. Where w.stageWrote is nil no attempt came before, and the
// answers are all there is.
func (w *wtx) writeCopyFiles(plan *copyPlan, actor string) error {
	prev := map[string]string{}
	if w.stageWrote != nil {
		if w.stageWrote.copyPrev != nil {
			prev = w.stageWrote.copyPrev
		}
		w.stageWrote.copyPrev = prev
	}
	_, real, err := homeDirsAt(w.home, "stage history")
	if err != nil {
		return err
	}
	for _, it := range plan.items {
		if it.prev == nil {
			continue
		}
		if err := archiveStageFile(real, stageDigest(it.prev), it.prev); err != nil {
			return fmt.Errorf("flow %s: keep the flow it replaces: %w", it.target, err)
		}
	}
	now, record := map[string]string{}, map[string]bool{}
	for _, it := range plan.items {
		kept, err := it.writeFiles(w.home)
		for stage, digest := range kept {
			prev[it.target+" "+stage] = digest
		}
		if err != nil {
			return err
		}
		for _, f := range it.files {
			now[it.target+" "+f.stage] = stageDigest([]byte(f.text))
			record[it.target+" "+f.stage] = f.saved
		}
	}
	for key := range prev {
		record[key] = true
	}
	for _, key := range slices.Sorted(maps.Keys(record)) {
		if !record[key] {
			continue // the repository's text, where none stood before
		}
		flow, stage, _ := strings.Cut(key, " ")
		digest, ok := now[key]
		if !ok {
			digest = stageNone // the repository has no file of it: the copy removed it
		}
		data := map[string]any{"flow": flow, "stage": stage, "digest": digest}
		if prev[key] != "" {
			data["prev_digest"] = prev[key]
		}
		if err := w.event("", "flow_set", actor, data); err != nil {
			return err
		}
	}
	return nil
}

// writeFiles puts the item's stage files on disk, each whole or not at all
// (stageStand.write), a copy's at rw-r--r-- whatever a file of an earlier copy
// was kept at, and leaves a file that holds the text already as it is. The files of an
// earlier copy that the new one has none for are removed after, so that a
// reader never meets a gap where both have a file.
//
// The text of a file it writes over or removes is kept first, in the home's
// stage history (stageStand.keep), as the save of a stage file keeps what it
// replaces: an earlier copy that was left unused may hold a save that is in no
// repository. A file whose text cannot be kept is neither written over nor
// removed, and the copy stops there. It answers the digest of the text each
// file it wrote over or removed held, by the stage, and where it stops with an
// error those of the files it had done by then. A file that stood as none (no
// file, or one with nothing in it) leaves nothing to keep and nothing in the
// answer.
func (it copyItem) writeFiles(home string) (map[string]string, error) {
	kept := map[string]string{}
	for _, f := range it.files {
		if f.st.digest == stageDigest([]byte(f.text)) {
			continue
		}
		prev, _, err := f.st.keep([]byte(f.text))
		if err != nil {
			return kept, fmt.Errorf("stage file of %s in flow %s: keep the text it replaces: %w", f.stage, it.target, err)
		}
		if !it.stands {
			f.st.mode = 0o644
		}
		if err := f.st.write(f.text); err != nil {
			return kept, fmt.Errorf("stage file of %s in flow %s: %w", f.stage, it.target, err)
		}
		if prev != "" {
			kept[f.stage] = prev
		}
	}
	for _, stage := range it.stale {
		// Read as it stands now, a link met since the plan refused as well.
		st, err := standStage(home, it.target, stage)
		if err != nil {
			return kept, err
		}
		prev, _, err := st.keep(nil)
		if err != nil {
			return kept, fmt.Errorf("stage file of %s in flow %s: keep the text it removes: %w", stage, it.target, err)
		}
		if err := os.Remove(st.disk); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return kept, fmt.Errorf("flow %s: removing the stage file %s of the copy it replaces: %w", it.target, st.path, err)
		}
		if prev != "" {
			kept[stage] = prev
		}
	}
	return kept, nil
}
