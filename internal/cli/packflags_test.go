package cli

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"yardr.dev/yardr/internal/store"
)

// Two depots applied from one line share its stored flow, which keeps the
// line's roles, and each keeps its own numbers in the record of its import:
// line show prints them per depot, a re-apply without the flags keeps them,
// and a 0 or an on takes one away. flow show and the Line read say the
// roles, and the Line read the depot's numbers beside them.
func TestLineApplyKeepsEachDepotsOwnNumbers(t *testing.T) {
	t.Parallel()
	a := packApp(t)
	requireNonInteractive(t)
	ctx := context.Background()
	if err := a.st.PutDepot(ctx, store.Depot{Name: "shed", Base: "main"}, "me"); err != nil {
		t.Fatal(err)
	}
	applyTo := func(depot string, flags ...string) string {
		t.Helper()
		args := slices.Concat([]string{"apply", "starter", "--depot", depot, "--yes"}, starterFlags, flags)
		out, err := run(t, a.packCmd(), args...)
		if err != nil {
			t.Fatalf("apply %v: %v\n%s", flags, err, out)
		}
		return out
	}
	numbers := func(depot string) (map[string]int, map[string]string) {
		t.Helper()
		recs, err := a.st.Packs(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range recs {
			if r.Pack == "starter" && r.Depot == depot {
				return r.Max, r.Pace
			}
		}
		t.Fatalf("no record of starter in %s: %+v", depot, recs)
		return nil, nil
	}
	applyTo("web", "--max", "approved=1", "--pace", "new=off")
	if out := applyTo("shed", "--max", "approved=2"); !strings.Contains(out, "depot shed's own numbers: approved max 2 (were none)") {
		t.Fatalf("the plan does not say shed's numbers:\n%s", out)
	}
	flows, err := a.st.ListFlows(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, f := range flows {
		names = append(names, f.Name)
	}
	if !slices.Equal(names, []string{"starter.default", "starter.train"}) {
		t.Fatalf("flows = %v, want the line's two, shared", names)
	}
	if m, p := numbers("web"); !reflect.DeepEqual(m, map[string]int{"approved": 1}) || !reflect.DeepEqual(p, map[string]string{"new": "off"}) {
		t.Fatalf("web's record: max %v, pace %v", m, p)
	}
	if m, p := numbers("shed"); !reflect.DeepEqual(m, map[string]int{"approved": 2}) || p != nil {
		t.Fatalf("shed's record: max %v, pace %v", m, p)
	}
	out, err := run(t, a.packCmd(), "show", "starter")
	if want := "each depot's own numbers, read before the line's:\n  shed: approved max 2\n  web: approved max 1, new pace off\n"; err != nil || !strings.Contains(out, want) || !strings.Contains(out, "  default:\n    backlog: role backlog\n    new: role builders\n") {
		t.Fatalf("show: %v\n%s\nwant\n%s", err, out, want)
	}
	// A line can set a depot's numbers on a stage without giving it a role;
	// line show still prints the import record even when the flow has no roles.
	if err := a.st.PutDepot(ctx, store.Depot{Name: "bare", Base: "main"}, "me"); err != nil {
		t.Fatal(err)
	}
	bare := t.TempDir()
	packFile := filepath.Join(bare, "pack.yaml")
	packText := `name: bare-line
flows:
  default:
    stages:
      new: { outcomes: { done: done } }
      done: { end: true }
`
	if err := os.WriteFile(packFile, []byte(packText), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := run(t, a.packCmd(), "apply", bare, "--depot", "bare", "--yes", "--max", "new=2", "--pace", "new=off"); err != nil {
		t.Fatalf("apply roleless line: %v\n%s", err, out)
	}
	out, err = run(t, a.packCmd(), "show", bare)
	want := "each depot's own numbers, read before the line's:\n  bare: new max 2, new pace off\n"
	if err != nil || !strings.Contains(out, want) {
		t.Fatalf("show roleless line: %v\n%s\nwant\n%s", err, out, want)
	}

	// Again without the flags: kept, and nothing to note.
	if out := applyTo("web"); strings.Contains(out, "own numbers") {
		t.Fatalf("a re-apply without --max notes numbers:\n%s", out)
	}
	if m, p := numbers("web"); m["approved"] != 1 || p["new"] != "off" {
		t.Fatalf("after a re-apply without the flags: max %v, pace %v", m, p)
	}
	applyTo("web", "--max", "approved=0", "--pace", "new=on")
	if m, p := numbers("web"); m != nil || p != nil {
		t.Fatalf("after taking them away: max %v, pace %v", m, p)
	}
	// A --max alone on an applied line writes no file, and the import's last
	// line says the number it stored.
	want = "line starter is already applied to depot web: no file changed; depot web's own numbers: new max 4 (were none)\n"
	if out := applyTo("web", "--max", "new=4"); !strings.Contains(out, want) {
		t.Errorf("--max alone:\n%s\nwant\n%s", out, want)
	}
	if m, _ := numbers("shed"); m["approved"] != 2 {
		t.Fatalf("shed's max went with web's: %v", m)
	}
	for _, c := range []struct{ flag, want string }{
		{"approved", `--max "approved": want <stage>=<number of beads>`},
		{"nowhere=1", "--max nowhere: no stage nowhere that a bead is worked in, in the line's flows default, train"},
		{"merged=1", "--max merged: no stage merged that a bead is worked in"},
	} {
		args := slices.Concat([]string{"apply", "starter", "--depot", "web", "--yes"}, starterFlags, []string{"--max", c.flag})
		if out, err := run(t, a.packCmd(), args...); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("--max %s: %v\n%s", c.flag, err, out)
		}
	}
	args := slices.Concat([]string{"apply", "starter", "--depot", "web", "--yes"}, starterFlags, []string{"--pace", "new=slow"})
	if out, err := run(t, a.packCmd(), args...); err == nil || !strings.Contains(err.Error(), "--pace new=slow: want off") {
		t.Errorf("--pace new=slow: %v\n%s", err, out)
	}

	// The roles' heading says how beads are routed, in a flow shown by its
	// name and in a depot's: by the routes until the yard has a seat row, and
	// by the seats from the first.
	rolesSay := func(by string) {
		t.Helper()
		want := "roles, as the line gives them (beads are routed by " + by + "):\n  backlog: role backlog\n  new: role builders\n"
		for _, name := range []string{"starter.default", "web"} {
			if out, err := run(t, a.flowCmd(), "show", name); err != nil || !strings.Contains(out, want) {
				t.Errorf("flow show %s: %v\n%s\nwant\n%s", name, err, out, want)
			}
		}
	}
	rolesSay("the routes yet")
	if _, err := a.st.AddRoute(ctx, store.Route{Role: "builders", Group: "web-builders"}, "me"); err != nil {
		t.Fatal(err)
	}
	rolesSay("the seats: yardr seat list")
	line, err := a.st.Line(ctx, "shed")
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range line.Flows[0].Stages {
		switch s.Stage {
		case "approved":
			if s.Role == nil || s.Role.Role != "assembly" || s.DepotMax != 2 {
				t.Fatalf("shed's approved: role %+v, max %d", s.Role, s.DepotMax)
			}
		case "merged":
			if s.Role != nil || s.DepotMax != 0 {
				t.Fatalf("shed's merged: role %+v, max %d", s.Role, s.DepotMax)
			}
		}
	}
}
