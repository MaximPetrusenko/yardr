package store

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// roled is flow with the role of each stage of roles, given as "<role>" or
// "<role> <max>".
func roled(flow *Flow, roles map[string]StageRole) *Flow {
	f := *flow
	f.Roles = roles
	return &f
}

// saveFlow saves flow (nil for the texts alone) at typ's place in depot, held to
// read, as the operator.
func (y *askYard) saveFlow(depot, typ string, flow *Flow, read string, files ...StageSave) (*LineFlow, error) {
	return y.PutDepotFlow(y.ctx, depot, typ, flow, read, files, "mckean", true)
}

// notSaved holds the save to being refused with each of want and to leaving
// the yard as it was.
func (y *askYard) notSaved(t *testing.T, depot, typ string, flow *Flow, read string, files []StageSave, want ...string) {
	t.Helper()
	before := y.copyState(t)
	res, err := y.saveFlow(depot, typ, flow, read, files...)
	for _, w := range want {
		if err == nil || !strings.Contains(err.Error(), w) {
			t.Errorf("the save of %s %q = %+v, %v, want it refused with %q", depot, typ, res, err, w)
		}
	}
	if after := y.copyState(t); after != before {
		t.Errorf("a refused save changed the yard:\nbefore:\n%s\nafter:\n%s", before, after)
	}
}

// places is which flow governs each place of depot, as "<type>=<flow>", with
// "(repo)" after a flow of the repository.
func (y *askYard) places(t *testing.T, depot string) string {
	t.Helper()
	line, err := y.Line(y.ctx, depot)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, f := range line.Flows {
		place := f.Type + "=" + f.Name
		if strings.HasPrefix(f.Source, "repo") {
			place += "(repo)"
		}
		out = append(out, place)
	}
	return strings.Join(out, " ")
}

// A save is held to what its person read: the flow by its name and what it
// says, the pointers that lead to it, the files of the repository and the text
// of each stage it saves. Any of them that moved since refuses it, saying which,
// and nothing is written; a commit that touched none of them moves nothing.
func TestDepotFlowSaveIsHeldToWhatWasRead(t *testing.T) {
	t.Parallel()
	files := map[string]string{"default.flow": copyDefault, "default/new.md": "Build it.\n", "type/wagon.flow": copyWagon}
	changed := flowOf(t, "", "backlog -> new\nnew -> done | backlog\ndone terminal\n")
	for _, c := range []struct {
		name   string
		stored bool // the depot has had its first save
		move   func(t *testing.T, y *askYard, dir string)
		file   StageSave
		want   string // "" for a save that is taken
	}{
		{name: "the flow", stored: true, want: "the flow changed since, so nothing is saved", move: func(t *testing.T, y *askYard, _ string) {
			y.copyFlow(t, "web.default", "backlog -> new\nnew -> done\ndone terminal\n")
		}},
		{name: "a role of the flow alone", stored: true, want: "the flow changed since", move: func(t *testing.T, y *askYard, _ string) {
			if _, err := y.PutFlow(y.ctx, *roled(flowOf(t, "web.default", copyDefault), map[string]StageRole{"new": {Role: "builders"}}), "mckean"); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "a text", stored: true, want: "stage file", file: StageSave{Stage: "new", Text: "Build it my way.\n", Read: stageDigest([]byte("Build it.\n"))}, move: func(t *testing.T, y *askYard, _ string) {
			if _, err := y.PutStageFile(y.ctx, "web.default", "new", "Build it their way.\n", "", "mckean", true); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "a pointer of the depot", stored: true, want: "a pointer to a flow changed since", move: func(t *testing.T, y *askYard, _ string) {
			if err := y.SetFlowPointer(y.ctx, "web", "train", "web.wagon", "mckean"); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "another depot that began to follow the flow", stored: true, want: "a pointer to a flow changed since", move: func(t *testing.T, y *askYard, _ string) {
			y.dirDepotWith(t, "shed", nil)
			if err := y.SetFlowPointer(y.ctx, "shed", "", "web.default", "mckean"); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "a flow file that landed", want: "the flow and a flow or stage file of the repository changed since", move: func(t *testing.T, _ *askYard, dir string) {
			land(t, dir, map[string]string{RepoFlowDir + "/default.flow": "backlog -> new\nnew -> done\ndone terminal\n"})
		}},
		{name: "a stage file that landed behind the yard's", stored: true, want: "a flow or stage file of the repository changed since", move: func(t *testing.T, _ *askYard, dir string) {
			land(t, dir, map[string]string{RepoFlowDir + "/default/new.md": "Build it again.\n"})
		}},
		{name: "a text other than the repository's", want: "stage file", file: StageSave{Stage: "new", Text: "Build it my way.\n", Read: stageDigest([]byte("Another.\n"))}},
		{name: "a landing that touched none of it", file: StageSave{Stage: "new", Text: "Build it my way.\n", Read: stageDigest([]byte("Build it.\n"))}, move: func(t *testing.T, _ *askYard, dir string) {
			land(t, dir, map[string]string{"main.go": "package main\n"})
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			y := listYard(t)
			dir := y.gitDepotWith(t, "web", files)
			if c.stored {
				if _, err := y.saveAsRead(y.ctx, "web", "", "mckean"); err != nil {
					t.Fatal(err)
				}
			}
			_, read := y.readFlow("web", "")
			if c.move != nil {
				c.move(t, y, dir)
			}
			var texts []StageSave
			if c.file.Stage != "" {
				texts = []StageSave{c.file}
			}
			if c.want != "" {
				y.notSaved(t, "web", "", changed, read, texts, c.want)
				return
			}
			res, err := y.saveFlow("web", "", changed, read, texts...)
			if err != nil {
				t.Fatal(err)
			}
			if got := res.Stages[1]; got.StageFile == nil || got.StageFile.Text != c.file.Text || !slices.Equal(got.Next, []string{"backlog", "done"}) && !slices.Equal(got.Next, []string{"done", "backlog"}) {
				t.Errorf("the save answers the stage %+v, want its text and moves", got)
			}
		})
	}
}

// land commits files, by their path in the repository, on the base of the depot
// at dir.
func land(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(name)), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	gitRun(t, dir, "add", "-A")
	gitRun(t, dir, "commit", "-q", "-m", "land")
}

// The first edit of a line in the yard is wrong, and what the flow was before it
// comes back: the flow the save replaced is kept whole, its roles with it, in the
// file its flow_set event names, which flow set reads. The texts alone leave the
// flow as it is and keep none, and a role left out of a save is gone.
func TestDepotFlowSaveKeepsTheFlowItReplaces(t *testing.T) {
	t.Parallel()
	y := listYard(t)
	y.dirDepotWith(t, "web", map[string]string{"default.flow": copyDefault, "default/new.md": "Build it.\n"})
	_, read := y.readFlow("web", "")
	was := roled(flowOf(t, "", copyDefault), map[string]StageRole{"new": {Role: "builders", Max: 2}, "review": {Role: "reviewers", Pace: PaceOff}, "done": {}})
	first, err := y.saveFlow("web", "", was, read)
	if err != nil {
		t.Fatal(err)
	}
	// The save drops the record that says nothing from what it stores, and not
	// from the flow it was given, which its caller may be reading.
	if _, ok := was.Roles["done"]; !ok {
		t.Errorf("the save changed the flow it was given: its roles are now %v", was.Roles)
	}
	if first.Name != "web.default" || !first.DiffersFromRepo {
		t.Errorf("the first save answers %+v, want web.default, which differs from the repository by its roles", first)
	}
	if names := y.historyNames(t); len(names) != 0 {
		t.Errorf("the first save kept %v, though it replaced nothing in the store", names)
	}

	texts, err := y.saveFlow("web", "", nil, first.Digest, StageSave{Stage: "new", Text: "Build it my way.\n", Read: stageDigest([]byte("Build it.\n"))})
	if err != nil || texts.Digest != first.Digest || len(y.flowSets(t)) != 1 {
		t.Fatalf("a save of a text alone = %+v, %v with the flows set %v, want the flow as it was", texts, err, y.flowSets(t))
	}
	kept, err := y.GetFlow(y.ctx, "web.default")
	if err != nil {
		t.Fatal(err)
	}

	wrong := roled(flowOf(t, "", "backlog -> new\nnew -> done\ndone terminal\n"), map[string]StageRole{"new": {Role: "builders", Max: 2}})
	if _, err := y.saveFlow("web", "", wrong, texts.Digest); err != nil {
		t.Fatal(err)
	}
	now, err := y.GetFlow(y.ctx, "web.default")
	if err != nil || len(now.Stages) != 3 || !maps.EqualFunc(now.Roles, wrong.Roles, func(a, b StageRole) bool { return a.Role == b.Role && a.Max == b.Max }) {
		t.Fatalf("the flow is %+v, %v, want the one saved, with no role of review", now, err)
	}
	sets := y.flowSets(t)
	if len(sets) != 2 || sets[0] != "" || sets[1] == "" {
		t.Fatalf("the flow_set events name the replaced flows %q, want none and then one", sets)
	}
	raw, err := os.ReadFile(filepath.Join(StageHistoryDir(y.home), sets[1]))
	if err != nil {
		t.Fatal(err)
	}
	back, err := ReadFlow("web.default", string(raw))
	if err != nil {
		t.Fatalf("the kept flow does not read: %v\n%s", err, raw)
	}
	back.KeepRoles(now) // as flow set does, which leaves a flow with roles of its own as given
	if _, err := y.PutFlow(y.ctx, *back, "mckean"); err != nil {
		t.Fatal(err)
	}
	again, err := y.GetFlow(y.ctx, "web.default")
	if err != nil {
		t.Fatal(err)
	}
	if a, _ := again.Digest(); a != mustDigest(t, kept) {
		t.Errorf("the flow brought back is %+v, want %+v", again, kept)
	}
}

func mustDigest(t *testing.T, f *Flow) string {
	t.Helper()
	d, err := f.Digest()
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// flowSets is the prev_digest of each flow_set of a whole flow, oldest first,
// "" where the write replaced none.
func (y *askYard) flowSets(t *testing.T) []string {
	t.Helper()
	evs, err := y.EventsOfKind(y.ctx, "flow_set", 100)
	if err != nil {
		t.Fatal(err)
	}
	slices.SortFunc(evs, func(a, b Event) int { return int(int64(a.Seq) - int64(b.Seq)) })
	var out []string
	for _, e := range evs {
		if e.Data["stage"] == nil {
			prev, _ := e.Data["prev_digest"].(string)
			out = append(out, prev)
		}
	}
	return out
}

// A flow that other depots and types follow is saved for all of them: the Line
// names them beside it, and a save that would strand an open bead of any is
// refused, naming the bead.
func TestDepotFlowSaveOfASharedFlow(t *testing.T) {
	t.Parallel()
	y := listYard(t)
	y.copyFlow(t, "code", copyDefault)
	for _, d := range []string{"web", "shed"} {
		y.dirDepotWith(t, d, nil)
		if err := y.SetFlowPointer(y.ctx, d, "", "code", "mckean"); err != nil {
			t.Fatal(err)
		}
	}
	if err := y.SetFlowPointer(y.ctx, "web", "wagon", "code", "mckean"); err != nil {
		t.Fatal(err)
	}
	line, err := y.Line(y.ctx, "web")
	if err != nil {
		t.Fatal(err)
	}
	var governs []string
	for _, p := range line.Flows[0].Governs {
		governs = append(governs, p.Depot+"/"+p.Type)
	}
	if !slices.Equal(governs, []string{"shed/", "web/wagon"}) {
		t.Errorf("the Line says code governs %v beside web, want shed and web's wagons", governs)
	}
	b, err := y.CreateBead(y.ctx, NewBead{Title: "In review", Depot: "shed", Stage: "review"}, "mckean")
	if err != nil {
		t.Fatal(err)
	}
	short := flowOf(t, "", "backlog -> new\nnew -> done\ndone terminal\n")
	read := line.Flows[0].Digest
	y.notSaved(t, "web", "", short, read, nil, "lacks the stage of open beads", b.ID+" (review)")
	if _, err := y.Advance(y.ctx, b.ID, "done", Expect{}, "mckean"); err != nil {
		t.Fatal(err)
	}
	if res, err := y.saveFlow("web", "", short, read); err != nil || res.Name != "code" || y.places(t, "web") != "=code wagon=code" || y.places(t, "shed") != "=code" {
		t.Errorf("the save of the shared flow = %+v, %v; web follows %s and shed %s, want code in place", res, err, y.places(t, "web"), y.places(t, "shed"))
	}
}

// Taking the repository's again: with no type, every place that has a file there
// follows it, and a type only the yard has keeps its flow. What was given up
// stays in the store, unused. A place that has nothing to go back to says so.
func TestDepotFlowGoesBackToTheRepository(t *testing.T) {
	t.Parallel()
	y := listYard(t)
	dir := y.gitDepotWith(t, "web", map[string]string{"default.flow": copyDefault, "type/wagon.flow": copyWagon})
	if _, err := y.saveAsRead(y.ctx, "web", "", "mckean"); err != nil {
		t.Fatal(err)
	}
	// A type's first flow, with its pointer, though the repository has none for it.
	train := flowOf(t, "", copyTrain)
	_, read := y.readFlow("web", "train")
	res, err := y.saveFlow("web", "train", train, read, StageSave{Stage: "go", Text: "Go slowly.\n", Read: stageNone})
	if err != nil || res.Name != "web.train" || res.Type != "train" || res.Stages[1].StageFile == nil {
		t.Fatalf("a type's first flow = %+v, %v, want web.train with its text", res, err)
	}
	if got := y.places(t, "web"); got != "=web.default train=web.train wagon=web.wagon" {
		t.Fatalf("web follows %s", got)
	}

	_, read = y.readFlow("web", "wagon")
	y.notSaved(t, "web", "wagon", nil, read, nil, "has a flow in the repository, .yardr/flows/type/wagon.flow")

	// The base moved on without the stage of an open bead.
	b, err := y.CreateBead(y.ctx, NewBead{Title: "In review", Depot: "web", Stage: "review"}, "mckean")
	if err != nil {
		t.Fatal(err)
	}
	land(t, dir, map[string]string{RepoFlowDir + "/default.flow": "backlog -> new\nnew -> done\ndone terminal\n"})
	_, read = y.readFlow("web", "")
	y.notSaved(t, "web", "", nil, read, nil, b.ID+" (review, not in flow default)")
	if _, err := y.Advance(y.ctx, b.ID, "done", Expect{}, "mckean"); err != nil {
		t.Fatal(err)
	}

	res, err = y.saveFlow("web", "", nil, read)
	if err != nil || res.Name != "default" || res.Shadow != nil {
		t.Fatalf("going back answers %+v, %v, want the repository's default", res, err)
	}
	if got := y.places(t, "web"); got != "=default(repo) train=web.train wagon=type/wagon(repo)" && got != "=default(repo) train=web.train wagon=wagon(repo)" {
		t.Errorf("web follows %s, want the repository's files and web.train", got)
	}
	if _, err := y.GetFlow(y.ctx, "web.default"); err != nil {
		t.Errorf("the flow given up is gone: %v", err)
	}
	_, read = y.readFlow("web", "")
	y.notSaved(t, "web", "", nil, read, nil, "nothing to go back to")
	checkDepotFlowGoesBackToTheNamedFlow(t)
}

// A depot, or a type, that a pointer led to a named flow of its repository
// follows that flow again once it goes back, whatever the copy of it is called.
// Until then the Line names the flow's file and the way back to it, and says
// where the two differ, and a go back for the type alone is refused, naming the
// file: the depot's own flow is not where the type was.
func checkDepotFlowGoesBackToTheNamedFlow(t *testing.T) {
	t.Helper()
	for _, c := range []struct {
		name, typ, flow, copied, stage, back string
		typeFile                             bool // the type has a file too, which the pointer stands in front of
	}{
		{name: "a type and the flow of its name", typ: "box", flow: "box", copied: "web.box", stage: "ship", back: "yardr depot flow web --type box box"},
		{name: "a type and a flow of another name", typ: "box", flow: "crate", copied: "web.box", stage: "ride", back: "yardr depot flow web --type box crate"},
		{name: "a type with a file of its own", typ: "box", flow: "crate", copied: "web.box", stage: "ride", back: "yardr depot flow web --type box crate", typeFile: true},
		{name: "the depot's own flow", flow: "crate", copied: "web.default", stage: "ride", back: "yardr depot flow web crate"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			y := listYard(t)
			files := map[string]string{"default.flow": copyDefault, "box.flow": copyRelease, "crate.flow": copyWagon, "box/ship.md": "Ship it.\n", "crate/ride.md": "Ride it.\n"}
			if c.typeFile {
				files["type/box.flow"] = copyTrain
			}
			dir := y.gitDepotWith(t, "web", files)
			if err := y.SetFlowPointer(y.ctx, "web", c.typ, c.flow, "mckean"); err != nil {
				t.Fatal(err)
			}
			before := y.places(t, "web")
			if _, err := y.saveAsRead(y.ctx, "web", c.typ, "mckean"); err != nil {
				t.Fatal(err)
			}
			// read checks the Line of the copy: its file, its way back and
			// whether it and its stage differ from it.
			read := func(differs bool) {
				t.Helper()
				line, err := y.Line(y.ctx, "web")
				if err != nil {
					t.Fatal(err)
				}
				i := slices.IndexFunc(line.Flows, func(f LineFlow) bool { return f.Name == c.copied })
				if i < 0 {
					t.Fatalf("the Line has no flow %s, and web follows %s", c.copied, y.places(t, "web"))
				}
				lf := line.Flows[i]
				if want := ".yardr/flows/" + c.flow + ".flow"; lf.Shadow == nil || lf.Shadow.File != want || lf.Shadow.Back != c.back {
					t.Errorf("the Line says %s shadows %+v, want %s with the way back %q", c.copied, lf.Shadow, want, c.back)
				}
				j := slices.IndexFunc(lf.Stages, func(s LineStage) bool { return s.Stage == c.stage })
				if j < 0 || lf.DiffersFromRepo != differs || lf.Stages[j].DiffersFromRepo != differs {
					t.Errorf("the Line says %s differs=%v in the stages %+v, want %v for the flow and for %s", c.copied, lf.DiffersFromRepo, lf.Stages, differs, c.stage)
				}
			}
			read(false)
			land(t, dir, map[string]string{RepoFlowDir + "/" + c.flow + "/" + c.stage + ".md": "Do it otherwise.\n"})
			read(true)

			if c.typ != "" {
				_, digest := y.readFlow("web", c.typ)
				y.notSaved(t, "web", c.typ, nil, digest, nil, "has a flow in the repository, .yardr/flows/"+c.flow+".flow")
			}
			_, digest := y.readFlow("web", "")
			if _, err := y.saveFlow("web", "", nil, digest); err != nil {
				t.Fatal(err)
			}
			if got := y.places(t, "web"); got != before {
				t.Errorf("after going back web follows %s, want %s as before the save", got, before)
			}
		})
	}
}

// A type's flow is given up for the depot's own, wherever that one stands: in
// the repository or in the yard. It is refused with an open bead in a stage the
// depot's own flow lacks, and on a type with no flow of its own.
func TestDepotFlowTypeGoesBackToTheDepotsOwn(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name   string
		stored bool
		after  string
	}{
		{"the repository's", false, "=default(repo)"},
		{"the yard's", true, "=web.default"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			y := listYard(t)
			files := map[string]string{"default.flow": copyDefault}
			if c.stored {
				files = nil
			}
			y.dirDepotWith(t, "web", files)
			if c.stored {
				if res, err := y.saveFlow("web", "", flowOf(t, "", copyDefault), stageNone); err != nil || res.Name != "web.default" {
					t.Fatalf("the first flow of a depot with none = %+v, %v", res, err)
				}
			}
			_, read := y.readFlow("web", "train")
			y.notSaved(t, "web", "train", nil, read, nil, "has no flow of its own to give up")
			if !c.stored {
				// The pointer alone, so that the depot goes on following its files.
				y.copyFlow(t, "web.train", copyTrain)
				if err := y.SetFlowPointer(y.ctx, "web", "train", "web.train", "mckean"); err != nil {
					t.Fatal(err)
				}
			} else if _, err := y.saveFlow("web", "train", flowOf(t, "", copyTrain), read); err != nil {
				t.Fatal(err)
			}
			b, err := y.CreateBead(y.ctx, NewBead{Title: "Night run", Type: "train", Depot: "web", Stage: "go"}, "mckean")
			if err != nil {
				t.Fatal(err)
			}
			_, read = y.readFlow("web", "train")
			y.notSaved(t, "web", "train", nil, read, nil, b.ID+" (go, not in flow ")
			if _, err := y.Advance(y.ctx, b.ID, "done", Expect{}, "mckean"); err != nil {
				t.Fatal(err)
			}
			res, err := y.saveFlow("web", "train", nil, read)
			if err != nil || res.Type != "" || y.places(t, "web") != c.after {
				t.Errorf("the type goes back = %+v, %v and web follows %s, want %s", res, err, y.places(t, "web"), c.after)
			}
		})
	}
}

// A role that is new in a save has somebody to work it: a seat, a people group
// of its name, or the group an import into the depot binds it to. A role the
// flow named already is let be, and so is every role of a yard with no seats.
// A number saved in the flow is the one in force: the depot's own for the stage,
// which stands in front of it, is dropped, and another depot's is not.
func TestDepotFlowSaveRolesAndNumbers(t *testing.T) {
	t.Parallel()
	y := listYard(t)
	y.dirDepotWith(t, "web", nil)
	y.dirDepotWith(t, "shed", nil)
	base := flowOf(t, "", copyDefault)
	old, err := y.saveFlow("web", "", roled(base, map[string]StageRole{"new": {Role: "absent", Max: 1}, "review": {Role: "reviewers", Max: 1}}), stageNone)
	if err != nil {
		t.Fatalf("a yard with no seats took no role: %v", err)
	}
	for _, d := range []string{"web", "shed"} {
		if _, err := y.RecordPack(y.ctx, PackImport{Pack: "line", Depot: d, Source: "test", Max: map[string]int{"new": 7, "review": 8},
			Groups: map[string]string{"assembly": "builders"}, Objects: []PackObject{{Kind: "flow", Name: "web.default"}}}, false, "mckean"); err != nil {
			t.Fatal(err)
		}
	}
	if err := y.PutGroup(y.ctx, Group{Name: "readers", Runner: "manual", Limit: 1, Members: []string{"ada"}}, "mckean"); err != nil {
		t.Fatal(err)
	}
	if _, err := y.AddRoute(y.ctx, Route{Role: "seated", Group: "reviewers"}, "mckean"); err != nil {
		t.Fatal(err)
	}
	with := func(role StageRole) *Flow {
		return roled(base, map[string]StageRole{"new": {Role: "absent", Max: 3}, "review": role})
	}
	y.notSaved(t, "web", "", with(StageRole{Role: "nobody", Max: 1}), old.Digest, nil, "nobody works the role nobody of stage review")
	y.notSaved(t, "web", "", with(StageRole{Role: "seated", Max: 1, For: []ForEntry{{When: "label=eyes", Role: "nobody"}}}), old.Digest, nil, "nobody works the role nobody of stage review")
	read := old.Digest
	for _, role := range []string{"seated", "readers", "assembly"} {
		res, err := y.saveFlow("web", "", with(StageRole{Role: role, Max: 1}), read)
		if err != nil {
			t.Fatalf("a role somebody works, %s: %v", role, err)
		}
		read = res.Digest
	}
	packs, err := y.Packs(y.ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range packs {
		want := map[string]int{"new": 7, "review": 8}
		if p.Depot == "web" {
			want = map[string]int{"review": 8}
		}
		if !maps.Equal(p.Max, want) {
			t.Errorf("depot %s has its own max %v, want %v", p.Depot, p.Max, want)
		}
	}
}

// What a save is given that it cannot take is refused before the repository is
// read or anything is written.
func TestDepotFlowSaveRefusesWhatItIsGiven(t *testing.T) {
	t.Parallel()
	y := listYard(t)
	y.dirDepotWith(t, "web", map[string]string{"default.flow": copyDefault})
	flow, read := y.readFlow("web", "")
	for _, c := range []struct {
		name, typ, read string
		flow            *Flow
		files           []StageSave
		want            string
	}{
		{name: "no read", flow: flow, want: "give read, the digest the Line has for the flow"},
		{name: "a type that is no work", typ: TypeJournal, read: read, flow: flow, want: "are no work, so no flow governs them"},
		{name: "a stage twice", read: read, files: []StageSave{{Stage: "new", Text: "A.\n"}, {Stage: "new", Text: "B.\n"}}, want: "stage new is given two texts"},
		{name: "a stage the flow lacks", read: read, files: []StageSave{{Stage: "nowhere", Text: "A.\n"}}, want: "has no stage nowhere"},
		{name: "an empty text", read: read, files: []StageSave{{Stage: "new"}}, want: "stage new: "},
		{name: "texts for a type with no flow of its own", typ: "train", read: read, files: []StageSave{{Stage: "new", Text: "A.\n"}}, want: "has no flow of its own for these stage texts"},
		{name: "a flow that does not hold together", read: read, flow: &Flow{Terminal: []string{"new"}, Transitions: map[string][]string{"new": {"done"}}}, want: "terminal stage new cannot have transitions"},
	} {
		t.Run(c.name, func(t *testing.T) {
			y.notSaved(t, "web", c.typ, c.flow, c.read, c.files, c.want)
		})
	}
}
