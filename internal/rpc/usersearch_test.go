package rpc

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"yardr.dev/yardr/internal/store"
)

// searchAs is what the device with token finds, by id, with the answer.
func searchAs(t *testing.T, y *secretYard, token, body string) ([]string, store.SearchResult) {
	t.Helper()
	raw := call(t, y.h, token, "Search", body)
	var reply struct {
		Result *store.SearchResult `json:"result"`
	}
	if err := json.Unmarshal([]byte(raw), &reply); err != nil || reply.Result == nil {
		t.Fatalf("Search %s = %s (%v)", body, raw, err)
	}
	ids := []string{}
	for _, b := range reply.Result.Beads {
		ids = append(ids, b.ID)
	}
	return ids, *reply.Result
}

// A device finds only by what its user is told: by nothing of a note that is
// held from them, of a note on a page they may not read, of a note past the
// ones Bead tells, or of an ask, neither as a bead, nor in the order, nor in
// a count. Memories, journals and pages are not found, the lines are an
// operator's, and the words stand in no log and no event.
func TestUserSearchFindsOnlyWhatIsTold(t *testing.T) {
	t.Parallel()
	y := newSecretYard(t)
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"yd-held", "yd-source", "yd-long"} {
		_, err := y.st.CreateBead(ctx, store.NewBead{ID: id, Title: "Water the lawn"}, "jo")
		must(err)
	}
	must(y.st.AddNote(ctx, "yd-held", "this yard could not take the branch: zebra is checked out at /srv/zebra", "yard"))
	html, err := y.st.PutBlob(ctx, []byte("<!doctype html><title>Zebra</title><h1>Zebra</h1>"))
	must(err)
	page, err := y.st.PublishPage(ctx, store.NewPage{Title: "Zebra report", For: "jo", FromBead: "yd-source", Note: "zebra",
		Files: []store.BlobFile{{Hash: html.Hash, Name: "zebra.html"}}}, "jo")
	must(err)
	must(y.st.AddNote(ctx, "yd-long", "the giraffe came first", "jo"))
	for range maxBeadNotes {
		must(y.st.AddNote(ctx, "yd-long", "and then nothing", "jo"))
	}
	_, err = y.st.Remember(ctx, store.NewMemory{Title: "Zebra habits", Body: "zebra"}, "jo")
	must(err)
	_, err = y.st.Journal(ctx, "yardmaster", store.NoteJournal, "zebra seen", "yardmaster")
	must(err)
	must(y.st.PutDepot(ctx, store.Depot{Name: "shed", Kind: store.DepotDir, Path: t.TempDir()}, "jo"))
	flow, err := store.ParseFlow("new -> done\ndone terminal\n")
	must(err)
	flow.Name = "shedline"
	_, err = y.st.PutFlow(ctx, *flow, "jo")
	must(err)
	must(y.st.SetFlowPointer(ctx, "shed", "", "shedline", "jo"))

	for _, c := range []struct {
		words   string
		jo, sam []string
	}{
		{"zebra", []string{"yd-held"}, []string{}},
		{"could not take", []string{"yd-held"}, []string{"yd-held"}},
		{"operator's to read", []string{}, []string{"yd-held"}},
		{"published version", []string{"yd-source"}, []string{}},
		{"giraffe", []string{}, []string{}},
		{"key settings", []string{}, []string{}},
	} {
		for who, token := range map[string]string{"jo": y.jo, "sam": y.sam} {
			want := c.jo
			if who == "sam" {
				want = c.sam
			}
			body, _ := json.Marshal(map[string]any{"words": c.words, "full": true, "all": true})
			got, res := searchAs(t, y, token, string(body))
			if !slices.Equal(got, want) || res.More != 0 || res.Cut {
				t.Errorf("%s finds %v by %q and %d more, cut %v, want %v", who, got, c.words, res.More, res.Cut, want)
			}
		}
	}
	if ids, err := y.st.Search(ctx, "giraffe", true, true, ""); err != nil || len(ids.Beads) != 1 {
		t.Errorf("the yard itself finds %+v by the oldest note (%v), want its bead", ids, err)
	}
	_, err = y.st.SharePage(ctx, page.Bead.ID, true, "jo")
	must(err)
	if got, _ := searchAs(t, y, y.sam, `{"words":"published version","full":true}`); !slices.Equal(got, []string{"yd-source"}) {
		t.Errorf("sam finds %v by the note on a page shared with them, want yd-source", got)
	}

	// A held match changes no count and no place among beads that do match.
	for i := range 13 {
		_, err := y.st.CreateBead(ctx, store.NewBead{Title: fmt.Sprintf("Order %d", i), Body: "a zebra crossing"}, "jo")
		must(err)
	}
	quick, _ := searchAs(t, y, y.sam, `{"words":"zebra"}`)
	full, res := searchAs(t, y, y.sam, `{"words":"zebra","full":true}`)
	if len(quick) != 0 || len(full) != store.SearchBeads || slices.Contains(full, "yd-held") || res.More != 1 {
		t.Errorf("sam finds %v at once and %v and %d more in full, want the 13 crossings", quick, full, res.More)
	}
	if _, res := searchAs(t, y, y.jo, `{"words":"zebra","full":true}`); res.More != 2 {
		t.Errorf("jo is told of %d more, want 2, the held note's bead among them", res.More)
	}

	if _, res := searchAs(t, y, y.jo, `{"words":"shed"}`); !slices.Equal(res.Lines, []store.FoundLine{{Name: "shedline", Depot: "shed"}}) || len(res.Depots) != 1 {
		t.Errorf("jo finds the lines %v and depots %v by shed", res.Lines, res.Depots)
	}
	if _, res := searchAs(t, y, y.sam, `{"words":"shed"}`); len(res.Lines) != 0 || len(res.Depots) != 1 {
		t.Errorf("sam finds the lines %v and depots %v by shed, want the depot alone", res.Lines, res.Depots)
	}
	if got := call(t, y.h, y.sam, "Search", `{"words":"zebra","full":true,"viewer":"jo"}`); !strings.Contains(got, "this device calls as sam") {
		t.Errorf("sam's device searching as jo is answered %s", got)
	}

	head, err := y.st.Head(ctx)
	must(err)
	y.log.Reset()
	searchAs(t, y, y.sam, `{"words":"okapi","full":true}`)
	call(t, y.h, y.sam, "Search", `{"words":["okapi"]}`)
	if strings.Contains(y.log.String(), "okapi") {
		t.Errorf("the words stand in the log: %s", y.log)
	}
	if now, err := y.st.Head(ctx); err != nil || now != head {
		t.Errorf("a search wrote %d events (%v)", now-head, err)
	}
}
