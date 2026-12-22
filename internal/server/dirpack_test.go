package server

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"yardr.dev/yardr/internal/pack"
	"yardr.dev/yardr/internal/store"
)

// A directory pack is read from the directory as it stands: its kind,
// each declared source's whole text with each command file's bytes, its
// plan and its digest, labelled with the directory it was read from.
func TestDirectoryPackReading(t *testing.T) {
	// Sequential: dirPack pins the test's git ceiling with t.Setenv.
	ctx := context.Background()
	st, home, _ := carryYard(t)
	dir := dirPack(t)
	reading, _, err := readDirectoryPack(ctx, dir, "", store.Mappings{}, st, home)
	if err != nil {
		t.Fatal(err)
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		t.Fatal(err)
	}
	if reading.Name != "dirmail" || reading.Kind != "source" || reading.Plan == nil || len(reading.Digest) != 64 {
		t.Fatalf("the reading = %+v", reading)
	}
	if !strings.HasPrefix(reading.Label, "directory "+abs+" in yardr ") || reading.Build == "" {
		t.Fatalf("the label = %q, build %q", reading.Label, reading.Build)
	}
	if len(reading.Sources) != 1 || reading.Sources[0].Name != "dirmail" || len(reading.Sources[0].Files) != 1 ||
		reading.Sources[0].Files[0].Program != "dirmail-mint" || reading.Sources[0].Files[0].Text != dirPackMint {
		t.Fatalf("the sources = %+v", reading.Sources)
	}
	if _, _, err := readDirectoryPack(ctx, t.TempDir(), "", store.Mappings{}, st, home); err == nil ||
		!strings.Contains(err.Error(), "pack.yaml") {
		t.Fatalf("an empty directory reads as %v", err)
	}
	root := t.TempDir()
	own := filepath.Join(root, store.RepoLineDir)
	if err := os.Mkdir(own, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, store.RepoLineFile), []byte("name: own\napi: 19\ngroups:\n  people: { people: true }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := st.PutDepot(ctx, store.Depot{Name: "web", Kind: store.DepotDir, Path: root}, "mckean"); err != nil {
		t.Fatal(err)
	}
	if r, _, err := readDirectoryPack(ctx, own, "", store.Mappings{}, st, home); err != nil || r.Depot != "web" || !pack.FromRepo(*r.Import) {
		t.Fatalf("implied depot: %+v, %v", r, err)
	}
	if _, _, err := readDirectoryPack(ctx, own, "other", store.Mappings{}, st, home); err == nil || !strings.Contains(err.Error(), "depot web") || !strings.Contains(err.Error(), "depot other") {
		t.Fatalf("another depot: %v", err)
	}
}

// dirPackDigestOf is the digest the stored pack apply card pins.
func dirPackDigestOf(t *testing.T, st *store.Store, bead string, seq uint64) string {
	t.Helper()
	notes, err := st.Notes(context.Background(), bead)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range store.ResolveAsks(notes, time.Now()) {
		if r.Note.Seq == seq && r.Ask.Run != nil && r.Ask.Run.Pack != nil {
			return r.Ask.Run.Pack.Digest
		}
	}
	t.Fatalf("no pack card %d on %s", seq, bead)
	return ""
}

// A directory pack of a depot kind goes from the ask to the installed
// files: the card shows the plan whole with the digest it pins, and the
// approval carries out exactly what the card showed. A pin round-trips,
// and a file changed since the ask stales the approval with nothing run.
func TestDirectoryPackApplyEndToEnd(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, home, bead := carryYard(t)
	st.SetDirectoryPackReader(directoryReaderFor(home))
	checkout := t.TempDir()
	dir := filepath.Join(checkout, "packs", "mini")
	writeMiniPack(t, dir, "build v1\n", "review v1\n")
	if err := st.PutDepot(ctx, store.Depot{Name: "packs", Path: checkout}, "mckean"); err != nil {
		t.Fatal(err)
	}
	if err := st.PutDepot(ctx, store.Depot{Name: "yardr", Path: t.TempDir()}, "mckean"); err != nil {
		t.Fatal(err)
	}
	// The standing import, as the operator's terminal made it.
	p, err := pack.LoadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := pack.Build(ctx, st, p, pack.Options{Depot: "yardr", Home: home})
	if err != nil {
		t.Fatal(err)
	}
	answers := pack.Answers{}
	for _, q := range plan.Questions {
		switch q.Field {
		case "kind":
			answers[q.ID] = "claude"
		case "dir":
			answers[q.ID] = home
		default:
			answers[q.ID] = ""
		}
	}
	if _, err := pack.Apply(ctx, st, plan, pack.ApplyOptions{Answers: answers, Actor: "mckean"}); err != nil {
		t.Fatal(err)
	}
	writeMiniPack(t, dir, "build v2\n", "review v2\n")
	ask := packAskOf(dir)
	ask.Run.Argv = []string{"pack apply " + dir + " --replace roles/builder.md --replace roles/reviewer.md"}
	seq, err := st.AddAsk(ctx, bead, ask, "yardmaster")
	if err != nil {
		t.Fatal(err)
	}
	lines := resolvedLines(t, st, bead, seq)
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	digest := dirPackDigestOf(t, st, bead, seq)
	if len(digest) != 64 {
		t.Fatalf("the card pins %q", digest)
	}
	for _, want := range []string{
		"line mini (directory " + resolved + " in yardr ",
		"of no kind, into depot yardr",
		"digest sha256:" + digest,
		"file roles/builder.md: change",
	} {
		if !strings.Contains(lines, want) {
			t.Errorf("the card lacks %q:\n%s", want, lines)
		}
	}
	if _, err := st.ApproveAsk(ctx, bead, seq, "mckean", true, nil, 0); err != nil {
		t.Fatal(err)
	}
	drain(t, st, home, "boot-one")
	if rec := carryState(t, st, bead, seq); rec.State != store.CarryDone {
		t.Fatalf("the record = %+v", rec)
	}
	for name, want := range map[string]string{"builder.md": "build v2\n", "reviewer.md": "review v2\n"} {
		data, err := os.ReadFile(filepath.Join(home, "packs", "mini", "roles", name))
		if err != nil || string(data) != want {
			t.Fatalf("the installed %s = %q, %v", name, data, err)
		}
	}
	// The pin round-trips: the digest the card printed pins the next ask,
	// and another digest refuses it.
	pinned := packAskOf(dir)
	pinned.Run.Argv = []string{"pack apply " + dir + " --sha256 " + digest}
	if _, err := st.AddAsk(ctx, bead, pinned, "yardmaster"); err != nil {
		t.Errorf("the card's digest pins no ask: %v", err)
	}
	wrong := packAskOf(dir)
	wrong.Run.Argv = []string{"pack apply " + dir + " --sha256 " + strings.Repeat("0", 64)}
	if _, err := st.AddAsk(ctx, bead, wrong, "yardmaster"); err == nil || !strings.Contains(err.Error(), "the pin is") {
		t.Errorf("another digest pins an ask: %v", err)
	}
	// A rename alone changes the digest even though the plan's objects agree.
	renamed, err := st.AddAsk(ctx, bead, packAskOf(dir), "yardmaster")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(dir, "pack.yaml"), filepath.Join(dir, "line.yaml")); err != nil {
		t.Fatal(err)
	}
	if _, err := st.ApproveAsk(ctx, bead, renamed, "mckean", true, nil, 0); err == nil ||
		!strings.Contains(err.Error(), "whose bytes differ") || !strings.Contains(err.Error(), "Nothing ran") {
		t.Fatalf("a renamed manifest: ApproveAsk = %v", err)
	}
	// A file changed since the ask stales the approval, and nothing runs.
	stale := packAskOf(dir)
	staleSeq, err := st.AddAsk(ctx, bead, stale, "yardmaster")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "roles", "builder.md"), []byte("build v3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := st.ApproveAsk(ctx, bead, staleSeq, "mckean", true, nil, 0); err == nil ||
		!strings.Contains(err.Error(), "differs at the object file roles/builder.md") || !strings.Contains(err.Error(), "Nothing ran") {
		t.Fatalf("a changed file: ApproveAsk = %v", err)
	}
	if data, err := os.ReadFile(filepath.Join(home, "packs", "mini", "roles", "builder.md")); err != nil || string(data) != "build v2\n" {
		t.Fatalf("the stale approval applied: %q, %v", data, err)
	}
	// A value the line leaves to ask is asked on the card (--env), and the
	// script group the import made keeps it.
	line := "api: 20\n" + strings.Replace(miniPack, "assembly: { run: scripts/land }", "assembly: { run: scripts/land, env: { HOST: ask, MODE: quick } }", 1)
	if err := os.WriteFile(filepath.Join(dir, "line.yaml"), []byte(line), 0o644); err != nil {
		t.Fatal(err)
	}
	env := packAskOf(dir)
	env.Run.Argv = []string{"pack apply " + dir + " --depot yardr"}
	if _, err := st.AddAsk(ctx, bead, env, "yardmaster"); err == nil || !strings.Contains(err.Error(), "group.yardr-assembly.env.HOST") {
		t.Fatalf("a card with the value unasked: %v", err)
	}
	env.Run.Argv = []string{"pack apply " + dir + " --depot yardr --env assembly=HOST=box.example.com"}
	envSeq, err := st.AddAsk(ctx, bead, env, "yardmaster")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"group yardr-assembly: change", "group yardr-assembly: cmd sets HOST=box.example.com before the script."} {
		if lines := resolvedLines(t, st, bead, envSeq); !strings.Contains(lines, want) {
			t.Errorf("the card lacks %q:\n%s", want, lines)
		}
	}
	if _, err := st.ApproveAsk(ctx, bead, envSeq, "mckean", true, nil, 0); err != nil {
		t.Fatal(err)
	}
	drain(t, st, home, "boot-one")
	if rec := carryState(t, st, bead, envSeq); rec.State != store.CarryDone {
		t.Fatalf("the env record = %+v", rec)
	}
	g, err := st.GetGroup(ctx, "yardr-assembly")
	if want := "MODE=quick HOST=box.example.com " + filepath.Join(home, "packs", "mini", "scripts", "land"); err != nil || g.Config["cmd"] != want {
		t.Fatalf("yardr-assembly = %+v, %v, want cmd %q", g, err, want)
	}

	t.Run("depot line", func(t *testing.T) {
		st, home, bead := carryYard(t)
		st.SetDirectoryPackReader(directoryReaderFor(home))
		repo := t.TempDir()
		dirGit(t, repo, "init", "-q", "-b", "main")
		dir := filepath.Join(repo, store.RepoLineDir)
		write := func(name, text string) {
			t.Helper()
			path := filepath.Join(dir, name)
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		commit := func(name, text string) {
			t.Helper()
			write(name, text)
			dirGit(t, repo, "add", "--", store.RepoLineDir)
			dirGit(t, repo, "commit", "-qm", name)
		}
		const stage = "flows/default/new.md"
		const script = "#!/bin/sh\necho base\n"
		write("line.yaml", `name: own
api: 19
flows:
  default:
    stages:
      new: { group: assembly, file: flows/default/new.md, outcomes: { done: merged } }
      merged: { end: true }
  bugs:
    type: bug
    stages:
      new: { group: assembly, outcomes: { done: merged } }
      merged: { end: true }
groups:
  assembly: { run: land }
`)
		write(stage, "Land from the base.\n")
		commit("land", script)
		if err := st.PutDepot(ctx, store.Depot{Name: "web", Path: repo, Base: "main"}, "mckean"); err != nil {
			t.Fatal(err)
		}
		flow, err := store.ParseFlow("new -> merged\nmerged terminal\n")
		if err != nil {
			t.Fatal(err)
		}
		flow.Name = "stored"
		if _, err := st.PutFlow(ctx, *flow, "mckean"); err != nil {
			t.Fatal(err)
		}
		old := store.PackImport{Pack: "old", Depot: "web"}
		for _, typ := range []string{"", "bug"} {
			if err := st.SetFlowPointer(ctx, "web", typ, flow.Name, "mckean"); err != nil {
				t.Fatal(err)
			}
			old.Objects = append(old.Objects, store.PackObject{Kind: "pointer", Type: typ, Flow: flow.Name})
		}
		if _, err := st.RecordPack(ctx, old, true, "mckean"); err != nil {
			t.Fatal(err)
		}
		ask := func() uint64 {
			t.Helper()
			seq, err := st.AddAsk(ctx, bead, packAskOf(dir+" --depot web"), "yardmaster")
			if err != nil {
				t.Fatal(err)
			}
			return seq
		}
		for _, name := range []string{"land", stage} {
			seq := ask()
			commit(name, "changed\n")
			if _, err := st.ApproveAsk(ctx, bead, seq, "mckean", true, nil, 0); err == nil || !strings.Contains(err.Error(), "Nothing ran") {
				t.Fatalf("approval after changing %s: %v", name, err)
			}
			if name == "land" {
				commit(name, script)
			}
		}
		if ptrs, err := st.FlowPointers(ctx); err != nil || len(ptrs) != 2 {
			t.Fatalf("stale approval changed pointers: %+v, %v", ptrs, err)
		}
		if _, err := st.GetGroup(ctx, "web-assembly"); err == nil {
			t.Fatal("stale approval made the group")
		}
		commit(stage, "Land from the base.\n")
		write("land", "working copy\n")
		seq := ask()
		lines := resolvedLines(t, st, bead, seq)
		for _, want := range []string{
			"depot web, .yardr/line.yaml at main in yardr ",
			"pointer depot web -> stored", "pointer depot web type bug -> stored",
			"import old: change", "replaced by line own", "keeping its script and people groups",
			"group web-assembly: create", "file land", "echo base",
			"file " + stage, "Land from the base.", "file line.yaml",
		} {
			if !strings.Contains(lines, want) {
				t.Errorf("card lacks %q:\n%s", want, lines)
			}
		}
		if strings.Contains(lines, "working copy") {
			t.Fatalf("card shows the working copy:\n%s", lines)
		}
		dirGit(t, repo, "commit", "--allow-empty", "-qm", "unrelated")
		if _, err := st.ApproveAsk(ctx, bead, seq, "mckean", true, nil, 0); err != nil {
			t.Fatal(err)
		}
		// The first boot cleared just the depot pointer before it stopped.
		claim, err := st.ClaimCarry(ctx, "boot-one", time.Now())
		if err != nil || claim == nil {
			t.Fatalf("claim: %+v, %v", claim, err)
		}
		if err := st.SetFlowPointer(ctx, "web", "", "", "mckean"); err != nil {
			t.Fatal(err)
		}
		// Stop again after replacing the import, before recording completion.
		c := testCarrier(st, home, "boot-one")
		run, err := c.askRun(ctx, claim)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, failure := c.carryPackApply(ctx, claim, run); failure != "" {
			t.Fatal(failure)
		}
		drain(t, st, home, "boot-two")
		if rec := carryState(t, st, bead, seq); rec.State != store.CarryDone {
			t.Fatalf("retry: %+v", rec)
		}
		if ptrs, err := st.FlowPointers(ctx); err != nil || len(ptrs) != 0 {
			t.Errorf("pointers left: %+v, %v", ptrs, err)
		}
		if flows, err := st.ListFlows(ctx); err != nil || len(flows) != 1 || flows[0].Name != "stored" {
			t.Errorf("stored flows: %+v, %v", flows, err)
		}
		if recs, err := st.Packs(ctx); err != nil || len(recs) != 1 || recs[0].Pack != "own" || !pack.FromRepo(recs[0]) || recs[0].Commit != dirGit(t, repo, "rev-parse", "main") {
			t.Errorf("import: %+v, %v", recs, err)
		}
		installed := filepath.Join(home, "packs", "own", "land")
		if group, err := st.GetGroup(ctx, "web-assembly"); err != nil || group.Config["cmd"] != installed {
			t.Errorf("group: %+v, %v", group, err)
		}
		if data, err := os.ReadFile(installed); err != nil || string(data) != script {
			t.Errorf("installed script: %q, %v", data, err)
		}
		// Now the current flows themselves are from the moving base.
		seq = ask()
		dirGit(t, repo, "commit", "--allow-empty", "-qm", "another unrelated commit")
		if _, err := st.ApproveAsk(ctx, bead, seq, "mckean", true, nil, 0); err != nil {
			t.Fatal(err)
		}
		// A stage is read in place. Its text still counts against the
		// whole card, and a change after approval also stops the carry.
		write("land", script)
		commit(stage, strings.Repeat("x", store.MaxRunPackFiles+1))
		if _, err := st.AddAsk(ctx, bead, packAskOf(dir), "yardmaster"); err == nil || !strings.Contains(err.Error(), "a card holds at most") {
			t.Fatalf("oversize stage on a card: %v", err)
		}
		drain(t, st, home, "boot-two")
		if rec := carryState(t, st, bead, seq); rec.State != store.CarryFailed || !strings.Contains(rec.Result, "sha256") {
			t.Fatalf("changed after approval: %+v", rec)
		}
	})
}
