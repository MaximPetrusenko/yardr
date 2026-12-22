package cli

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"yardr.dev/yardr/internal/config"
	"yardr.dev/yardr/internal/store"
)

// line check and line apply with --depot and no name are of the depot's own
// line: the plan names the pointer it clears and refuses a stored flow's
// name, and once applied group list names the line and route explain and the
// bead's own lines give its role's seat.
func TestRepoLineCheckAndApply(t *testing.T) {
	t.Parallel()
	a, st, ctx := explainYard(t)
	a.cfg = &config.Config{Home: t.TempDir()}
	dir := t.TempDir()
	write := func(flow string) {
		t.Helper()
		for name, text := range map[string]string{
			"line.yaml": "name: own\napi: 19\nflows:\n  default:\n    stages:\n      new:    { group: builders, max: 2, outcomes: { done: land } }\n      land:   { group: assembly, outcomes: { done: merged } }\n      merged: { end: true }\n  " + flow +
				":\n    type: issue\n    stages:\n      new:    { group: builders, outcomes: { done: merged } }\n      merged: { end: true }\ngroups:\n  builders: { agent: builder.md }\n  assembly: { run: land }\n",
			"builder.md": "Build.\n", "land": "#!/bin/sh\ntrue\n",
		} {
			if err := os.MkdirAll(filepath.Join(dir, ".yardr"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, ".yardr", name), []byte(text), 0o755); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := st.PutDepot(ctx, store.Depot{Name: "mine", Kind: "dir", Path: dir}, "me"); err != nil {
		t.Fatal(err)
	}
	if out, err := run(t, a.packCmd(), "check", "--depot", "mine"); err == nil || !strings.Contains(err.Error(), "no line of its own") {
		t.Errorf("a depot with no line: %v\n%s", err, out)
	}
	if _, err := run(t, a.packCmd(), "check"); err == nil || !strings.Contains(err.Error(), "--depot") {
		t.Errorf("no name and no depot: %v", err)
	}
	fl, err := store.ParseFlow("new -> merged\nmerged terminal\n")
	if err != nil {
		t.Fatal(err)
	}
	fl.Name = "stored"
	if _, err := st.PutFlow(ctx, *fl, "me"); err != nil {
		t.Fatal(err)
	}
	if err := st.SetFlowPointer(ctx, "mine", "issue", "stored", "me"); err != nil {
		t.Fatal(err)
	}
	write("stored")
	if out, err := run(t, a.packCmd(), "check", "--depot", "mine"); err == nil || !strings.Contains(out+err.Error(), "flow stored: the yard stores a flow of that name") {
		t.Errorf("a line that names a stored flow: %v\n%s", err, out)
	}
	write("issue")
	out, err := run(t, a.packCmd(), "check", "--depot", "mine")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	wantText(t, out, "mine type issue -> stored", "cleared: .yardr/line.yaml says it")
	// The depot reads a stage file in place, where {{operator}} alone is
	// filled: the check and the apply refuse a crew member's name, which an
	// import would fill, and name the file and the word. edit replaces old with
	// new in the line's file name, or writes new as the file where old is "".
	edit := func(name, old, new string) {
		t.Helper()
		p := filepath.Join(dir, ".yardr", filepath.FromSlash(name))
		text, err := os.ReadFile(p)
		if old != "" && err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(strings.Replace(string(text), old, new, 1)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	edit("line.yaml", "max: 2,", "max: 2, file: flows/default/new.md,")
	edit("line.yaml", "groups:", "crew:\n  yardmaster: {}\ngroups:")
	edit("flows/default/new.md", "", "Ask {{operator}},\nnot {{yardmaster}}.\n")
	for _, args := range [][]string{{"check", "--depot", "mine"}, {"apply", "--depot", "mine", "--yes", "--crew", "yardmaster=boss", "--bind", "crew:yardmaster=claude"}} {
		out, err := run(t, a.packCmd(), args...)
		if err == nil || !strings.Contains(out+err.Error(), ".yardr/flows/default/new.md:2: placeholder {{yardmaster}}") || strings.Contains(out+err.Error(), "placeholder {{operator}}") {
			t.Errorf("line %s of a stage file that names a crew member: %v\n%s", args[0], err, out)
		}
	}
	edit("flows/default/new.md", "not {{yardmaster}}.", "first.")
	write("issue")
	if out, err = run(t, a.packCmd(), "apply", "--depot", "mine", "--yes"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if ptrs, err := st.FlowPointers(ctx); err != nil || len(ptrs) != 0 {
		t.Errorf("pointers after the apply: %+v, %v", ptrs, err)
	}
	if out, err = run(t, a.groupCmd(), "list"); err != nil {
		t.Fatal(err)
	}
	wantText(t, out, "mine-assembly", "own")
	if out, err = run(t, a.packCmd(), "list"); err != nil {
		t.Fatal(err)
	}
	wantText(t, out, "own", store.RepoLineFile+" of the depot's repository")

	if _, err := st.AddRoute(ctx, store.Route{Role: "builders", Group: "a"}, "me"); err != nil {
		t.Fatal(err)
	}
	b, err := st.CreateBead(context.Background(), store.NewBead{Title: "an issue", Type: "issue", Depot: "mine", Stage: "new"}, "me")
	if err != nil {
		t.Fatal(err)
	}
	if out, err = run(t, a.routeCmd(), "explain", b.ID); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	wantText(t, out, "role builders of flow issue, stage new")

	t.Run("probe a branch", func(t *testing.T) {
		a, repo := packYard(t, map[string]string{".yardr/test": "#!/bin/sh\nexec yardr compute -- go test ./...\n"})
		depot, ada := "web", "ada"
		gate := store.Depot{Name: depot, Path: repo, Base: "main", Test: "sh .yardr/test"}
		if err := a.st.PutDepot(ctx, gate, "me"); err != nil {
			t.Fatal(err)
		}
		if err := a.st.SetFlowPointer(ctx, depot, "", "code", "me"); err != nil {
			t.Fatal(err)
		}
		if _, err := a.st.AddUser(ctx, ada, "me"); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"first", "second"} {
			if err := a.st.PutGroup(ctx, store.Group{Name: name, Runner: "herdr", Limit: 1, Config: map[string]any{"kind": "claude"}}, "me"); err != nil {
				t.Fatal(err)
			}
		}
		add := func(r store.Route) string {
			t.Helper()
			saved, err := a.st.AddRoute(ctx, r, "me")
			if err != nil {
				t.Fatal(err)
			}
			return saved.ID
		}
		add(store.Route{Stage: "new", Group: "first"})
		check := func(fail bool, extra ...string) string {
			t.Helper()
			out, err := run(t, a.packCmd(), append([]string{"check", "--depot", depot, "--probe"}, extra...)...)
			if (err != nil) != fail {
				t.Fatalf("probe %v: %v\n%s", extra, err, out)
			}
			return out
		}
		wantText(t, check(false), "takes its own compute ticket", "depot web -> code: no import record", "stage review", "flow code, no worker")
		for _, args := range [][]string{
			{"check", "--depot", depot, "--ref", "next"},
			{"check", "starter", "--depot", depot, "--probe", "--ref", "next"},
			{"check", "--depot", "api", "--probe", "--ref", "next"},
			{"apply", "--depot", depot, "--ref", "next"},
		} {
			if _, err := run(t, a.packCmd(), args...); err == nil || !strings.Contains(err.Error(), "--ref") {
				t.Errorf("%v: %v", args, err)
			}
		}
		// No bead in the history has this label. Only the route probe can
		// catch the absent row for the exception.
		label, wish, bound := "replayed", "codex", 1
		lost := add(store.Route{Depot: &depot, Stage: "new", Label: &label, Group: "second", BeadPriority: &bound})
		named := add(store.Route{Depot: &depot, Stage: "new", Label: &wish, AndLabels: []string{"other"}, Originator: &ada, Group: "second"})
		review := add(store.Route{Depot: &depot, Stage: "review", Originator: explainStrp(store.OriginatorAny), Group: "first"})
		gitIn(t, repo, "switch", "-c", "next")
		writeFile(t, filepath.Join(repo, ".yardr", "role.md"), "Work.\n")
		writeFile(t, filepath.Join(repo, store.RepoLineFile), `name: next
api: 19
flows:
  default:
    stages:
      new: {group: builders, for: [{when: label=replayed, group: replay}, {when: label=rare, group: replay}], outcomes: {done: review}}
      review: {group: reviewers, outcomes: {done: shipped}}
      shipped: {end: true}
groups:
  builders: {agent: role.md}
  replay: {agent: role.md}
  reviewers: {agent: role.md}
`)
		gitIn(t, repo, "add", "-A")
		gitIn(t, repo, "-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-qm", "proposed line")
		probe := func(fail bool) string { t.Helper(); return check(fail, "--ref", "next") }
		wantText(t, probe(true), "role builders of flow default", "no row for originator me", "route "+lost+", stage new", "P1, originator me, labels replayed")
		add(store.Route{Role: "builders", Group: "first"})
		add(store.Route{Role: "reviewers", Group: "first", Originator: explainStrp(store.OriginatorAny)})
		add(store.Route{Role: "other", Group: "first", Originator: &ada})
		add(store.Route{Role: "codex", Group: "first"})
		wantText(t, probe(true), "route "+named+", stage new, originator ada", "codex (label codex)", "no row for originator ada", "route "+lost+", stage new", "role replay (for label=replayed)")
		add(store.Route{Role: "codex", Group: "second", Originator: &ada})
		add(store.Route{Role: "replay", Group: "second"})
		out := probe(false)
		for _, id := range []string{lost, named, review} {
			wantText(t, out, "covers depot route "+id)
		}
		wantText(t, out, "route "+review+": stage review, type task, P2, originator ada")
		flows, err := a.st.DepotFlows(ctx, depot)
		if err != nil || len(flows) != 1 || flows[0].Flow.Name != "code" {
			t.Fatalf("base flows: %+v %v", flows, err)
		}
		b, err := a.st.CreateBead(ctx, store.NewBead{Title: "example", Depot: depot, Stage: "review", Labels: []string{"rare"}}, "me")
		if err != nil {
			t.Fatal(err)
		}
		wantText(t, probe(true), "shape "+b.ID+": stage new", "agent chain differs from seat replay", "labels rare")
		gitIn(t, repo, "branch", "-f", "main", "next")
		if out, err := run(t, a.packCmd(), "apply", "--depot", depot, "--yes"); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		routes, err := a.st.Routes(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, id := range []string{lost, named, review} {
			if !slices.ContainsFunc(routes, func(r store.Route) bool { return r.ID == id }) {
				t.Errorf("apply removed %s", id)
			}
		}
	})

	t.Run("directory", func(t *testing.T) {
		a, repo := packYard(t, map[string]string{
			store.RepoLineFile: "name: own\napi: 19\nflows:\n  default:\n    stages:\n      new: { group: assembly, outcomes: { done: merged } }\n      merged: { end: true }\ngroups:\n  assembly: { run: land }\n",
			".yardr/land":      "#!/bin/sh\ntrue\n",
		})
		writeFile(t, filepath.Join(repo, store.RepoLineFile), "broken: [\n")
		link := filepath.Join(repo, "alias")
		if err := os.Symlink(store.RepoLineDir, link); err != nil {
			t.Fatal(err)
		}
		if err := a.st.SetFlowPointer(ctx, "web", "", "code", "me"); err != nil {
			t.Fatal(err)
		}
		for _, verb := range []string{"check", "apply"} {
			if _, err := run(t, a.packCmd(), verb, link, "--depot", "api"); err == nil || !strings.Contains(err.Error(), "depot web") || !strings.Contains(err.Error(), "depot api") {
				t.Errorf("%s for another depot: %v", verb, err)
			}
		}
		out, err := run(t, a.packCmd(), "check", link)
		if err != nil {
			t.Fatal(err)
		}
		wantText(t, out, "web-assembly", "cleared: .yardr/line.yaml says it")
		if _, err := run(t, a.packCmd(), "apply", filepath.Join(repo, store.RepoLineDir), "--yes"); err != nil {
			t.Fatal(err)
		}
		if records, err := a.st.Packs(ctx); err != nil || len(records) != 1 || records[0].Depot != "web" || records[0].Source != store.RepoLineDir {
			t.Errorf("directory import = %+v, %v", records, err)
		}
	})
}
