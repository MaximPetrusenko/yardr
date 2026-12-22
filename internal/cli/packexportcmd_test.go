package cli

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"yardr.dev/yardr/internal/config"
	"yardr.dev/yardr/internal/pack"
	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/storetest"
)

// pack export writes the depot's pack, says what went in and what was left
// out, and what it wrote reads as a pack; a second export into the same
// directory is refused.
func TestPackExport(t *testing.T) {
	t.Parallel()
	// Its own yard, whose operator is the default: the export restores
	// {{operator}} where the import filled it. packApp names one. The
	// import runs as the operator, so it is recorded and the export
	// reads the record's flows.
	st := storetest.New(t)
	ctx := context.Background()
	if _, err := st.PutSource(ctx, "linear.yaml", linearPackDecl, "me"); err != nil {
		t.Fatal(err)
	}
	if err := st.PutDepot(ctx, store.Depot{Name: "web", Base: "main"}, "me"); err != nil {
		t.Fatal(err)
	}
	if err := st.SetSetting(ctx, store.OperatorSetting, defaultOperator(), defaultOperator()); err != nil {
		t.Fatal(err)
	}
	a := &app{st: st, actor: defaultOperator(), cfg: &config.Config{Home: t.TempDir()}}
	requireNonInteractive(t)
	if out, err := run(t, a.packCmd(), append([]string{"apply", "../../packs/starter", "--depot", "web", "--yes"}, starterFlags...)...); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	dir := filepath.Join(t.TempDir(), "out")
	out, err := run(t, a.packCmd(), "export", "--depot", "web", "--name", "team", dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"line team, kind git, written to " + dir + " from depot web\n",
		"flows\n  default          8 stages, from starter.default\n  train            type train, 10 stages, from starter.train\n",
		"  builders         agent   roles/builders.md  (the yard's web-builders)\n",
		"  assembly         script  scripts/assembly  (the yard's web-assembly)\n",
		"  backlog          people  (the yard's backlog)\n",
		"files\n  flows/default/approved.md\n",
		"  line.yaml\n",
		"{{operator}} stands where the yard's files said " + defaultOperator() + ";",
		"left out\n",
		"  group web-builders: args, kind, model: not in the line; an import asks for the agent, its model and its arguments",
		": names crew member boss: the name stands in the file as plain text, and the line brings no crew member of that name\n",
		"never written: beads, notes, mail, settings,",
		"checked: " + dir + " reads back as a line (yardr line check " + dir + " --depot <depot> shows what importing it would change)",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the output lacks %q", want)
		}
	}
	if t.Failed() {
		t.Log(out)
	}
	p, err := pack.LoadDir(dir)
	if err != nil || p.Name != "team" || len(p.Groups) != 6 || len(p.Crew) != 0 {
		t.Fatalf("the exported pack = %+v, %v", p, err)
	}
	// What was written is a pack the yard can check as any other.
	if out, err := run(t, a.packCmd(), "check", dir, "--depot", "web"); err != nil || !strings.Contains(out, "line team (") {
		t.Fatalf("pack check of the export: %v\n%s", err, out)
	}

	if _, err := run(t, a.packCmd(), "export", "--depot", "web", dir); err == nil || !strings.Contains(err.Error(), "is not empty") {
		t.Fatalf("a second export into the directory: %v", err)
	}

	a.json = true
	out, err = run(t, a.packCmd(), "export", "--depot", "web", filepath.Join(t.TempDir(), "again"))
	if err != nil {
		t.Fatal(err)
	}
	var ex pack.Exported
	if err := json.Unmarshal([]byte(out), &ex); err != nil || ex.Pack != "web" || len(ex.Flows) != 2 || len(ex.Left) == 0 {
		t.Fatalf("json: %v\n%s", err, out)
	}

	t.Run("apply with the suggested seats", func(t *testing.T) {
		source, target := packApp(t), packApp(t)
		depot := "web"
		f, err := store.ParseFlow("new -> done on done\ndone terminal\n")
		if err != nil {
			t.Fatal(err)
		}
		f.Name = "work"
		if _, err := source.st.PutFlow(ctx, *f, "me"); err != nil {
			t.Fatal(err)
		}
		if err := source.st.SetFlowPointer(ctx, depot, "", f.Name, "me"); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"web-first", "web-second", "web-third"} {
			prompt := filepath.Join(source.cfg.Home, name+".md")
			if err := os.WriteFile(prompt, []byte("Work the bead.\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := source.st.PutGroup(ctx, store.Group{Name: name, Runner: "herdr", Limit: 1, Config: map[string]any{"prompt": prompt}}, "me"); err != nil {
				t.Fatal(err)
			}
		}
		eyes, small, issue, pr, anyone, zero := "eyes", "size:small", "issue", "pr", store.OriginatorAny, 0
		for _, r := range []store.Route{
			{Group: "web-first"},
			{Label: &eyes, Group: "web-second", When: "Weekly<90", Else: []store.RouteGroup{{Name: "web-first"}}},
			{Label: &small, Group: "web-third"},
			{Type: &issue, Group: "web-second", Else: []store.RouteGroup{{Name: "web-third"}}},
			{Type: &pr, Group: "web-third", Else: []store.RouteGroup{{Name: "web-first"}}},
			{BeadPriority: &zero, Originator: &anyone, Group: "web-first", Else: []store.RouteGroup{{Name: "web-second"}}},
		} {
			r.Stage, r.Depot = "new", &depot
			if _, err := source.st.AddRoute(ctx, r, "me"); err != nil {
				t.Fatal(err)
			}
		}
		before, err := source.st.Routes(ctx)
		if err != nil {
			t.Fatal(err)
		}
		dir := filepath.Join(t.TempDir(), "line")
		out, err := run(t, source.rootCmd(), "line", "export", "--depot", depot, dir, "--json")
		var ex pack.Exported
		if err != nil || json.Unmarshal([]byte(out), &ex) != nil {
			t.Fatalf("line export: %v\n%s", err, out)
		}
		args := []string{"line", "apply", dir, "--depot", depot, "--yes", "--actor", "me"}
		for _, g := range ex.Groups {
			args = append(args, "--bind", g.Name+"=claude")
		}
		if out, err := run(t, target.rootCmd(), args...); err != nil {
			t.Fatalf("line apply: %v\n%s", err, out)
		}
		for _, line := range ex.Left {
			_, cmd, ok := strings.Cut(line, ": yardr seat add ")
			if !ok {
				continue
			}
			args := []string{"add"}
			for cmd != "" {
				end := config.WordEnd(cmd, 0)
				args = append(args, config.ShellUnquote(cmd[:end]))
				cmd = strings.TrimSpace(cmd[end:])
			}
			for _, yard := range []*app{source, target} {
				if _, err := run(t, yard.seatCmd(), args...); err != nil {
					t.Fatalf("%s: %v", line, err)
				}
			}
		}
		// A stored line sets a new pointer only where there is none.
		// Check the export against the source's routes before importing it.
		if err := source.st.SetFlowPointer(ctx, depot, "", "", "me"); err != nil {
			t.Fatal(err)
		}
		out, err = run(t, source.rootCmd(), "line", "check", dir, "--depot", depot, "--probe", "--json")
		var check struct{ Probe lineProbe }
		if err != nil || json.Unmarshal([]byte(out), &check) != nil || check.Probe.Failed || check.Probe.Ticket || len(check.Probe.Covered) != len(before) {
			t.Fatalf("probe of the exported line: %v\n%s", err, out)
		}
		after, err := target.st.Routes(ctx)
		if err != nil {
			t.Fatal(err)
		}
		seats, err := store.ReadSeating(ctx, target.st)
		if err != nil {
			t.Fatal(err)
		}
		for _, b := range []store.Bead{
			{Priority: 2}, {Priority: 2, Labels: []string{eyes}}, {Priority: 2, Labels: []string{small}},
			{Priority: 0}, {Priority: 0, Labels: []string{eyes}, Originator: "ada"},
			{Priority: 2, Type: issue}, {Priority: 2, Type: pr},
		} {
			b.Depot, b.Stage = &depot, "new"
			want := store.MatchRoute(before, b, "me", nil)
			got, path := seats.Route(after, b, "me", nil)
			if want == nil || got == nil || path == nil || path.ByRoute || got.GroupList() != want.GroupList() {
				t.Errorf("type %s P%d labels %v originator %s: got %+v via %+v, want %+v", b.Type, b.Priority, b.Labels, b.Originator, got, path, want)
			}
		}
	})
}

// The help says in plain words what is written and what never is.
func TestPackExportHelp(t *testing.T) {
	t.Parallel()
	a := packApp(t)
	out, err := run(t, a.packCmd(), "export", "--help")
	if err != nil {
		t.Fatal(err)
	}
	// The help wraps lines for the terminal; assert on its words, not those
	// line breaks.
	out = strings.Join(strings.Fields(out), " ")
	for _, want := range []string{
		"What is written:",
		"What is never written, whatever the depot holds: a bead, a note",
		"a setting",
		"writes no crew member",
		"for entries in match order",
		"yardr seat add",
		"left out",
		"refuses, and writes nothing",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the help lacks %q", want)
		}
	}
	if _, err := run(t, a.packCmd(), "export", filepath.Join(os.TempDir(), "never-written")); err == nil || !strings.Contains(err.Error(), `"depot" not set`) {
		t.Fatalf("export without --depot: %v", err)
	}
}
