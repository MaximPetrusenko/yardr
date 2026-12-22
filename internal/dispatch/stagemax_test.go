package dispatch_test

import (
	"context"
	"slices"
	"testing"

	"yardr.dev/yardr/internal/store"
)

// A stage's max counts one depot's beads claimed at that stage (design
// yardr-vzhx 3.4): two depots that point at one stored flow each take their
// own, a depot's own number, in its import record, is read before the flow's,
// and a bead held by either waits saying which.
func TestStageMaxCountsEachDepot(t *testing.T) {
	t.Parallel()
	s, f, d := setup(t)
	ctx := context.Background()
	flow, err := store.ParseFlow("new -> approved on done\napproved -> merged on done\nmerged terminal\n")
	must(t, err)
	flow.Name, flow.Roles = "line", map[string]store.StageRole{"approved": {Max: 1}}
	_, err = s.PutFlow(ctx, *flow, "me")
	must(t, err)
	for _, depot := range []string{"api", "web"} {
		must(t, s.PutDepot(ctx, store.Depot{Name: depot, Path: "/tmp/" + depot}, "me"))
		must(t, s.SetFlowPointer(ctx, depot, "", "line", "me"))
	}
	must(t, s.PutGroup(ctx, store.Group{Name: "builders", Runner: "fake", Limit: 10}, "me"))
	for _, stage := range []string{"new", "approved"} {
		_, err = s.AddRoute(ctx, store.Route{Stage: stage, Group: "builders"}, "me")
		must(t, err)
	}
	bead := func(depot, stage string) string {
		b, err := s.CreateBead(ctx, store.NewBead{Title: depot + " " + stage, Depot: depot, Stage: stage}, "me")
		must(t, err)
		return b.ID
	}
	// A bead of api at another stage takes no place at approved.
	other := bead("api", "new")
	api1, api2 := bead("api", "approved"), bead("api", "approved")
	web1, web2 := bead("web", "approved"), bead("web", "approved")
	// One start in flight per group: a pass starts one bead at most.
	passes := func() {
		for range 6 {
			must(t, d.Reconcile(ctx))
		}
	}
	started := func(want ...string) {
		t.Helper()
		if got := f.starts(); !slices.Equal(got, want) {
			t.Fatalf("started %v, want %v", got, want)
		}
	}
	// held is the one wait told of the bead for its stage's max.
	held := func(id string) string {
		t.Helper()
		var reasons []string
		for _, e := range eventKinds(t, s, id, "group_wait") {
			if e.Data["holds"] == "stage" {
				reasons = append(reasons, e.Data["reason"].(string))
			}
		}
		if len(reasons) != 1 {
			t.Fatalf("stage waits of %s = %q, want one", id, reasons)
		}
		return reasons[0]
	}

	passes()
	started(other, api1, web1)
	if got, want := held(api2), "approved in api takes 1 at once (flow line), held by "+api1; got != want {
		t.Errorf("reason = %q, want %q", got, want)
	}
	held(web2)

	// api takes two of its own; web still the flow's one.
	_, err = s.RecordPack(ctx, store.PackImport{Pack: "starter", Depot: "api", Source: "embedded in yardr test",
		Max: map[string]int{"approved": 2}, Objects: []store.PackObject{{Kind: "flow", Name: "line"}}}, true, "me")
	must(t, err)
	passes()
	started(other, api1, web1, api2)
	held(web2)
	api3 := bead("api", "approved")
	passes()
	started(other, api1, web1, api2)
	if got, want := held(api3), "approved in api takes 2 at once (the depot's --max on line starter), held by "+api1+", "+api2; got != want {
		t.Errorf("reason = %q, want %q", got, want)
	}

	// The place web1 leaves is web2's, and no other depot's.
	_, err = s.Done(ctx, web1, "done", "", store.Expect{}, "me")
	must(t, err)
	passes()
	started(other, api1, web1, api2, web2)
}
