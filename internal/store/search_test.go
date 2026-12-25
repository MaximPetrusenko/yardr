package store_test

import (
	"context"
	"fmt"
	"slices"
	"testing"

	bolt "go.etcd.io/bbolt"

	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/storetest"
)

// The beads come in the order the words answer them: the whole id, the end of
// an id, then the title's start, the start of a word in it, inside a word and
// the other fields; of equals the open before the closed, then the latest
// changed. The depots, lines and crew are found by name, and what is no work
// is not found.
func TestSearchOrder(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, own := storetest.NewOwned(t)
	do := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"walled-garden", "shed"} {
		do(st.PutDepot(ctx, store.Depot{Name: name, Kind: store.DepotDir, Path: t.TempDir()}, "jo"))
	}
	flow, err := store.ParseFlow("new -> done\ndone terminal\n")
	do(err)
	flow.Name = "drywall"
	_, err = st.PutFlow(ctx, *flow, "jo")
	do(err)
	do(st.SetFlowPointer(ctx, "shed", "", "drywall", "jo"))
	_, err = st.PutCrew(ctx, store.CrewMember{Name: "wallace", Runner: "manual"}, "jo")
	do(err)
	_, err = st.Remember(ctx, store.NewMemory{Title: "The wall is damp", Body: "wall"}, "jo")
	do(err)
	depot := "walled-garden"
	for _, b := range []store.NewBead{
		{ID: "yd-field", Title: "Water the roses", Depot: depot},
		{ID: "yd-label", Title: "Water the lawn", Labels: []string{"wall-side"}},
		{ID: "yd-inside", Title: "Order drywall"},
		{ID: "yd-word", Title: "Paint the wall"},
		{ID: "yd-past", Title: "Wall of last year"},
		{ID: "yd-start", Title: "Wall paint"},
		{ID: "yd-later", Title: "WALL ties"},
		{ID: "yd-drywall", Title: "Something else"},
	} {
		_, err := st.CreateBead(ctx, b, "jo")
		do(err)
	}
	_, err = st.CloseBead(ctx, "yd-past", "done", store.Expect{}, "jo")
	do(err)

	ids := func(words, viewer string) ([]string, *store.SearchResult) {
		t.Helper()
		res, err := st.Search(ctx, words, true, true, viewer)
		do(err)
		out := []string{}
		for _, b := range res.Beads {
			out = append(out, b.ID)
		}
		return out, res
	}
	for _, c := range []struct {
		words string
		want  []string
	}{
		{"wall", []string{"yd-drywall", "yd-later", "yd-start", "yd-past", "yd-word", "yd-inside", "yd-label", "yd-field"}},
		{"YD-Word", []string{"yd-word"}},
		{"yd-w", []string{"yd-word"}},
		{"ord", []string{"yd-word", "yd-inside"}},
		// Two characters are not enough for the end of an id to count.
		{"rd", []string{"yd-inside", "yd-word", "yd-field"}},
		{"wall p", []string{"yd-start", "yd-word", "yd-past"}},
		{"paint  WALL", []string{"yd-start", "yd-word"}},
		{"wall shed", []string{}},
		{"journal", []string{}},
		{" \t", []string{}},
	} {
		if got, _ := ids(c.words, ""); !slices.Equal(got, c.want) {
			t.Errorf("%q finds %v, want %v", c.words, got, c.want)
		}
	}
	_, res := ids("wall", "")
	if want := []store.FoundName{{Name: "walled-garden"}}; !slices.Equal(res.Depots, want) {
		t.Errorf("the depots are %v, want %v", res.Depots, want)
	}
	if want := []store.FoundLine{{Name: "drywall", Depot: "shed"}}; !slices.Equal(res.Lines, want) {
		t.Errorf("the lines are %v, want %v", res.Lines, want)
	}
	if want := []store.FoundName{{Name: "wallace"}}; !slices.Equal(res.Crew, want) {
		t.Errorf("the crew is %v, want %v", res.Crew, want)
	}
	if got := res.Beads[7]; got != (store.FoundBead{ID: "yd-field", Title: "Water the roses", Depot: depot, Stage: "new", Type: "task", Status: "open"}) {
		t.Errorf("the last bead is %+v", got)
	}

	// The best twelve are told and the rest counted.
	for i := range 13 {
		_, err := st.CreateBead(ctx, store.NewBead{Title: fmt.Sprintf("Wall %d", i)}, "jo")
		do(err)
	}
	if got, res := ids("wall", ""); len(got) != store.SearchBeads || got[0] != "yd-drywall" || res.More != 21-store.SearchBeads || res.Cut {
		t.Errorf("wall finds %v and %d more, cut %v, want 21 in all", got, res.More, res.Cut)
	}

	// A bead the viewer may not see is not there, and not in the count.
	own.SetPolicy(policyFunc(func(ctx context.Context, tx *bolt.Tx, actor string, act store.Action, obj store.Object) error {
		if act == store.ActSee && actor == "sam" && obj.Name == "yd-drywall" {
			return store.ErrNotFound
		}
		return store.CorePolicy.May(ctx, tx, actor, act, obj)
	}))
	if got, res := ids("wall", "sam"); slices.Contains(got, "yd-drywall") || res.More != 20-store.SearchBeads {
		t.Errorf("sam finds %v and %d more, want 20 in all without yd-drywall", got, res.More)
	}
	if got, _ := ids("yd-drywall", "sam"); len(got) != 0 {
		t.Errorf("sam finds %v by the hidden id", got)
	}
}
