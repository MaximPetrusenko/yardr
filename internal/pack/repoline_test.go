package pack_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"yardr.dev/yardr/internal/pack"
	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/storetest"
)

// ownLine is a depot's own line: an agent, a script and a people role, a max
// at new, and a flow for the depot and one for its issues.
const ownLine = `name: NAME
api: 19
flows:
  default:
    stages:
      new:    { group: builders, max: MAX, outcomes: { done: land } }
      land:   { group: assembly, outcomes: { done: merged } }
      merged: { end: true }
  issue:
    type: issue
    stages:
      triage: { group: maintainers, outcomes: { accepted: new } }
      new:    { group: builders, max: MAX, outcomes: { done: closed } }
      closed: { end: true }
groups:
  builders:    { agent: roles/builder.md, limit: 2 }
  assembly:    { run: scripts/land, limit: 1 }
  maintainers: { people: true }
`

// inRepo writes line as the line of the repository at dir, with the files it
// names and more, and commits them on the branch checked out there.
func inRepo(t *testing.T, dir, line string, more map[string]string) {
	t.Helper()
	files := map[string]string{store.RepoLineFile: line, ".yardr/roles/builder.md": "Build.\n", ".yardr/scripts/land": "#!/bin/sh\ntrue\n"}
	for name, text := range more {
		files[name] = text
	}
	for name, text := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	gitDo(t, dir, "add", "-A")
	gitDo(t, dir, "commit", "-qm", "line")
}

func gitDo(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "gc.auto=0", "-c", "maintenance.auto=false"}, args...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// repoYard is a yard whose depots web and shed each have a repository with a
// line of their own, their max at new 1 and 3.
func repoYard(t *testing.T) (store.API, pack.Options, map[string]string) {
	t.Helper()
	st, o := yard(t)
	dirs := map[string]string{}
	for name, limit := range map[string]string{"web": "1", "shed": "3"} {
		dir := t.TempDir()
		dirs[name] = dir
		gitDo(t, dir, "init", "-q", "-b", "main")
		inRepo(t, dir, strings.NewReplacer("NAME", name+"-line", "MAX", limit).Replace(ownLine), nil)
		if err := st.PutDepot(ctx, store.Depot{Name: name, Path: dir, Base: "main"}, "me"); err != nil {
			t.Fatal(err)
		}
	}
	return st, o, dirs
}

func ownPlan(t *testing.T, st store.API, o pack.Options) *pack.Plan {
	t.Helper()
	r, err := st.GetDepot(ctx, o.Depot)
	if err != nil {
		t.Fatal(err)
	}
	p, err := pack.LoadRepo(ctx, *r)
	if err != nil {
		t.Fatal(err)
	}
	return build(t, st, p, o)
}

// The store follows the line at the tip of the base, whatever a bead's branch
// says: its roles by the yard's seats, though no stored flow names one, and
// each depot's own max at a stage both name.
func TestRepoLineIsFollowedFromTheBase(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	lineDir := filepath.Join(dir, store.RepoLineDir)
	if err := os.MkdirAll(lineDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("missing-line.yaml", filepath.Join(lineDir, "line.yaml")); err != nil {
		t.Fatal(err)
	}
	if _, err := pack.LoadRepo(ctx, store.Depot{Name: "broken", Kind: store.DepotDir, Path: dir}); err == nil || strings.Contains(err.Error(), "no line of its own") {
		t.Fatalf("a dangling line manifest: %v, want a broken line", err)
	}
	st, _, dirs := repoYard(t)
	// A stage file of the line, which a brief is given with the operator's
	// name (me) where it says {{operator}}.
	inRepo(t, dirs["web"], strings.NewReplacer("NAME", "web-line", "MAX", "1").Replace(ownLine), map[string]string{".yardr/flows/issue/new.md": "Ask {{operator}}.\n"})
	if err := st.PutGroup(ctx, store.Group{Name: "opus", Runner: "herdr", Limit: 9, Config: map[string]any{"kind": "claude"}}, "me"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddRoute(ctx, store.Route{Role: "builders", Group: "opus"}, "me"); err != nil {
		t.Fatal(err)
	}
	// A branch with another line, checked out: nobody follows it.
	gitDo(t, dirs["web"], "checkout", "-qb", "bead")
	inRepo(t, dirs["web"], strings.NewReplacer("NAME", "web-line", "MAX", "8", "group: builders", "group: assembly").Replace(ownLine), nil)

	ids := map[string]string{}
	for _, depot := range []string{"web", "shed"} {
		b, err := st.CreateBead(ctx, store.NewBead{Title: "an issue", Type: "issue", Depot: depot, Stage: "new"}, "me")
		if err != nil {
			t.Fatal(err)
		}
		seats, err := store.ReadSeating(ctx, st)
		if err != nil {
			t.Fatal(err)
		}
		routes, err := st.Routes(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if r, path := seats.Route(routes, *b, "me", map[string]store.Group{"opus": {Name: "opus", Runner: "herdr"}}); r == nil || r.Group != "opus" || path == nil || path.Role != "builders" {
			t.Errorf("a bead of %s goes to %+v by %+v, want its role's seat", depot, r, path)
		}
		sess, err := st.Claim(ctx, b.ID, "opus", "new", "me")
		if err != nil || sess.Group != "opus" {
			t.Errorf("claiming a bead of %s = %+v, %v", depot, sess, err)
		}
		next, err := st.CreateBead(ctx, store.NewBead{Title: "another", Type: "issue", Depot: depot, Stage: "new"}, "me")
		if err != nil {
			t.Fatal(err)
		}
		ids[depot] = next.ID
	}
	if next, err := st.NextStages(ctx, ids["web"]); err != nil {
		t.Fatal(err)
	} else if next.StageFile == nil || next.StageFile.Text != "Ask me.\n" {
		t.Errorf("the stage file of web's bead at new is %+v, want the operator's name in it", next.StageFile)
	}
	caps, err := st.StageCaps(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if web, shed := caps[ids["web"]].Max, caps[ids["shed"]].Max; web != 1 || shed != 3 {
		t.Errorf("flow issue holds %d of web's and %d of shed's beads at new, want each line's own 1 and 3", web, shed)
	}
	if flows, err := st.ListFlows(ctx); err != nil || len(flows) != 0 {
		t.Errorf("the yard stores %v, %v, want no flow", flows, err)
	}

	// A line that no longer reads stops the depot's beads and no other's. A
	// link the line goes through makes it one, and is not followed, though it
	// leads to itself.
	gitDo(t, dirs["web"], "checkout", "-q", "main")
	web, err := st.GetDepot(ctx, "web")
	if err != nil {
		t.Fatal(err)
	}
	stops := func(what, want string) {
		t.Helper()
		if _, err := pack.LoadRepo(ctx, *web); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s loads with %v, want %q", what, err, want)
		}
		if fs, err := st.RepoFlows(ctx, "web"); err != nil || len(fs.Flows) != 1 || !strings.Contains(fs.Flows[0].Error, want) {
			t.Errorf("%s is %+v, %v, want one flow with its error", what, fs, err)
		}
		if fs, err := st.RepoFlows(ctx, "shed"); err != nil || len(fs.Flows) != 2 || fs.Flows[0].Error != "" {
			t.Errorf("shed's line beside %s is %+v, %v", what, fs, err)
		}
	}
	commitLink(t, dirs["web"], ".yardr/scripts", "scripts")
	stops("a directory linked to itself", "script scripts/land is missing")
	gitDo(t, dirs["web"], "reset", "-q", "--hard", "HEAD~1")
	// A roles directory that is a link stops the store by its name, before the
	// line, whose reader does not follow it either, is read.
	commitLink(t, dirs["web"], ".yardr/roles", "roles")
	if _, err := pack.LoadRepo(ctx, *web); err == nil || !strings.Contains(err.Error(), "role roles/builder.md is missing") {
		t.Errorf("roles linked to itself loads with %v", err)
	}
	if fs, err := st.RepoFlows(ctx, "web"); err == nil || !strings.Contains(err.Error(), ".yardr/roles is a link or a file") {
		t.Errorf("roles linked to itself is %+v, %v, want the store's refusal", fs, err)
	}
	gitDo(t, dirs["web"], "reset", "-q", "--hard", "HEAD~1")
	commitLink(t, dirs["web"], ".yardr/line.yaml", "line.yaml")
	stops("a manifest linked to itself", `got "line.yaml"`)
	gitDo(t, dirs["web"], "reset", "-q", "--hard", "HEAD~1")

	// A linked stage file the line does not name leaves it reading, and so
	// does a link under another manifest's name, whether or not it leads
	// anywhere.
	reads := func(what string) {
		t.Helper()
		if _, err := pack.LoadRepo(ctx, *web); err != nil {
			t.Errorf("a line beside %s loads with %v", what, err)
		}
		if fs, err := st.RepoFlows(ctx, "web"); err != nil || len(fs.Flows) != 2 || fs.Flows[0].Error != "" {
			t.Errorf("a line beside %s is %+v, %v", what, fs, err)
		}
	}
	commitLink(t, dirs["web"], ".yardr/flows/default/new.md", "../../roles/builder.md")
	reads("a linked stage file")
	commitLink(t, dirs["web"], ".yardr/connector.yaml", "nowhere")
	commitLink(t, dirs["web"], ".yardr/pack.yaml", "line.yaml")
	reads("links under the other manifests' names")

	inRepo(t, dirs["web"], "name: web-line\nflows: 3\n", nil)
	stops("a line that does not read", "want a mapping")
}

// commitLink puts a link to target where name is in the repository at dir, and
// commits it.
func commitLink(t *testing.T, dir, name, target string) {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.RemoveAll(p); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, p); err != nil {
		t.Fatal(err)
	}
	gitDo(t, dir, "add", "-A")
	gitDo(t, dir, "commit", "-qm", "link")
}

// Applying a repository line stores no flow. It clears the pointers in front
// of its flows, and takes over the script and people groups that the imports
// it replaces had bound; a second apply changes nothing.
func TestApplyRepoLineReplacesTheOldImport(t *testing.T) {
	t.Parallel()
	st, o, dirs := repoYard(t)
	// The import before it: a flow for issues, a script group it made and a
	// people group of the yard's own that takes the line's.
	old := t.TempDir()
	inOld := strings.NewReplacer("NAME", "old", "MAX", "2", "  default:\n", "  work:\n", "  issue:\n", "  outside:\n").Replace(ownLine)
	for name, text := range map[string]string{"line.yaml": inOld, "roles/builder.md": "Build.\n", "scripts/land": "#!/bin/sh\ntrue\n"} {
		p := filepath.Join(old, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.PutGroup(ctx, store.Group{Name: "triage", Runner: "manual", Limit: 5, Members: []string{"ann"}}, "me"); err != nil {
		t.Fatal(err)
	}
	bound := o
	bound.Groups = map[string]string{"maintainers": "triage"}
	apply(t, st, build(t, st, load(t, old), bound), nil)
	before, err := st.ListFlows(ctx)
	if err != nil {
		t.Fatal(err)
	}
	groups := func() []string {
		gs, err := st.Groups(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, g := range gs {
			names = append(names, g.Name)
		}
		slices.Sort(names)
		return names
	}
	had := groups()

	plan := ownPlan(t, st, o)
	if len(plan.Refused) > 0 || !slices.Equal(plan.Replaces, []string{"old"}) {
		t.Fatalf("the plan refuses %v and replaces %v", plan.Refused, plan.Replaces)
	}
	var cleared []string
	for _, obj := range plan.Objects {
		if obj.Kind == "pointer" {
			cleared = append(cleared, fmt.Sprintf("%s from %v", obj.Pointer.Type, obj.Changes[0].Old))
			if obj.Action != pack.Change || obj.Pointer.Flow != "" {
				t.Errorf("pointer %s is %s to %q, want it cleared", obj.Name, obj.Action, obj.Pointer.Flow)
			}
		}
	}
	if len(cleared) != 2 || !strings.HasPrefix(cleared[0], " from ") || !strings.HasPrefix(cleared[1], "issue from ") {
		t.Errorf("the plan clears %q, want the depot's own pointer and then the one for issues", cleared)
	}
	apply(t, st, plan, nil)

	if ptrs, err := st.FlowPointers(ctx); err != nil || len(ptrs) != 0 {
		t.Errorf("pointers left: %+v, %v", ptrs, err)
	}
	if after, err := st.ListFlows(ctx); err != nil || len(after) != len(before) {
		t.Errorf("stored flows went from %d to %d, %v", len(before), len(after), err)
	}
	if now := groups(); !slices.Equal(now, had) {
		t.Errorf("groups went from %v to %v, want the same", had, now)
	}
	recs, err := st.Packs(ctx)
	if err != nil || len(recs) != 1 || recs[0].Pack != "web-line" || !pack.FromRepo(recs[0]) {
		t.Fatalf("records = %+v, %v, want the repository line's alone", recs, err)
	}
	rec := recs[0]
	if rec.Groups["maintainers"] != "triage" || rec.Groups["assembly"] != "web-assembly" || rec.Groups["builders"] != "" {
		t.Errorf("the record binds %v, want the script and people groups the old one bound", rec.Groups)
	}
	i := slices.IndexFunc(rec.Objects, func(po store.PackObject) bool { return po.Kind == "group" && po.Name == "web-assembly" })
	if i < 0 || rec.Objects[i].Found {
		t.Errorf("the record has %+v, want web-assembly as a group the line made", rec.Objects)
	}
	b, err := st.CreateBead(ctx, store.NewBead{Title: "an issue", Type: "issue", Depot: "web", Stage: "triage"}, "me")
	if err != nil {
		t.Fatal(err)
	}
	seats, err := store.ReadSeating(ctx, st)
	if err != nil {
		t.Fatal(err)
	}
	if name := flowName(t, st, b.ID); name != "issue" {
		t.Errorf("an issue follows flow %q, want the line's issue", name)
	}
	// With no seat in the yard, roles go by the routes.
	if err := st.PutGroup(ctx, store.Group{Name: "opus", Runner: "herdr", Limit: 9, Config: map[string]any{"kind": "claude"}}, "me"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddRoute(ctx, store.Route{Role: "builders", Group: "opus"}, "me"); err != nil {
		t.Fatal(err)
	}
	routes, err := st.Routes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if r, _ := seats.Route(routes, *b, "me", map[string]store.Group{"triage": {Name: "triage", Runner: "manual"}}); r == nil || r.Group != "triage" {
		t.Errorf("a bead in triage goes to %+v, want the people group the old record bound", r)
	}

	again := ownPlan(t, st, o)
	if n := len(actions(again, pack.Create)) + len(actions(again, pack.Change)) + len(actions(again, pack.Differs)); n != 0 || len(again.Replaces) != 0 {
		t.Errorf("a second plan creates %v, changes %v, differs %v", actions(again, pack.Create), actions(again, pack.Change), actions(again, pack.Differs))
	}
	at := head(t, st)
	apply(t, st, again, nil)
	if ks := kinds(t, st, at); !slices.Equal(ks, []string{"pack_unchanged"}) {
		t.Errorf("a second apply wrote %v", ks)
	}

	// What the yard would find first, or never read, is said by the plan.
	inRepo(t, dirs["web"], strings.NewReplacer("NAME", "web-line", "MAX", "1", "  issue:\n", "  "+before[0].Name+":\n").Replace(ownLine),
		map[string]string{".yardr/flows/type/bug.flow": "new -> closed\nclosed terminal\n"})
	plan = ownPlan(t, st, o)
	if refused := strings.Join(plan.Refused, "\n"); !strings.Contains(refused, "flow "+before[0].Name+": the yard stores a flow of that name") {
		t.Errorf("a line that names a stored flow is refused with %q", refused)
	}
	if notes := strings.Join(plan.Notes, "\n"); !strings.Contains(notes, ".yardr/flows/type/bug.flow") {
		t.Errorf("the notes name no flow file that is read no more:\n%s", notes)
	}
	r, err := st.GetDepot(ctx, "web")
	if err != nil {
		t.Fatal(err)
	}
	p, err := pack.LoadRepo(ctx, *r)
	if err != nil {
		t.Fatal(err)
	}
	for name, bad := range map[string]pack.Options{
		"--max":   {Max: map[string]int{"new": 2}},
		"--flow":  {Flow: "issue"},
		"--group": {Groups: map[string]string{"builders": "triage"}},
	} {
		bad.Depot, bad.Home = o.Depot, o.Home
		if _, err := pack.Build(ctx, st, p, bad); err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("%s for a repository line: %v", name, err)
		}
	}
}

// The flows of a repository's line, saved in the yard for the first time, are
// still worked by who the line's import bound: its script at land and its people
// at triage, though no import brought a flow of the names they are saved under.
// Two imports that bind a role to two groups say nothing of it.
func TestSavedRepositoryLineKeepsItsBindings(t *testing.T) {
	t.Parallel()
	st, o, _ := repoYard(t)
	apply(t, st, ownPlan(t, st, o), nil)
	for _, g := range []store.Group{
		{Name: "opus", Runner: "herdr", Limit: 9, Config: map[string]any{"kind": "claude"}},
		{Name: "triage", Runner: "manual", Limit: 5, Members: []string{"ann"}},
	} {
		if err := st.PutGroup(ctx, g, "me"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.AddRoute(ctx, store.Route{Role: "builders", Group: "opus"}, "me"); err != nil {
		t.Fatal(err)
	}
	b, err := st.CreateBead(ctx, store.NewBead{Title: "to land", Depot: "web", Stage: "new"}, "me")
	if err != nil {
		t.Fatal(err)
	}
	b.Stage = "land"
	goesTo := func() string {
		t.Helper()
		seats, err := store.ReadSeating(ctx, st)
		if err != nil {
			t.Fatal(err)
		}
		routes, err := st.Routes(ctx)
		if err != nil {
			t.Fatal(err)
		}
		groups := map[string]store.Group{}
		gs, err := st.Groups(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, g := range gs {
			groups[g.Name] = g
		}
		if r, _ := seats.Route(routes, *b, "me", groups); r != nil {
			return r.Group
		}
		return ""
	}
	if got := goesTo(); got != "web-assembly" {
		t.Fatalf("before the save a bead in land goes to %q, want web-assembly", got)
	}
	storetest.SaveFlowAsRead(t, st, "web", "me")
	flows, err := st.DepotFlows(ctx, "web")
	if err != nil || len(flows) != 2 || flows[0].Flow.Name != "web.default" || flows[0].Flow.Roles["land"].Role != "assembly" || flows[1].Flow.Name != "web.issue" {
		t.Fatalf("the depot follows %+v, %v, want web.default with its roles and web.issue", flows, err)
	}
	if got := goesTo(); got != "web-assembly" {
		t.Errorf("after the save a bead in land goes to %q, want the group the line's import bound", got)
	}
	if _, err := st.RecordPack(ctx, store.PackImport{Pack: "other", Depot: "web", Source: "test", Groups: map[string]string{"assembly": "triage"}}, false, "me"); err != nil {
		t.Fatal(err)
	}
	if got := goesTo(); got != "" {
		t.Errorf("with two imports that bind the role a bead in land goes to %q, want nobody", got)
	}
}

// The check of a repository line refuses a placeholder that no read fills in
// a stage file of its flows, whether or not the line names the file, and a
// stage file that is a link, which it does not follow: one to itself would be
// followed for ever, and what it points to would go unchecked.
func TestRepoLineStageFilePlaceholders(t *testing.T) {
	t.Parallel()
	st, o, dirs := repoYard(t)
	stages := filepath.Join(dirs["web"], ".yardr", "flows", "default")
	if err := os.MkdirAll(stages, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("land.md", filepath.Join(stages, "land.md")); err != nil {
		t.Fatal(err)
	}
	inRepo(t, dirs["web"], strings.NewReplacer("NAME", "web-line", "MAX", "1").Replace(ownLine), map[string]string{".yardr/flows/issue/triage.md": "Ask {{operator}},\nnot {{yardmaster}}.\n"})
	linked := ".yardr/flows/default/land.md is not a regular file: a repository's stage file is read in place, and a link's target is not checked"
	want := []string{linked, ".yardr/flows/issue/triage.md:2: placeholder {{yardmaster}}: a repository's stage file is read in place, where {{operator}} alone is filled"}
	if got := ownPlan(t, st, o).Refused; !slices.Equal(got, want) {
		t.Errorf("refused = %q, want %q", got, want)
	}

	// A dir depot is read from its directory, where the link is a symbolic
	// link rather than the irregular file of a git tree, and a read follows it
	// to what would reach whoever works the stage.
	if err := os.WriteFile(filepath.Join(dirs["shed"], ".yardr", "shared.md"), []byte("Ask {{yardmaster}}.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	commitLink(t, dirs["shed"], ".yardr/flows/default/land.md", "../../shared.md")
	if err := st.PutDepot(ctx, store.Depot{Name: "shed", Kind: store.DepotDir, Path: dirs["shed"]}, "me"); err != nil {
		t.Fatal(err)
	}
	o.Depot = "shed"
	if got := ownPlan(t, st, o).Refused; !slices.Equal(got, []string{linked}) {
		t.Errorf("refused in a dir depot = %q, want %q", got, linked)
	}
}

func flowName(t *testing.T, st store.API, id string) string {
	t.Helper()
	next, err := st.NextStages(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	return next.Flow.Name
}
