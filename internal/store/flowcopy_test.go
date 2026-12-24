package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const (
	copyDefault = "backlog -> new\nnew -> review | backlog\nreview -> done | new\ndone terminal\n"
	copyRelease = "plan -> ship\nship -> done\ndone terminal\n"
	copyWagon   = "wait -> ride\nride -> done\ndone terminal\n"
	copyTrain   = "load -> go\ngo -> done\ndone terminal\n"
)

// writeFlowFiles writes files under the .yardr/flows of a depot's directory:
// the keys are paths there (default.flow, type/wagon.flow, default/new.md).
func writeFlowFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, text := range files {
		p := filepath.Join(dir, RepoFlowDir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// dirDepotWith registers the dir depot name, whose directory holds files as
// writeFlowFiles puts them, and answers the directory.
func (y *askYard) dirDepotWith(t *testing.T, name string, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	writeFlowFiles(t, dir, files)
	if err := y.PutDepot(y.ctx, Depot{Name: name, Kind: DepotDir, Path: dir}, "mckean"); err != nil {
		t.Fatal(err)
	}
	return dir
}

// gitDepotWith registers the git depot name, whose repository holds files on
// its base main, committed.
func (y *askYard) gitDepotWith(t *testing.T, name string, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	gitRun(t, dir, "init", "-q", "-b", "main")
	writeFlowFiles(t, dir, files)
	gitRun(t, dir, "add", "-A")
	gitRun(t, dir, "commit", "-q", "-m", "flows")
	if err := y.PutDepot(y.ctx, Depot{Name: name, Path: dir, Base: "main"}, "mckean"); err != nil {
		t.Fatal(err)
	}
	return dir
}

// flowOf is the flow name as the store has it once it is set from its text.
func flowOf(t *testing.T, name, text string) *Flow {
	t.Helper()
	f, err := ReadFlow(name, text)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// copyFlow stores the flow name from its text, as the operator.
func (y *askYard) copyFlow(t *testing.T, name, text string) {
	t.Helper()
	if _, err := y.PutFlow(y.ctx, *flowOf(t, name, text), "mckean"); err != nil {
		t.Fatal(err)
	}
}

// homeFile is the stage file of stage in the store flow flow as the disk has
// it: its text and its mode, and "" and 0 where none stands.
func (y *askYard) homeFile(t *testing.T, flow, stage string) (string, os.FileMode) {
	t.Helper()
	p := filepath.Join(y.home, "flows", flow, filepath.FromSlash(stage)+".md")
	raw, err := os.ReadFile(p)
	if errors.Is(err, fs.ErrNotExist) {
		return "", 0
	} else if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw), info.Mode().Perm()
}

// copyState is what a copy may change, as one string: the store's flows
// and pointers, the files and directories under the home's flows with what
// they hold, the texts the stage history keeps, how many flow events there are
// and what the ones that name a stage say. A refused copy leaves it as it
// found it, and a copy that ran twice leaves what one that ran once does.
func (y *askYard) copyState(t *testing.T) string {
	t.Helper()
	var b strings.Builder
	flows, err := y.ListFlows(y.ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range flows {
		fmt.Fprintf(&b, "flow %s %v %v\n", f.Name, f.Stages, f.Transitions)
	}
	ptrs, err := y.FlowPointers(y.ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range ptrs {
		fmt.Fprintf(&b, "pointer %s|%s|%s\n", p.Depot, p.Type, p.Flow)
	}
	err = filepath.WalkDir(filepath.Join(y.home, "flows"), func(p string, d fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		} else if err != nil {
			return err
		}
		rel, _ := filepath.Rel(y.home, p)
		if d.IsDir() {
			fmt.Fprintf(&b, "dir %s\n", rel)
			return nil
		}
		raw, err := os.ReadFile(p)
		fmt.Fprintf(&b, "file %s %q %v\n", rel, raw, err)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range y.historyNames(t) {
		raw, err := os.ReadFile(filepath.Join(StageHistoryDir(y.home), name))
		fmt.Fprintf(&b, "history %.8s %q %v\n", name, raw, err)
	}
	for _, kind := range []string{"flow_set", "flow_pointer_set"} {
		evs, err := y.EventsOfKind(y.ctx, kind, 200)
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&b, "%s %d\n", kind, len(evs))
		for _, e := range evs {
			fmt.Fprintf(&b, "  %v %v %.8v\n", e.Data["flow"], e.Data["type"], e.Data["prev_digest"])
		}
	}
	for _, e := range y.stageEvents(t) {
		fmt.Fprintf(&b, "stage %v %v %.8v <- %.8v\n", e.Data["flow"], e.Data["stage"], e.Data["digest"], e.Data["prev_digest"])
	}
	return b.String()
}

// stageOnTheLine is the stage file of stage in the store flow flow as the Line
// of depot carries it, nil where it says none.
func (y *askYard) stageOnTheLine(t *testing.T, depot, flow, stage string) *LineStageFile {
	t.Helper()
	l, err := y.Line(y.ctx, depot)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range l.Flows {
		for _, s := range f.Stages {
			if f.Name == flow && s.Stage == stage {
				return s.StageFile
			}
		}
	}
	t.Fatalf("the Line of %s has no stage %s of the flow %s", depot, stage, flow)
	return nil
}

// readFlow is what the Line says of the flow that governs typ in depot, to be
// given back in a save: the flow with its roles, and the digest it is held to.
// Where the depot does not read, or no flow governs, that is no flow and none.
func (y *askYard) readFlow(depot, typ string) (*Flow, string) {
	line, err := y.Line(y.ctx, depot)
	flows, flowsErr := y.DepotFlows(y.ctx, depot)
	if err != nil || flowsErr != nil {
		return nil, stageNone
	}
	for _, t := range []string{typ, ""} {
		for i, f := range line.Flows {
			if f.Type == t {
				return flows[i].Flow, f.Digest
			}
		}
	}
	return nil, stageNone
}

// saveAsRead saves the flow that governs typ in depot as it is read, so that a
// first save is a copy of the repository's flows and nothing else.
func (y *askYard) saveAsRead(ctx context.Context, depot, typ, actor string) (*LineFlow, error) {
	flow, read := y.readFlow(depot, typ)
	return y.PutDepotFlow(ctx, depot, typ, flow, read, nil, actor, true)
}

// copiedAndUnused copies the flows of depot and points the depot back at its
// repository, so that nothing follows the copy: the leftover that a later copy
// replaces. The stage files of files (by stage) are then put over it as plain
// files, as an edit or a file of an earlier copy would stand.
func (y *askYard) copiedAndUnused(t *testing.T, depot string, files map[string]string) {
	t.Helper()
	if _, err := y.saveAsRead(y.ctx, depot, "", "mckean"); err != nil {
		t.Fatal(err)
	}
	if err := y.SetFlowPointer(y.ctx, depot, "", "", "mckean"); err != nil {
		t.Fatal(err)
	}
	for stage, text := range files {
		p := filepath.Join(y.home, "flows", depot+".default", filepath.FromSlash(stage)+".md")
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// copyRefused holds the copy of depot, asked as actor, to a refusal that says
// want and to no change at all.
func (y *askYard) copyRefused(t *testing.T, depot, actor, want string) {
	t.Helper()
	before := y.copyState(t)
	if res, err := y.saveAsRead(y.ctx, depot, "", actor); err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("a first save of %s as %s = %+v, %v, want it refused with %q", depot, actor, res, err, want)
	}
	if after := y.copyState(t); after != before {
		t.Errorf("a refused copy changed the yard:\nbefore:\n%s\nafter:\n%s", before, after)
	}
}

// A git depot's default, type and stage files are copied together, with open
// beads of two types in stages only their own type's flow has: every pointer
// stands before any bead is looked at, or the default's copy alone would
// strand the wagon and the release. Each flow is the repository's, as the
// store has it, its stage files are plain files at rw-r--r--, and one with
// nothing in it or named after no stage is no copy.
func TestFirstSaveOfAGitDepotWithOpenBeads(t *testing.T) {
	t.Parallel()
	y := listYard(t)
	y.gitDepotWith(t, "web", map[string]string{
		"default.flow": copyDefault, "type/release.flow": copyRelease, "type/wagon.flow": copyWagon,
		"default/new.md": "Build it.\n", "default/review.md": "Review it.\n", "default/done.md": " \n",
		"type/release/ship.md": "Ship it.\n", "type/wagon/ride.md": "Ride it.\n", "type/wagon/stray.md": "No stage of the flow.\n",
	})
	var open []string
	for _, typ := range []string{"wagon", "release", ""} {
		b, err := y.CreateBead(y.ctx, NewBead{Title: "open " + typ, Depot: "web", Type: typ}, "mckean")
		if err != nil {
			t.Fatal(err)
		}
		open = append(open, b.ID)
	}

	res, err := y.saveAsRead(y.ctx, "web", "", "mckean")
	if err != nil {
		t.Fatal(err)
	}
	if _, read := y.readFlow("web", ""); res.Name != "web.default" || res.Type != "" || res.Source != "store" || res.Digest != read || res.DiffersFromRepo || res.Shadow == nil || res.Shadow.File != ".yardr/flows/default.flow" {
		t.Errorf("the save answers %+v, want the depot's flow as the Line has it now", res)
	}

	for name, text := range map[string]string{"web.default": copyDefault, "web.release": copyRelease, "web.wagon": copyWagon} {
		want, err := ReadFlow(name, text)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := y.GetFlow(y.ctx, name); err != nil || got.Name != name || !flowsEqual(*got, *want) {
			t.Errorf("the store has %+v, %v for %s, want the repository's flow", got, err, name)
		}
	}
	ptrs, err := y.FlowPointers(y.ctx)
	if err != nil {
		t.Fatal(err)
	}
	wantPtrs := []FlowPointer{{Depot: "web", Flow: "web.default"}, {Depot: "web", Type: "release", Flow: "web.release"}, {Depot: "web", Type: "wagon", Flow: "web.wagon"}}
	if !slices.Equal(ptrs, wantPtrs) {
		t.Errorf("the pointers are %+v, want %+v", ptrs, wantPtrs)
	}
	for flow, stages := range map[string]map[string]string{
		"web.default": {"new": "Build it.\n", "review": "Review it.\n", "done": ""},
		"web.release": {"ship": "Ship it.\n"},
		"web.wagon":   {"ride": "Ride it.\n", "stray": ""},
	} {
		for stage, text := range stages {
			mode := os.FileMode(0o644)
			if text == "" {
				mode = 0
			}
			if got, gotMode := y.homeFile(t, flow, stage); got != text || gotMode != mode {
				t.Errorf("the stage file of %s in %s holds %q at %v, want %q at %v", stage, flow, got, gotMode, text, mode)
			}
		}
	}
	// What governs now is the store's, whatever the repository says.
	flows, err := y.DepotFlows(y.ctx, "web")
	if err != nil {
		t.Fatal(err)
	}
	var governing []string
	for _, df := range flows {
		if !df.Source.InStore() || len(df.StageFiles) != 0 {
			t.Errorf("%s still governs from %+v", df.Flow.Name, df.Source)
		}
		governing = append(governing, df.Type+"="+df.Flow.Name)
	}
	if !slices.Equal(governing, []string{"=web.default", "release=web.release", "wagon=web.wagon"}) {
		t.Errorf("the flows that govern are %v", governing)
	}
	if stranded, err := y.Stranded(y.ctx, "web"); err != nil || len(stranded) != 0 {
		t.Errorf("the copy stranded %v, %v of %v", stranded, err, open)
	}
	// One flow_set and one flow_pointer_set for each flow, as the operator.
	for kind, key := range map[string]string{"flow_set": "flow", "flow_pointer_set": "flow"} {
		evs, err := y.EventsOfKind(y.ctx, kind, 50)
		if err != nil {
			t.Fatal(err)
		}
		var flows []string
		for _, e := range evs {
			if e.Actor != "mckean" {
				t.Errorf("%s was recorded by %s", kind, e.Actor)
			}
			if kind == "flow_pointer_set" && e.Data["depot"] != "web" {
				t.Errorf("%s names depot %v", kind, e.Data["depot"])
			}
			flows = append(flows, fmt.Sprint(e.Data[key]))
		}
		slices.Sort(flows)
		if !slices.Equal(flows, []string{"web.default", "web.release", "web.wagon"}) {
			t.Errorf("%s events name %v", kind, flows)
		}
	}
}

// A repository flow a pointer leads to is copied as its type's, under a name
// that leaves the repository's own flow its name: the live patterns are a
// named flow under the depot's own name (yardr's train, copied beside it as
// .local), one under a name of its own (box), and one where the depot's own
// flow is the store's already (post, with the default kept), and a depot
// whose repository has a flow named like the copy. A pin that names the
// repository's flow still reads it from there. The Line says the way back of
// each flow that stands in front of a file of the repository: of a copy it is
// the one the copy answered, of a type's flow in front of a named flow of the
// repository (the depot's own among them) the pointer back at that flow, and
// none where a store flow of that name stands in front of the file, since a
// pointer to the name would lead there.
func TestFirstSaveOfNamedRepositoryFlows(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, depot, pin string
		files            map[string]string
		stored           map[string]string
		pointers         [][3]string // depot, type, flow
		typ              string      // the place that is saved
		governing        []string
		home             map[string]string // "<flow>/<stage>" -> text
		shadows          map[string]string // flow -> the way back the Line says, of each that stands in front of a file
	}{{
		name: "a pointer to a flow named like its copy", depot: "yardr", pin: "yardr.train",
		files:     map[string]string{"default.flow": copyDefault, "yardr.train.flow": copyTrain, "default/new.md": "Build it.\n", "yardr.train/go.md": "Go.\n"},
		pointers:  [][3]string{{"yardr", "train", "yardr.train"}},
		governing: []string{"=yardr.default", "train=yardr.train.local"},
		home:      map[string]string{"yardr.default/new": "Build it.\n", "yardr.train.local/go": "Go.\n"},
		shadows: map[string]string{
			"yardr.default":     "yardr depot source yardr flow depot",
			"yardr.train.local": "yardr depot flow yardr --type train yardr.train",
		},
	}, {
		name: "a pointer to a flow of its own name", depot: "crates", typ: "box", pin: "box",
		files:     map[string]string{"box.flow": copyRelease, "box/ship.md": "Ship it.\n"},
		pointers:  [][3]string{{"crates", "box", "box"}},
		governing: []string{"box=crates.box"},
		home:      map[string]string{"crates.box/ship": "Ship it.\n"},
		shadows:   map[string]string{"crates.box": "yardr depot flow crates --type box box"},
	}, {
		name: "a depot whose own flow is the store's", depot: "mailroom", typ: "post", pin: "outbox.post",
		files:     map[string]string{"default.flow": copyDefault, "outbox.post.flow": copyWagon, "outbox.post/ride.md": "Post it.\n", "default/new.md": "Not copied.\n"},
		stored:    map[string]string{"starter.default": copyTrain},
		pointers:  [][3]string{{"mailroom", "", "starter.default"}, {"mailroom", "post", "outbox.post"}},
		governing: []string{"=starter.default", "post=mailroom.post"},
		home:      map[string]string{"mailroom.post/ride": "Post it.\n"},
		shadows: map[string]string{
			"starter.default": "yardr depot source mailroom flow depot",
			"mailroom.post":   "yardr depot flow mailroom --type post outbox.post",
		},
	}, {
		name: "a depot whose repository has a flow named like the copy", depot: "web", pin: "web.default",
		files:     map[string]string{"default.flow": copyDefault, "web.default.flow": copyRelease, "default/new.md": "Build it.\n"},
		governing: []string{"=web.default.local"},
		home:      map[string]string{"web.default.local/new": "Build it.\n"},
		shadows:   map[string]string{"web.default.local": "yardr depot source web flow depot"},
	}, {
		name: "a type whose store flow shadows the depot's own flow", depot: "web", pin: "default",
		files:     map[string]string{"default.flow": copyDefault, "default/new.md": "Build it.\n"},
		stored:    map[string]string{"default.local": copyTrain},
		pointers:  [][3]string{{"web", "train", "default.local"}},
		governing: []string{"=web.default", "train=default.local"},
		home:      map[string]string{"web.default/new": "Build it.\n"},
		shadows: map[string]string{
			"web.default":   "yardr depot source web flow depot",
			"default.local": "yardr depot flow web --type train default",
		},
	}, {
		// A pointer to its name leads to this flow again, which stands in front of
		// the repository's of that name, so no pointer goes back at the file.
		name: "a type whose store flow is named like a flow of the repository", depot: "yardr", pin: "box",
		files:     map[string]string{"default.flow": copyDefault, "yardr.train.flow": copyRelease, "box.flow": copyRelease, "default/new.md": "Build it.\n"},
		stored:    map[string]string{"yardr.train": copyTrain},
		pointers:  [][3]string{{"yardr", "train", "yardr.train"}},
		governing: []string{"=yardr.default", "train=yardr.train"},
		home:      map[string]string{"yardr.default/new": "Build it.\n"},
		shadows: map[string]string{
			"yardr.default": "yardr depot source yardr flow depot",
			"yardr.train":   "",
		},
	}, {
		// The same for the depot's own file: a flow named default is what a
		// pointer to default leads to, so none goes back at default.flow.
		name: "a type whose store flow is named like the depot's own flow", depot: "web", pin: "box",
		files:     map[string]string{"default.flow": copyDefault, "box.flow": copyRelease, "default/new.md": "Build it.\n"},
		stored:    map[string]string{"default": copyTrain},
		pointers:  [][3]string{{"web", "train", "default"}},
		governing: []string{"=web.default", "train=default"},
		home:      map[string]string{"web.default/new": "Build it.\n"},
		shadows: map[string]string{
			"web.default": "yardr depot source web flow depot",
			"default":     "",
		},
	}, {
		// A copy of its usual name, with a flow of the store named like the
		// file it stands in front of: a pointer to that name leads to the store.
		name: "a type whose copy stands beside a store flow named like the file", depot: "yardr", pin: "box",
		files:     map[string]string{"default.flow": copyDefault, "yardr.train.flow": copyRelease, "box.flow": copyRelease, "default/new.md": "Build it.\n"},
		stored:    map[string]string{"yardr.train": copyRelease, "yardr.train.local": copyTrain},
		pointers:  [][3]string{{"yardr", "train", "yardr.train.local"}},
		governing: []string{"=yardr.default", "train=yardr.train.local"},
		home:      map[string]string{"yardr.default/new": "Build it.\n"},
		shadows: map[string]string{
			"yardr.default":     "yardr depot source yardr flow depot",
			"yardr.train.local": "",
		},
	}} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			y := listYard(t)
			y.dirDepotWith(t, c.depot, c.files)
			for name, text := range c.stored {
				y.copyFlow(t, name, text)
			}
			for _, p := range c.pointers {
				if err := y.SetFlowPointer(y.ctx, p[0], p[1], p[2], "mckean"); err != nil {
					t.Fatal(err)
				}
			}
			res, err := y.saveAsRead(y.ctx, c.depot, c.typ, "mckean")
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Contains(c.governing, c.typ+"="+res.Name) {
				t.Errorf("the save answers the flow %s, want the one of %q in %v", res.Name, c.typ, c.governing)
			}
			flows, err := y.DepotFlows(y.ctx, c.depot)
			if err != nil {
				t.Fatal(err)
			}
			var governing []string
			for _, df := range flows {
				if !df.Source.InStore() {
					t.Errorf("%s still governs from %+v", df.Flow.Name, df.Source)
				}
				governing = append(governing, df.Type+"="+df.Flow.Name)
			}
			if !slices.Equal(governing, c.governing) {
				t.Errorf("the flows that govern are %v, want %v", governing, c.governing)
			}
			for place, text := range c.home {
				flow, stage, _ := strings.Cut(place, "/")
				if got, mode := y.homeFile(t, flow, stage); got != text || mode != 0o644 {
					t.Errorf("the stage file of %s in %s holds %q at %v, want %q at rw-r--r--", stage, flow, got, mode, text)
				}
			}
			line, err := y.Line(y.ctx, c.depot)
			if err != nil {
				t.Fatal(err)
			}
			back := map[string]string{}
			for _, lf := range line.Flows {
				if lf.Shadow != nil {
					back[lf.Name] = lf.Shadow.Back
				}
			}
			if !maps.Equal(back, c.shadows) {
				t.Errorf("the Line says the flows go back by %v, want %v", back, c.shadows)
			}
			// The repository's flow keeps its name, and so for whoever pins it.
			b, err := y.CreateBead(y.ctx, NewBead{Title: "pinned", Depot: c.depot, Metadata: map[string]any{"flow": c.pin}}, "mckean")
			if err != nil {
				t.Fatal(err)
			}
			if next, err := y.NextStages(y.ctx, b.ID); err != nil || next.Flow == nil || next.Flow.Name != c.pin || next.Source.InStore() || next.Source.Kind != "pin" {
				t.Errorf("a bead pinned to %s is governed by %+v from %+v, %v, want the repository's flow", c.pin, next.Flow, next.Source, err)
			}
		})
	}
}

// Going back (the command of each copy's Back) clears the pointer and leaves
// the copy, in the store and in the home, unused; copying again replaces it:
// the flow as the repository has it now, its stage files written over, and
// the files of the old copy that the new one has none for gone, a file that
// is no stage file left alone. The text of each stage file it writes over or
// removes is kept in the stage history first, a save of the old copy's that
// is in no repository among it, and recorded as the flow_set of its stage that
// the Line's prior text is read from. A copy that is followed, by a depot's
// pointer or an open bead's pin, or that a pack manages, is no leftover: the
// whole copy is refused, naming who, and nothing is written.
func TestFirstSaveAfterSwitchingBackReplacesTheEarlierCopy(t *testing.T) {
	t.Parallel()
	t.Run("keeps a stage file that differs only by case", func(t *testing.T) {
		checkFirstSaveKeepsTheStageFileItWroteOverOneThatDiffersByCase(t)
	})
	y := listYard(t)
	dir := y.dirDepotWith(t, "web", map[string]string{
		"default.flow": copyDefault, "type/wagon.flow": copyWagon,
		"default/new.md": "Build it.\n", "default/review.md": "Review it.\n", "type/wagon/ride.md": "Ride it.\n",
	})
	if _, err := y.saveAsRead(y.ctx, "web", "", "mckean"); err != nil {
		t.Fatal(err)
	}
	// Back, the depot's before the type's, as the copy says.
	back := func() {
		t.Helper()
		for _, p := range [][2]string{{"", ""}, {"wagon", ""}} {
			if err := y.SetFlowPointer(y.ctx, "web", p[0], p[1], "mckean"); err != nil {
				t.Fatal(err)
			}
		}
	}
	back()
	if _, err := y.GetFlow(y.ctx, "web.default"); err != nil {
		t.Errorf("going back removed the copy: %v", err)
	}
	// An edit of a stage of the earlier copy: the text now standing is in no
	// repository.
	const edited = "Build it my way.\n"
	if _, err := y.PutStageFile(y.ctx, "web.default", "new", edited, "", "mckean", true); err != nil {
		t.Fatal(err)
	}
	// What the earlier copy holds beside the repository's files, and the
	// repository since: another stage, new text, a stage file gone.
	home := filepath.Join(y.home, "flows", "web.default")
	for name, text := range map[string]string{"stale.md": "Old.\n", "qa/old.md": "Old qa.\n", "notes.txt": "Mine.\n"} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(home, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(home, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	writeFlowFiles(t, dir, map[string]string{
		"default.flow":   "backlog -> new\nnew -> review | backlog\nreview -> qa | new\nqa -> done\ndone terminal\n",
		"default/new.md": "Build it again.\n", "default/qa.md": "Check it.\n",
	})
	if err := os.Remove(filepath.Join(dir, RepoFlowDir, "default", "review.md")); err != nil {
		t.Fatal(err)
	}

	// Made through a device: what it writes is marked with it, the events of the
	// stage files it replaces and removes among them.
	replaced, err := json.Marshal(flowOf(t, "web.default", copyDefault))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := y.saveAsRead(WithVia(y.ctx, "mckean", "phone via edge"), "web", "", "mckean"); err != nil {
		t.Fatal(err)
	}
	if f, err := y.GetFlow(y.ctx, "web.default"); err != nil || !slices.Contains(f.Stages, "qa") {
		t.Errorf("web.default is %+v, %v, want the repository's flow as it is now", f, err)
	}
	for stage, text := range map[string]string{"new": "Build it again.\n", "qa": "Check it.\n", "review": "", "stale": "", "qa/old": ""} {
		if got, mode := y.homeFile(t, "web.default", stage); got != text || (text != "" && mode != 0o644) {
			t.Errorf("the stage file of %s in web.default holds %q at %v, want %q", stage, got, mode, text)
		}
	}
	if raw, err := os.ReadFile(filepath.Join(home, "notes.txt")); err != nil || string(raw) != "Mine.\n" {
		t.Errorf("notes.txt, no stage file, holds %q, %v: the copy left it alone", raw, err)
	}

	// Every text the copy wrote over or removed is kept, and the flow with them: the edit above, the
	// stage the repository has no file for now and the two files the copy took
	// away, with the text the edit replaced, and no other (the files that held
	// what the repository says were left, and kept nothing).
	y.historyIs(t, edited)
	y.historyHolds(t, "Build it.\n", edited, "Review it.\n", "Old.\n", "Old qa.\n", string(replaced))
	// Each is recorded as the flow_set of its stage, in the order of the names:
	// the digest that stands now, none for the files taken away, and the one
	// replaced.
	if want := []string{
		"new " + sha8(edited) + " <- " + sha8("Build it.\n"),
		"new " + sha8("Build it again.\n") + " <- " + sha8(edited),
		"qa/old none <- " + sha8("Old qa.\n"),
		"review none <- " + sha8("Review it.\n"),
		"stale none <- " + sha8("Old.\n"),
	}; !slices.Equal(y.stageWrites(t), want) {
		t.Errorf("the writes recorded\n%q\nwant\n%q", y.stageWrites(t), want)
	}
	for i, e := range y.stageEvents(t) {
		want := "phone via edge" // the first is the save above, which no device made
		if i == 0 {
			want = ""
		}
		if got := Via(e); got != want {
			t.Errorf("the flow_set of the stage %v is marked via %q, want %q", e.Data["stage"], got, want)
		}
	}
	// So the Line's prior text of the stage is the edit the copy replaced, which
	// one more save puts back, and not the text from before it.
	if sf := y.stageOnTheLine(t, "web", "web.default", "new"); sf == nil || sf.Text != "Build it again.\n" || sf.PriorDigest != sha256Hex(edited) || sf.PriorText != edited {
		t.Errorf("the Line carries the stage file of new as %+v, want the copy's text and the edit as its prior text", sf)
	}
	if sf := y.stageOnTheLine(t, "web", "web.default", "review"); sf != nil {
		t.Errorf("the Line carries %+v for the stage the copy has no file for", sf)
	}

	// In use: the whole copy is refused while any of its flows is, and the
	// flows that were free are not written either (copyRefused).
	back()
	y.dirDepotWith(t, "other", nil)
	if err := y.SetFlowPointer(y.ctx, "other", "", "web.wagon", "mckean"); err != nil {
		t.Fatal(err)
	}
	y.copyRefused(t, "web", "mckean", "the save needs the name web.wagon for a flow of the store, and it is in use by depot other, so nothing is saved")
	if err := y.SetFlowPointer(y.ctx, "other", "", "", "mckean"); err != nil {
		t.Fatal(err)
	}
	pinned, err := y.CreateBead(y.ctx, NewBead{Title: "pinned", Depot: "other", Metadata: map[string]any{"flow": "web.default"}}, "mckean")
	if err != nil {
		t.Fatal(err)
	}
	y.copyRefused(t, "web", "mckean", "the name web.default for a flow of the store, and it is in use by bead "+pinned.ID)
	// A closed bead follows nothing.
	if _, err := y.CloseBead(y.ctx, pinned.ID, "done", Expect{}, "mckean"); err != nil {
		t.Fatal(err)
	}
	if _, err := y.saveAsRead(y.ctx, "web", "", "mckean"); err != nil {
		t.Fatalf("the copy over a copy a closed bead pinned: %v", err)
	}
	back()
	// A pack's flow is the pack's, not a leftover.
	if _, err := y.RecordPack(y.ctx, PackImport{Pack: "starter", Depot: "web", Objects: []PackObject{{Kind: "flow", Name: "web.default"}}}, true, "mckean"); err != nil {
		t.Fatal(err)
	}
	y.copyRefused(t, "web", "mckean", "the name web.default for a flow of the store, and it is line starter's, imported into depot web")
}

// foldsCase says whether the file system of dir takes Probe and probe for one
// file, as an APFS volume does unless it was made case-sensitive.
func foldsCase(t *testing.T, dir string) bool {
	t.Helper()
	p := filepath.Join(dir, "Probe")
	if err := os.WriteFile(p, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	defer os.Remove(p)
	_, err := os.Stat(filepath.Join(dir, "probe"))
	switch {
	case err == nil:
		return true
	case errors.Is(err, fs.ErrNotExist):
		return false
	default:
		t.Fatal(err)
		return false
	}
}

// A stage file of the earlier copy that differs from the new copy's only in the
// case of its name is the new copy's file where the file system folds case in
// file names: the write puts the new text in the entry that stands, under the
// name it has, so that entry is not a file the new copy has none for, and the
// copy neither removes it nor keeps and records a removal of the text it just
// wrote. Where the file system does not fold, the two are two files, and the
// earlier one is removed with the rest of its copy. The test probes the
// directory it runs in and holds the branch that file system takes, so that
// neither is skipped.
func checkFirstSaveKeepsTheStageFileItWroteOverOneThatDiffersByCase(t *testing.T) {
	t.Parallel()
	y := listYard(t)
	folds := foldsCase(t, y.home)
	const before, after = "Review it.\n", "Review it again.\n"
	earlier := strings.ReplaceAll(copyDefault, "review", "Review")
	flow, err := json.Marshal(flowOf(t, "web.default", earlier))
	if err != nil {
		t.Fatal(err)
	}
	dir := y.dirDepotWith(t, "web", map[string]string{
		"default.flow":      earlier,
		"default/Review.md": before,
	})
	y.copiedAndUnused(t, "web", nil)
	// The repository since: the stage is review, with a file of its own text.
	if err := os.Remove(filepath.Join(dir, RepoFlowDir, "default", "Review.md")); err != nil {
		t.Fatal(err)
	}
	writeFlowFiles(t, dir, map[string]string{"default.flow": copyDefault, "default/review.md": after})

	if _, err := y.saveAsRead(y.ctx, "web", "", "mckean"); err != nil {
		t.Fatal(err)
	}

	var names []string
	ents, err := os.ReadDir(filepath.Join(y.home, "flows", "web.default"))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range ents {
		names = append(names, e.Name())
	}
	if folds {
		// One file stands for the stage, under whichever spelling the earlier copy gave it.
		if len(names) != 1 || !strings.EqualFold(names[0], "review.md") {
			t.Errorf("the flow's directory holds %v, want one file for the stage", names)
		}
	} else if !slices.Equal(names, []string{"review.md"}) {
		t.Errorf("the flow's directory holds %v, want review.md alone: Review.md is the earlier copy's, which the new one has no file for", names)
	}
	if got, mode := y.homeFile(t, "web.default", "review"); got != after || mode != 0o644 {
		t.Errorf("the stage file of review holds %q at %v, want %q at rw-r--r--", got, mode, after)
	}
	if sf := y.stageOnTheLine(t, "web", "web.default", "review"); sf == nil || sf.Text != after {
		t.Errorf("the Line carries the stage file of review as %+v, want the new text", sf)
	}

	// What the copy kept and recorded is what it replaced or removed of the
	// earlier copy, its flow with it, and never the text it wrote.
	y.historyHolds(t, before, string(flow))
	want := "Review none <- " + sha8(before)
	if folds {
		want = "review " + sha8(after) + " <- " + sha8(before)
	}
	if got := y.stageWrites(t); !slices.Equal(got, []string{want}) {
		t.Errorf("the writes recorded\n%q\nwant\n%q", got, []string{want})
	}
}

// What a copy may not do it refuses before it has changed anything, in the
// store or on disk: a depot that is none or has nothing to copy, a governing
// file that does not parse (one a depot's pointer stands in front of is read
// by nobody, and neither is it copied), two files to one name, a link or a
// file where the copy would write or remove, a file it would remove whose text
// the yard cannot keep for its name, and a text it cannot keep of a file it
// would write over or remove.
func TestFirstSaveRefusals(t *testing.T) {
	t.Parallel()
	flows := map[string]string{"default.flow": copyDefault, "default/new.md": "Build it.\n"}
	with := func(more map[string]string) map[string]string {
		out := map[string]string{}
		for k, v := range flows {
			out[k] = v
		}
		for k, v := range more {
			out[k] = v
		}
		return out
	}
	elsewhere := func(t *testing.T) string { return t.TempDir() }
	for _, c := range []struct {
		name  string
		depot string
		files map[string]string
		setup func(t *testing.T, y *askYard)
		want  string
	}{
		{name: "a depot that is none", depot: "ghost", want: "depot ghost: not found"},
		{name: "nothing to go back to", depot: "web", want: "no flow of the yard stands in front of a file of depot web's repository, so there is nothing to go back to"},
		{name: "a governing type file that does not parse", depot: "web", files: with(map[string]string{"type/wagon.flow": "wait => ride\n"}),
			want: ".yardr/flows/type/wagon.flow: "},
		{name: "two files to one name", depot: "web", files: with(map[string]string{"type/default.flow": copyWagon}),
			want: "the flows of default and type/default of depot web would both be copied to the store flow web.default"},
		{name: "a link where the flow's directory goes", depot: "web", files: flows, setup: func(t *testing.T, y *askYard) {
			if err := os.MkdirAll(filepath.Join(y.home, "flows"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(elsewhere(t), filepath.Join(y.home, "flows", "web.default")); err != nil {
				t.Fatal(err)
			}
		}, want: "is a symbolic link"},
		{name: "a link where the flows directory goes", depot: "web", files: flows, setup: func(t *testing.T, y *askYard) {
			if err := os.Symlink(elsewhere(t), filepath.Join(y.home, "flows")); err != nil {
				t.Fatal(err)
			}
		}, want: "is a symbolic link"},
		{name: "a link where a stage file goes", depot: "web", files: flows, setup: func(t *testing.T, y *askYard) {
			other := filepath.Join(elsewhere(t), "other.md")
			if err := os.WriteFile(other, []byte("Not here.\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(filepath.Join(y.home, "flows", "web.default"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(other, filepath.Join(y.home, "flows", "web.default", "new.md")); err != nil {
				t.Fatal(err)
			}
		}, want: "is a symbolic link"},
		{name: "a link among the files of the copy it replaces", depot: "web", files: flows, setup: func(t *testing.T, y *askYard) {
			if err := os.MkdirAll(filepath.Join(y.home, "flows", "web.default"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(elsewhere(t), filepath.Join(y.home, "flows", "web.default", "old.md")); err != nil {
				t.Fatal(err)
			}
			// A file the copy would write over, and so would keep the text of, if
			// it went as far: the refusal comes before either (copyRefused sees
			// the file and the stage history as they were).
			if err := os.WriteFile(filepath.Join(y.home, "flows", "web.default", "new.md"), []byte("Edited.\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}, want: "web.default/old.md is a symbolic link: the yard removes a stage file only where a plain file stands"},
		{name: "a markdown file of the copy it replaces that no stage can be named after", depot: "web", files: flows, setup: func(t *testing.T, y *askYard) {
			// The copy would remove it with the rest of the leftover, and the yard
			// keeps the text of a stage file under a stage's name alone: so it is
			// refused, before it keeps or writes over the edited file beside it
			// (copyRefused sees the file and the stage history as they were).
			y.copiedAndUnused(t, "web", map[string]string{"new": "Edited.\n", "my notes": "Mine.\n"})
		}, want: "web.default/my notes.md has a name no stage can have"},
		{name: "a text it cannot keep of a file it would write over", depot: "web", files: flows, setup: func(t *testing.T, y *askYard) {
			y.copiedAndUnused(t, "web", map[string]string{"new": "Edited.\n"})
			// What the digest of the text names holds other text, as a kept text
			// that was changed since would.
			writeHistory(t, StageHistoryDir(y.home), sha256Hex("Edited.\n"), "Else.\n")
		}, want: "stage file of new in flow web.default: keep the text it replaces: "},
		{name: "a text it cannot keep of a file it would remove", depot: "web", files: flows, setup: func(t *testing.T, y *askYard) {
			y.copiedAndUnused(t, "web", map[string]string{"old": "Old.\n"})
			writeHistory(t, StageHistoryDir(y.home), sha256Hex("Old.\n"), "Else.\n")
		}, want: "stage file of old in flow web.default: keep the text it removes: "},
		{name: "a file where the flows directory goes", depot: "web", files: flows, setup: func(t *testing.T, y *askYard) {
			if err := os.WriteFile(filepath.Join(y.home, "flows"), []byte("a file\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}, want: "is not a directory"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			y := listYard(t)
			if c.depot != "ghost" {
				y.dirDepotWith(t, c.depot, c.files)
			}
			if c.setup != nil {
				c.setup(t, y)
			}
			y.copyRefused(t, c.depot, "mckean", c.want)
		})
	}
	t.Run("a copy would make a broken open pin resolve", func(t *testing.T) {
		t.Parallel()
		y := listYard(t)
		y.dirDepotWith(t, "web", flows)
		y.copyFlow(t, "web.default", copyDefault)
		pinned, err := y.CreateBead(y.ctx, NewBead{Title: "broken pin", Metadata: map[string]any{"flow": "web.default"}}, "mckean")
		if err != nil {
			t.Fatal(err)
		}
		if err := y.write(func(w *wtx) error { return w.Bucket(bFlows).Delete([]byte("web.default")) }); err != nil {
			t.Fatal(err)
		}
		want := "the name web.default for a flow of the store, and it is in use by bead " + pinned.ID
		y.copyRefused(t, "web", "mckean", want)
	})
}

// An open bead the copy would leave in a stage its flow lacks refuses the
// whole copy, naming the bead, as pointing the depot at that flow would: here
// the repository dropped the stage a bead is in, and what the copy says of the
// flow is what the repository says now. Nothing is written until the bead has
// moved to a stage the flow has.
func TestFirstSaveRefusesToStrandAnOpenBead(t *testing.T) {
	t.Parallel()
	y := listYard(t)
	dir := y.dirDepotWith(t, "web", map[string]string{"default.flow": copyDefault, "default/new.md": "Build it.\n"})
	b, err := y.CreateBead(y.ctx, NewBead{Title: "in review", Depot: "web", Stage: "review"}, "mckean")
	if err != nil {
		t.Fatal(err)
	}
	writeFlowFiles(t, dir, map[string]string{"default.flow": "backlog -> new\nnew -> done\ndone terminal\n"})
	y.copyRefused(t, "web", "mckean", "the new flow web.default lacks the stage of open beads in depot web: "+b.ID+" (review); advance them to a stage it has")
	if _, err := y.Advance(y.ctx, b.ID, "backlog", Expect{}, "mckean"); err != nil {
		t.Fatal(err)
	}
	if _, err := y.saveAsRead(y.ctx, "web", "", "mckean"); err != nil {
		t.Errorf("the copy once the bead has moved: %v", err)
	}
}

// Copying a depot's flows is the operator's, as a flow's stages are: a crew
// member or a user is refused, and nothing is written. It is weighty code, as
// its card is, so a call that does not say its person saw that is refused
// before the depot is looked at, and what a device's call writes is marked
// with the device.
func TestFirstSaveIsTheOperatorsAlone(t *testing.T) {
	t.Parallel()
	y := listYard(t)
	y.dirDepotWith(t, "web", map[string]string{"default.flow": copyDefault, "default/new.md": "Build it.\n"})
	for _, actor := range []string{"yardmaster", "ada"} {
		y.copyRefused(t, "web", actor, "only the operator (mckean) may save the flow of depot web (propose a flow of the store on a card: R: flow set <name>); this is ")
	}
	before := y.copyState(t)
	for _, c := range []struct{ depot, actor string }{{"web", "mckean"}, {"web", "ada"}, {"no-such-depot", "mckean"}} {
		if res, err := y.PutDepotFlow(y.ctx, c.depot, "", nil, stageNone, nil, c.actor, false); err == nil ||
			!strings.Contains(err.Error(), `saving a depot's flow is weighty (code): a client sends "weighed": true once its person has passed its gate`) {
			t.Errorf("PutDepotFlow(%s) as %s without weighed = %+v, %v, want it refused as weighty (code)", c.depot, c.actor, res, err)
		}
	}
	if after := y.copyState(t); after != before {
		t.Errorf("a copy without weighed changed the yard:\nbefore:\n%s\nafter:\n%s", before, after)
	}
	if _, err := y.saveAsRead(WithVia(y.ctx, "mckean", "phone via edge"), "web", "", "mckean"); err != nil {
		t.Fatalf("the operator's own copy: %v", err)
	}
	for _, kind := range []string{"flow_set", "flow_pointer_set"} {
		evs, err := y.EventsOfKind(y.ctx, kind, 50)
		if err != nil || len(evs) != 1 || evs[0].Actor != "mckean" || Via(evs[0]) != "phone via edge" {
			t.Errorf("the copy through a device left the %s events %+v, %v, want one by mckean via phone via edge", kind, evs, err)
		}
	}
}

// A batch may run a write twice, and the files its first run wrote stay on
// disk when its transaction is rolled back: the retry finds them, leaves what
// it would write, and ends in the state a write that ran once would: the texts it
// kept and the flow_set events of the stage files it replaced or removed, which
// the retry no longer sees on disk, are the first run's.
func TestFirstSaveRunTwiceEndsTheSame(t *testing.T) {
	t.Parallel()
	files := map[string]string{
		"default.flow": copyDefault, "type/wagon.flow": copyWagon,
		"default/new.md": "Build it.\n", "type/wagon/ride.md": "Ride it.\n",
	}
	// yard is a yard with the depot web, in the state a copy starts from: with
	// the leftover of an earlier copy where replacing says so, a stage of it
	// edited and a file of it that the new copy has none for.
	yard := func(t *testing.T, replacing bool) *askYard {
		y := listYard(t)
		y.dirDepotWith(t, "web", files)
		if replacing {
			if _, err := y.saveAsRead(y.ctx, "web", "", "mckean"); err != nil {
				t.Fatal(err)
			}
			for _, typ := range []string{"", "wagon"} {
				if err := y.SetFlowPointer(y.ctx, "web", typ, "", "mckean"); err != nil {
					t.Fatal(err)
				}
			}
			for _, e := range [][3]string{{"web.default", "new", "Build it my way.\n"}, {"web.wagon", "ride", "Ride my way.\n"}} {
				if _, err := y.PutStageFile(y.ctx, e[0], e[1], e[2], "", "mckean", true); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(filepath.Join(y.home, "flows", "web.default", "stale.md"), []byte("Old.\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		return y
	}
	// What a copy over that leftover keeps, and the writes that were recorded
	// by the end of it: the two saves of yard, then the copy's own, which go by
	// the names of the files, and none for the file that held what the
	// repository says.
	replacedTexts := []string{"Build it.\n", "Build it my way.\n", "Ride it.\n", "Ride my way.\n", "Old.\n"}
	replacingWrites := []string{
		"new " + sha8("Build it my way.\n") + " <- " + sha8("Build it.\n"),
		"ride " + sha8("Ride my way.\n") + " <- " + sha8("Ride it.\n"),
		"new " + sha8("Build it.\n") + " <- " + sha8("Build it my way.\n"),
		"stale none <- " + sha8("Old.\n"),
		"ride " + sha8("Ride it.\n") + " <- " + sha8("Ride my way.\n"),
	}
	for _, replacing := range []bool{false, true} {
		t.Run(fmt.Sprintf("replacing=%v", replacing), func(t *testing.T) {
			t.Parallel()
			once := yard(t, replacing)
			if _, err := once.saveAsRead(once.ctx, "web", "", "mckean"); err != nil {
				t.Fatal(err)
			}

			y := yard(t, replacing)
			repo, err := y.RepoFlows(y.ctx, "web")
			if err != nil {
				t.Fatal(err)
			}
			flow, read := y.readFlow("web", "")
			boom := errors.New("another write of the batch failed")
			runs := 0
			err = y.write(func(w *wtx) error {
				runs++
				if err := w.putDepotFlow(y.ctx, repo, flowSave{flow: flow}, read, "mckean"); err != nil {
					return err
				}
				if runs == 1 {
					return boom
				}
				return nil
			})
			if err != nil || runs != 2 {
				t.Fatalf("the write ran %d times and ended %v, want 2 runs and nil", runs, err)
			}
			if a, b := y.copyState(t), once.copyState(t); a != b {
				t.Errorf("the retried copy left\n%s\nwhere a copy that ran once leaves\n%s", a, b)
			}
			// What the two are equal in is not nothing: a copy that replaces
			// something kept the text it replaced, and recorded each, once.
			var want []string
			if replacing {
				y.historyHolds(t, replacedTexts...)
				want = replacingWrites
			} else {
				y.historyHolds(t)
			}
			if got := y.stageWrites(t); !slices.Equal(got, want) {
				t.Errorf("the retried copy recorded the writes\n%q\nwant\n%q", got, want)
			}
		})
	}

	// A save over a flow the store has holds each text to what was read, which
	// the first run has already written over when the second one looks.
	t.Run("a save where the flow stands", func(t *testing.T) {
		t.Parallel()
		var left [2]string
		for i := range left {
			y := yard(t, false)
			if _, err := y.saveAsRead(y.ctx, "web", "", "mckean"); err != nil {
				t.Fatal(err)
			}
			repo, err := y.RepoFlows(y.ctx, "web")
			if err != nil {
				t.Fatal(err)
			}
			_, read := y.readFlow("web", "")
			save := flowSave{flow: flowOf(t, "", "backlog -> new\nnew -> review | done\nreview -> done\ndone terminal\n"),
				files: []StageSave{{Stage: "new", Text: "Build it my way.\n", Read: stageDigest([]byte("Build it.\n"))}}}
			runs := 0
			if err := y.write(func(w *wtx) error {
				runs++
				if err := w.putDepotFlow(y.ctx, repo, save, read, "mckean"); err != nil {
					return err
				} else if runs <= i {
					return errors.New("another write of the batch failed")
				}
				return nil
			}); err != nil || runs != i+1 {
				t.Fatalf("the write ran %d times and ended %v, want %d and nil", runs, err, i+1)
			}
			if got, want := y.stageWrites(t), []string{"new " + sha8("Build it my way.\n") + " <- " + sha8("Build it.\n")}; !slices.Equal(got, want) {
				t.Errorf("after %d runs the writes recorded are %q, want %q", runs, got, want)
			}
			left[i] = y.copyState(t)
		}
		if left[0] != left[1] {
			t.Errorf("the retried save left\n%s\nwhere one that ran once leaves\n%s", left[1], left[0])
		}
	})

	// A first run that stops part way has written the files before the one it
	// stopped at, in the same flow or in the one before. Its retry goes through
	// and records those too, and what they replaced is in the note the first run
	// left, not on disk.
	t.Run("the first run stops at a text it cannot keep", func(t *testing.T) {
		t.Parallel()
		once := yard(t, true)
		if _, err := once.saveAsRead(once.ctx, "web", "", "mckean"); err != nil {
			t.Fatal(err)
		}
		y := yard(t, true)
		repo, err := y.RepoFlows(y.ctx, "web")
		if err != nil {
			t.Fatal(err)
		}
		// The text of the file the copy removes is named where another text
		// stands: the copy has written over the stage file of new by then, and
		// stops before the second flow's.
		writeHistory(t, StageHistoryDir(y.home), sha256Hex("Old.\n"), "Else.\n")
		flow, read := y.readFlow("web", "")
		runs := 0
		var first error
		err = y.write(func(w *wtx) error {
			runs++
			if runs == 2 {
				if err := os.Remove(y.historyPath("Old.\n")); err != nil {
					return err
				}
			}
			err := w.putDepotFlow(y.ctx, repo, flowSave{flow: flow}, read, "mckean")
			if runs == 1 {
				first = err
			}
			return err
		})
		if err != nil || runs != 2 || first == nil || !strings.Contains(first.Error(), "stage file of stale in flow web.default: keep the text it removes") {
			t.Fatalf("the write ran %d times, the first ending %v, and ended %v, want 2 runs, the first stopped at the text of stale, and nil", runs, first, err)
		}
		if a, b := y.copyState(t), once.copyState(t); a != b {
			t.Errorf("the copy that was retried after it stopped left\n%s\nwhere a copy that ran once leaves\n%s", a, b)
		}
		y.historyHolds(t, replacedTexts...)
		if got := y.stageWrites(t); !slices.Equal(got, replacingWrites) {
			t.Errorf("the retried copy recorded the writes\n%q\nwant\n%q", got, replacingWrites)
		}
	})
}
