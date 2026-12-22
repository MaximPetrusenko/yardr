package dispatch_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"yardr.dev/yardr/internal/dispatch"
	"yardr.dev/yardr/internal/store"
)

// seatYard is a yard of operator jo and users hal and eve with two depots: web,
// whose stored flow line gives new the role builders (and strong for eyes) and
// land the script role assembly (one bead at once), and old, whose flow plain names no role.
func seatYard(t *testing.T) (store.API, *fakeRunner, *dispatch.Dispatcher) {
	t.Helper()
	s, f, d := setup(t)
	d.Runners = map[string]dispatch.Runner{"herdr": f, "exec": f}
	ctx := context.Background()
	for _, name := range []string{"jo", "hal", "eve"} {
		_, err := s.AddUser(ctx, name, "jo")
		must(t, err)
	}
	must(t, s.SetSetting(ctx, store.OperatorSetting, "jo", "jo"))
	for _, name := range []string{"opus", "spare", "strong-opus", "hal-opus", "web-builders", "old-builders", "builders", "opus-builders"} {
		must(t, s.PutGroup(ctx, store.Group{Name: name, Runner: "herdr", Limit: 4, Config: map[string]any{"kind": "claude"}}, "jo"))
	}
	must(t, s.PutGroup(ctx, store.Group{Name: "web-assembly", Runner: "exec", Limit: 4, Config: map[string]any{"cmd": "true"}}, "jo"))
	for depot, name := range map[string]string{"web": "line", "old": "plain"} {
		must(t, s.PutDepot(ctx, store.Depot{Name: depot, Path: t.TempDir()}, "jo"))
		fl, err := store.ParseFlow("new -> land on done\nland -> merged\nmerged terminal\n")
		must(t, err)
		fl.Name = name
		if name == "line" {
			fl.Roles = map[string]store.StageRole{
				"new":  {Role: "builders", For: []store.ForEntry{{When: "label=eyes", Role: "strong"}, {When: "label=eyes priority=1", Role: "builders"}}},
				"land": {Role: "assembly", Max: 1},
			}
		}
		_, err = s.PutFlow(ctx, *fl, "jo")
		must(t, err)
		must(t, s.SetFlowPointer(ctx, depot, "", name, "jo"))
	}
	// An older import bound the agent role as well as the script's.
	_, err := s.RecordPack(ctx, store.PackImport{Pack: "line", Depot: "web", Source: "test",
		Groups:  map[string]string{"builders": "web-builders", "assembly": "web-assembly"},
		Objects: []store.PackObject{{Kind: "flow", Name: "line"}}}, false, "jo")
	must(t, err)
	_, err = s.AddRoute(ctx, store.Route{Stage: "new", Group: "old-builders"}, "jo")
	must(t, err)
	return s, f, d
}

func addSeat(t *testing.T, s store.API, role, originator, chain string) *store.Route {
	t.Helper()
	groups, err := store.ParseSeatChain(chain)
	must(t, err)
	r := store.Route{Role: role, Group: groups[0].Name, When: groups[0].When, Else: groups[1:]}
	if originator != "" {
		r.Originator = &originator
	}
	saved, err := s.AddRoute(context.Background(), r, "jo")
	must(t, err)
	return saved
}

func beadIn(t *testing.T, s store.API, depot, stage, originator string, labels ...string) *store.Bead {
	t.Helper()
	b, err := s.CreateBead(context.Background(), store.NewBead{Title: "work", Depot: depot, Stage: stage, For: originator, Labels: labels, Priority: 1}, "jo")
	must(t, err)
	return b
}

func setLimit(t *testing.T, s store.API, group string, limit int) {
	t.Helper()
	_, err := s.SetGroup(context.Background(), group, store.GroupEdit{Limit: &limit}, "jo")
	must(t, err)
}

// A depot whose flow names roles goes by the seats and one whose flow names
// none by the routes, in one yard and one pass.
func TestSeatsAndRoutesSideBySide(t *testing.T) {
	t.Parallel()
	s, _, d := seatYard(t)
	ctx := context.Background()
	addSeat(t, s, "builders", "", "opus else spare")
	addSeat(t, s, "builders", "hal", "hal-opus")
	addSeat(t, s, "strong", store.OriginatorAny, "strong-opus")
	for _, c := range []struct {
		name, group, role, entry string
		b                        *store.Bead
	}{
		{"the operator's, by the row that names no one", "opus", "builders", "", beadIn(t, s, "web", "new", "")},
		{"hal's, by the row that names hal", "hal-opus", "builders", "", beadIn(t, s, "web", "new", "hal")},
		{"the first matching for entry", "strong-opus", "strong", "label=eyes", beadIn(t, s, "web", "new", "eve", "eyes")},
		{"a script role, by the import's record", "web-assembly", "assembly", "", beadIn(t, s, "web", "land", "eve")},
		{"a flow with no roles, by the route", "old-builders", "", "", beadIn(t, s, "old", "new", "")},
	} {
		must(t, d.Reconcile(ctx))
		group, data := claimedBy(t, s, c.b.ID)
		role, _ := data["role"].(string)
		entry, _ := data["for"].(string)
		if group != c.group || role != c.role || entry != c.entry {
			t.Errorf("%s: claimed by %q, role %q, for %q; want %q, %q, %q", c.name, group, role, entry, c.group, c.role, c.entry)
		}
	}
	// eve has no row and there is none for any: one event names them.
	eves := beadIn(t, s, "web", "new", "eve")
	must(t, d.Reconcile(ctx))
	must(t, d.Reconcile(ctx))
	evs := eventKinds(t, s, eves.ID, "unrouted")
	if len(evs) != 1 {
		t.Fatalf("unrouted events of eve's bead = %d, want 1", len(evs))
	}
	if reason, _ := evs[0].Data["reason"].(string); !strings.Contains(reason, "role builders") || !strings.Contains(reason, "originator eve") {
		t.Errorf("the unrouted event says %q, want the role and eve", reason)
	}
	// The stage's max holds a bead that came by a role as any other.
	full := beadIn(t, s, "web", "land", "")
	must(t, d.Reconcile(ctx))
	waits := eventKinds(t, s, full.ID, "group_wait")
	if len(waits) != 1 || waits[0].Data["holds"] != "stage" || waits[0].Data["role"] != "assembly" {
		t.Errorf("a second bead in land, whose max is 1: group_wait %v, want one held by the stage and naming the role", waits)
	}
}

// Until the yard has a seat row, a flow with roles goes by the routes. From
// the first row on it is strict: a role with none waits unrouted, one whose
// last row was removed included.
func TestRolesGoByRoutesUntilTheYardHasASeat(t *testing.T) {
	t.Parallel()
	s, _, d := seatYard(t)
	ctx := context.Background()
	before := beadIn(t, s, "web", "new", "")
	must(t, d.Reconcile(ctx))
	if group, data := claimedBy(t, s, before.ID); group != "old-builders" || data["role"] != nil {
		t.Fatalf("with no seat in the yard: claimed by %q with %v, want the route's group and no role", group, data)
	}
	strong := addSeat(t, s, "strong", "", "strong-opus")
	other := beadIn(t, s, "web", "new", "")
	must(t, d.Reconcile(ctx))
	if n := len(eventKinds(t, s, other.ID, "unrouted")); n != 1 {
		t.Fatalf("a role with no row beside one with a row: unrouted events = %d, want 1", n)
	}
	addSeat(t, s, "builders", "", "opus")
	must(t, d.Reconcile(ctx))
	if group, _ := claimedBy(t, s, other.ID); group != "opus" {
		t.Fatalf("with the role's row: claimed by %q, want opus", group)
	}
	must(t, s.DeleteRoute(ctx, strong.ID, "jo"))
	eyes := beadIn(t, s, "web", "new", "", "eyes")
	must(t, d.Reconcile(ctx))
	if n := len(eventKinds(t, s, eyes.ID, "unrouted")); n != 1 {
		t.Fatalf("a role whose last row was removed: unrouted events = %d, want 1", n)
	}
}

// A seat passes a paused group over and waits for one at its limit; with every
// group paused the bead waits, and its group_wait says so.
func TestSeatPassesAPausedGroupOver(t *testing.T) {
	t.Parallel()
	t.Run("a wish waits for its own group", func(t *testing.T) {
		s, _, d := seatYard(t)
		ctx := context.Background()
		addSeat(t, s, "builders", "", "builders else spare")
		for label, name := range map[string]string{"claude": "builders", "opus": "opus-builders"} {
			addSeat(t, s, label, "", name+" else wait")
			setLimit(t, s, name, 0)
			b := beadIn(t, s, "web", "new", "", label)
			must(t, d.Reconcile(ctx))
			waits := eventKinds(t, s, b.ID, "group_wait")
			if len(waits) != 1 || waits[0].Data["role"] != label || len(eventKinds(t, s, b.ID, "claimed")) != 0 {
				t.Fatalf("%s paused: want a wait on seat %s, got %v", name, label, waits)
			}
			setLimit(t, s, name, 1)
			must(t, d.Reconcile(ctx))
			if group, data := claimedBy(t, s, b.ID); group != name || data["role"] != label {
				t.Errorf("label %s: claimed by %q with %v, want %s", label, group, data, name)
			}
		}
	})
	s, _, d := seatYard(t)
	ctx := context.Background()
	addSeat(t, s, "builders", "", "opus else spare")

	setLimit(t, s, "opus", 0)
	first := beadIn(t, s, "web", "new", "")
	must(t, d.Reconcile(ctx))
	group, data := claimedBy(t, s, first.ID)
	if group != "spare" {
		t.Fatalf("with opus paused: claimed by %q, want spare", group)
	}
	if passed, _ := data["passed"].([]any); len(passed) != 1 {
		t.Errorf("the claim says it passed over %v, want opus", data["passed"])
	}

	setLimit(t, s, "opus", 1)
	second, third := beadIn(t, s, "web", "new", ""), beadIn(t, s, "web", "new", "")
	must(t, d.Reconcile(ctx))
	if group, _ := claimedBy(t, s, second.ID); group != "opus" {
		t.Fatalf("with opus back: claimed by %q, want opus", group)
	}
	must(t, d.Reconcile(ctx))
	if got, _ := s.GetBead(ctx, third.ID); got.Group != nil {
		t.Fatalf("with opus at its limit the bead went to %s, want it to wait", *got.Group)
	}

	setLimit(t, s, "opus", 0)
	setLimit(t, s, "spare", 0)
	fourth := beadIn(t, s, "web", "new", "")
	must(t, d.Reconcile(ctx))
	must(t, d.Reconcile(ctx))
	waits := eventKinds(t, s, fourth.ID, "group_wait")
	if len(waits) != 1 {
		t.Fatalf("group_wait events = %d, want 1", len(waits))
	}
	if reason, _ := waits[0].Data["reason"].(string); !strings.HasPrefix(reason, "every group of seat builders is paused: ") || waits[0].Data["role"] != "builders" {
		t.Errorf("the group_wait says %v", waits[0].Data)
	}

	// A route waits for its paused group, as it did.
	_, err := s.SetRoute(ctx, routeOf(t, s, "new"), store.RouteEdit{Else: &[]store.RouteGroup{{Name: "strong-opus"}}}, "jo")
	must(t, err)
	setLimit(t, s, "old-builders", 0)
	old := beadIn(t, s, "old", "new", "")
	must(t, d.Reconcile(ctx))
	if got, _ := s.GetBead(ctx, old.ID); got.Group != nil && *got.Group == "old-builders" {
		t.Errorf("a paused group took a bead")
	}
}

func routeOf(t *testing.T, s store.API, stage string) string {
	t.Helper()
	routes, err := s.Routes(context.Background())
	must(t, err)
	for _, r := range routes {
		if r.Stage == stage {
			return r.ID
		}
	}
	t.Fatalf("no route for stage %s", stage)
	return ""
}

// A depot that follows the line of its own repository goes by the seats and
// by the line's max, in a yard where no stored flow names a role.
func TestARepositorysLineGoesBySeats(t *testing.T) {
	t.Parallel()
	s, f, d := setup(t)
	d.Runners = map[string]dispatch.Runner{"herdr": f}
	ctx := context.Background()
	must(t, s.SetSetting(ctx, store.OperatorSetting, "jo", "jo"))
	must(t, s.PutGroup(ctx, store.Group{Name: "opus", Runner: "herdr", Limit: 4, Config: map[string]any{"kind": "claude"}}, "jo"))
	dir := t.TempDir()
	for name, text := range map[string]string{
		"line.yaml":  "name: own\napi: 19\nflows:\n  default:\n    stages:\n      new:    { group: builders, max: 1, outcomes: { done: merged } }\n      merged: { end: true }\ngroups:\n  builders: { agent: builder.md }\n",
		"builder.md": "Build.\n",
	} {
		must(t, os.MkdirAll(filepath.Join(dir, ".yardr"), 0o755))
		must(t, os.WriteFile(filepath.Join(dir, ".yardr", name), []byte(text), 0o644))
	}
	must(t, s.PutDepot(ctx, store.Depot{Name: "own", Kind: "dir", Path: dir}, "jo"))
	addSeat(t, s, "builders", "", "opus")
	first, second := beadIn(t, s, "own", "new", ""), beadIn(t, s, "own", "new", "")
	must(t, d.Reconcile(ctx))
	if group, data := claimedBy(t, s, first.ID); group != "opus" || data["role"] != "builders" {
		t.Errorf("claimed by %q with %v, want the seat of role builders", group, data)
	}
	if waits := eventKinds(t, s, second.ID, "group_wait"); len(waits) != 1 || waits[0].Data["holds"] != "stage" {
		t.Errorf("a second bead at a stage whose max is 1: %v, want it held by the stage", waits)
	}
}
