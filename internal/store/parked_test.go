package store_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	bolt "go.etcd.io/bbolt"

	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/storetest"
)

// parkedFlow: building is an agent's; ready ends by the outcome done, and
// review by a finish and a send back; siding has two ways out and names no
// outcome, so it offers its moves.
const parkedFlow = `
backlog  -> building | siding
siding   -> ready | review
building -> ready on done
ready    -> review on done | backlog
review   -> merged on done | ready on changes
merged terminal
`

// parkedYard is a yard whose depot shop follows parkedFlow. ada, hal and eve
// are its users, ada the operator. The manual group people (ada and hal)
// works backlog and ready, solo (ada alone) review, and crowd, which lists
// nobody, siding; an agent group works building. One bead stands in each
// stage, made in this order, oldest first, and a crew journal, which is no
// work, in ready after them: it never stands in a queue.
func parkedYard(t *testing.T) (store.API, *store.Store, context.Context) {
	t.Helper()
	s, own := storetest.NewOwned(t)
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	_, err := s.AddUser(ctx, "ada", "ada")
	must(err)
	must(s.SetSetting(ctx, store.OperatorSetting, "ada", "ada"))
	for _, u := range []string{"hal", "eve"} {
		_, err := s.AddUser(ctx, u, "ada")
		must(err)
	}
	must(s.PutDepot(ctx, store.Depot{Name: "shop", Base: "origin/main"}, "ada"))
	putFlow(t, s, "shop", "", parkedFlow)
	must(s.PutGroup(ctx, store.Group{Name: "builders", Runner: "herdr"}, "ada"))
	must(s.PutGroup(ctx, store.Group{Name: "people", Runner: "manual", Members: []string{"ada", "hal"}}, "ada"))
	must(s.PutGroup(ctx, store.Group{Name: "solo", Runner: "manual", Members: []string{"ada"}}, "ada"))
	must(s.PutGroup(ctx, store.Group{Name: "crowd", Runner: "manual"}, "ada"))
	for stage, group := range map[string]string{"backlog": "people", "building": "builders", "ready": "people", "review": "solo", "siding": "crowd"} {
		_, err := s.AddRoute(ctx, store.Route{Stage: stage, Group: group}, "ada")
		must(err)
	}
	for _, nb := range []store.NewBead{
		{ID: "pk-ready", Title: "Publish the autumn notes", Stage: "ready"},
		{ID: "pk-backlog", Title: "Sort the cupboard", Stage: "backlog"},
		{ID: "pk-building", Title: "Build the demo", Stage: "building"},
		{ID: "pk-siding", Title: "Tidy the small ones", Stage: "siding"},
		{ID: "pk-review", Title: "Check the tidied ones", Stage: "review"},
		{ID: "pk-journal", Title: "A crew journal", Type: store.TypeJournal, Stage: "ready"},
	} {
		nb.Depot = "shop"
		_, err := s.CreateBead(ctx, nb, "ada")
		must(err)
	}
	return s, own, ctx
}

// waitingIDs are the beads of the reader's queue, in its order.
func waitingIDs(t *testing.T, s store.API, ctx context.Context, name string, viewer ...string) []string {
	t.Helper()
	rows, err := s.Waiting(ctx, name, name, viewer...)
	if err != nil {
		t.Fatalf("Waiting(%s): %v", name, err)
	}
	ids := []string{}
	for _, r := range rows {
		ids = append(ids, r.Bead)
	}
	return ids
}

func parkedSidingOutsideYard(t *testing.T) (store.API, context.Context) {
	t.Helper()
	s, _ := storetest.NewOwned(t)
	ctx := context.Background()
	for _, u := range []string{"ada", "eve"} {
		if _, err := s.AddUser(ctx, u, "ada"); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.SetSetting(ctx, store.OperatorSetting, "ada", "ada"); err != nil {
		t.Fatal(err)
	}
	if err := s.PutDepot(ctx, store.Depot{Name: "shop", Base: "origin/main"}, "ada"); err != nil {
		t.Fatal(err)
	}
	putFlow(t, s, "shop", "", "backlog -> siding | outside\nsiding -> merged\noutside -> merged\nmerged terminal")
	for _, g := range []store.Group{
		{Name: "siding", Runner: "manual", Members: []string{"ada"}, Config: map[string]any{"fold": 4}},
		{Name: "outside", Runner: "manual", Config: map[string]any{"outside": true}},
	} {
		if err := s.PutGroup(ctx, g, "ada"); err != nil {
			t.Fatal(err)
		}
		if _, err := s.AddRoute(ctx, store.Route{Stage: g.Name, Group: g.Name}, "ada"); err != nil {
			t.Fatal(err)
		}
		if _, err := s.CreateBead(ctx, store.NewBead{ID: "pk-" + g.Name + "-test", Title: g.Name, Depot: "shop", Stage: g.Name}, "ada"); err != nil {
			t.Fatal(err)
		}
	}
	return s, ctx
}

// sameBeads reports whether got and want name the same beads, in any order:
// a note or an ask changes a bead and with it the place it has in the queue.
func sameBeads(got, want []string) bool {
	return slices.Equal(slices.Sorted(slices.Values(got)), slices.Sorted(slices.Values(want)))
}

// Waiting is the beads parked in a person's manual stages, and the moves
// they have: a bead past its flow's first stage, in a stage a manual group
// works, the person one of its members where it lists any, longest waiting
// first, each row read at the bead's revision.
func TestWaitingStandsTheParkedBeads(t *testing.T) {
	t.Parallel()
	s, _, ctx := parkedYard(t)

	// The backlog, where beads start, never stands, though people works it;
	// building is an agent's. ada is one of people and the one of solo.
	if got, want := waitingIDs(t, s, ctx, "ada"), []string{"pk-ready", "pk-siding", "pk-review"}; !slices.Equal(got, want) {
		t.Fatalf("ada's queue = %v, want %v", got, want)
	}
	// hal is no member of solo; eve is of neither, and a group that lists
	// nobody is anyone's.
	if got, want := waitingIDs(t, s, ctx, "hal"), []string{"pk-ready", "pk-siding"}; !slices.Equal(got, want) {
		t.Fatalf("hal's queue = %v, want %v", got, want)
	}
	if got, want := waitingIDs(t, s, ctx, "eve"), []string{"pk-siding"}; !slices.Equal(got, want) {
		t.Fatalf("eve's queue = %v, want %v", got, want)
	}

	// The row says where the bead stands and what to name in a move.
	rows, err := s.Waiting(ctx, "ada", "ada")
	if err != nil {
		t.Fatal(err)
	}
	ready, err := s.GetBead(ctx, "pk-ready")
	if err != nil {
		t.Fatal(err)
	}
	r := rows[0]
	if r.Bead != "pk-ready" || r.Title != "Publish the autumn notes" || r.Depot != "shop" || r.Stage != "ready" || r.Group != "people" ||
		!r.Since.Equal(ready.UpdatedAt) || r.Revision != ready.Revision || r.FlowError != "" || r.TemplateError != "" {
		t.Errorf("ada's first row = %+v, want pk-ready in ready, worked by people, since %v at revision %s", r, ready.UpdatedAt, ready.Revision)
	}
	if got, want := r.Actions, []store.Move{{Kind: store.MoveDone, Label: "done: move to review", Outcome: "done", To: "review"}}; !slices.Equal(got, want) {
		t.Errorf("ready's moves = %+v, want %+v", got, want)
	}
	// The labels are review's: a finish closes the bead, an earlier stage
	// needs a note, and a stage that names no outcome offers its moves.
	if got, want := rows[2].Actions, []store.Move{
		{Kind: store.MoveDone, Label: "done: finish as merged (closes the bead)", Outcome: "done", To: "merged", Terminal: true},
		{Kind: store.MoveDone, Label: "changes: send back to ready (note required)", Outcome: "changes", To: "ready", NoteRequired: true},
	}; !slices.Equal(got, want) {
		t.Errorf("review's moves = %+v, want %+v", got, want)
	}
	if got, want := rows[1].Actions, []store.Move{
		{Kind: store.MoveAdvance, Label: "Move to ready", To: "ready"},
		{Kind: store.MoveAdvance, Label: "Move to review", To: "review"},
	}; !slices.Equal(got, want) {
		t.Errorf("siding's moves = %+v, want %+v", got, want)
	}

	// Longest waiting first: a change to the oldest bead puts it last, and
	// its row is read at the revision the change made.
	if err := s.AddNote(ctx, "pk-ready", "checked the proofs", "hal"); err != nil {
		t.Fatal(err)
	}
	if got, want := waitingIDs(t, s, ctx, "ada"), []string{"pk-siding", "pk-review", "pk-ready"}; !slices.Equal(got, want) {
		t.Errorf("ada's queue after a note = %v, want %v", got, want)
	}
	if ready, err = s.GetBead(ctx, "pk-ready"); err != nil {
		t.Fatal(err)
	}
	if rows, err = s.Waiting(ctx, "ada", "ada"); err != nil || rows[2].Revision != ready.Revision || !rows[2].Since.Equal(ready.UpdatedAt) {
		t.Errorf("the row after a note is %+v (%v), want revision %s since %v", rows[2], err, ready.Revision, ready.UpdatedAt)
	}

	// A bead leaves the queue as it leaves its stage, or ends.
	if _, err := s.AdvanceNote(ctx, "pk-review", "merged", "", store.Expect{}, "ada"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AdvanceNote(ctx, "pk-siding", "ready", "", store.Expect{}, "ada"); err != nil {
		t.Fatal(err)
	}
	if got := waitingIDs(t, s, ctx, "ada"); !sameBeads(got, []string{"pk-ready", "pk-siding"}) {
		t.Errorf("ada's queue after the moves = %v, want pk-ready and pk-siding, now both in ready", got)
	}
	if got := waitingIDs(t, s, ctx, "eve"); len(got) != 0 {
		t.Errorf("eve's queue after the siding bead moved on = %v, want none", got)
	}

	s2, ctx2 := parkedSidingOutsideYard(t)
	for _, who := range []string{"ada", "eve"} {
		got := waitingIDs(t, s2, ctx2, who)
		for _, bead := range []string{"pk-siding-test", "pk-outside-test"} {
			if slices.Contains(got, bead) {
				t.Errorf("%s's Waiting includes %s", who, bead)
			}
		}
	}

	// An accepted issue reaches backlog after triage. Only the group's
	// queue switch keeps it out of Waiting, and its members can still send it.
	putFlow(t, s, "shop", "issue", "triage -> backlog\nbacklog -> building\nbuilding -> merged\nmerged terminal")
	const issue = "pk-issue"
	if _, err := s.CreateBead(ctx, store.NewBead{ID: issue, Title: "Accepted", Depot: "shop", Type: "issue", Stage: "backlog"}, "ada"); err != nil {
		t.Fatal(err)
	}
	if got := waitingIDs(t, s, ctx, "ada"); !slices.Contains(got, issue) {
		t.Fatalf("Waiting before queue = %v, want %s", got, issue)
	}
	if _, err := s.SetGroup(ctx, "people", store.GroupEdit{Set: map[string]any{"queue": true}}, "ada"); err != nil {
		t.Fatal(err)
	}
	for _, who := range []string{"ada", "hal"} {
		if got := waitingIDs(t, s, ctx, who); slices.Contains(got, issue) {
			t.Errorf("%s's Waiting includes queued %s", who, issue)
		}
		if rows, err := s.WaitingOf(ctx, who, "ada"); err != nil || slices.ContainsFunc(rows, func(r store.WaitingBead) bool { return r.Bead == issue }) {
			t.Errorf("WaitingOf(%s) = %+v, %v, want queued %s left out", who, rows, err, issue)
		}
		if row, err := s.BeadMoves(ctx, issue, who, who); err != nil || row == nil || len(row.Actions) != 1 || row.Actions[0].To != "building" {
			t.Errorf("BeadMoves for %s = %+v, %v, want a move to building", who, row, err)
		}
	}
	if row, err := s.BeadMoves(ctx, issue, "eve", "eve"); err != nil || row != nil {
		t.Errorf("BeadMoves for non-member = %+v, %v, want none", row, err)
	}
	seq, err := s.AddAsk(ctx, issue, store.Ask{To: "ada", Question: "Which release?", Context: []string{"The issue was accepted."}}, "hal")
	if err != nil {
		t.Fatal(err)
	}
	if q, err := s.UserAsks(ctx, "ada", "ada"); err != nil || len(q.Open) != 1 || q.Open[0].Bead != issue || q.Open[0].Ask != seq {
		t.Errorf("ada's decisions = %+v, %v, want the ask on %s", q, err, issue)
	}
}

// A bead no flow governs has no first stage to stand past, and offers a move
// to every other stage a route works, as review does.
func TestWaitingBeadWithNoFlow(t *testing.T) {
	t.Parallel()
	s, _, ctx := parkedYard(t)
	if _, err := s.CreateBead(ctx, store.NewBead{ID: "pk-free", Title: "No depot", Stage: "ready"}, "ada"); err != nil {
		t.Fatal(err)
	}
	rows, err := s.Waiting(ctx, "hal", "hal")
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(rows, func(r store.WaitingBead) bool { return r.Bead == "pk-free" })
	if i < 0 {
		t.Fatalf("hal's queue = %+v, want the bead no flow governs", rows)
	}
	var moves []string
	for _, m := range rows[i].Actions {
		moves = append(moves, m.Label)
	}
	if want := []string{"Move to backlog", "Move to building", "Move to review", "Move to siding"}; !slices.Equal(moves, want) || rows[i].Depot != "" || rows[i].FlowError != "" {
		t.Errorf("the free bead's row = %+v, want %v and no depot", rows[i], want)
	}
}

// A bead that carries an open ask to the person stands among their
// decisions and never twice. Where another member is left to move it, the
// person's own answer, decline or putting aside the stage's own ask for the
// current stay takes it from their queue; any other ask, or an ask its asker
// took back, is no hand-on and leaves it in their queue with its moves. A sole
// member still moves it themselves, and an ask put aside leaves it standing.
// An ask the yard will take the default of is no wait: its bead keeps its row
// and its moves beside it, until the yard drops the default, and while one
// stands open the person's earlier part in the bead is not in.
func TestWaitingAnAskedBeadStandsAmongDecisionsAlone(t *testing.T) {
	t.Parallel()
	s, own, ctx := parkedYard(t)
	askBy := func(bead, to, asker string, d store.AskDefault) uint64 {
		t.Helper()
		seq, err := s.AddAsk(ctx, bead, store.Ask{Question: "Is it ready to go?", To: to, Context: []string{"the proofs are in."},
			Options: []store.AskOption{{Label: "Yes", Consequence: "it goes"}}, AskDefault: d}, asker)
		if err != nil {
			t.Fatal(err)
		}
		return seq
	}
	ask := func(bead, to, asker string) uint64 {
		t.Helper()
		return askBy(bead, to, asker, store.AskDefault{})
	}
	answer := func(bead string, a store.Answer, who string) {
		t.Helper()
		if err := s.AddAnswer(ctx, bead, a, who); err != nil {
			t.Fatal(err)
		}
	}
	queue := func(who string, want ...string) {
		t.Helper()
		if got := waitingIDs(t, s, ctx, who); !sameBeads(got, want) {
			t.Errorf("%s's queue = %v, want %v", who, got, want)
		}
	}
	inQueue := func(who, bead string) bool {
		t.Helper()
		return slices.Contains(waitingIDs(t, s, ctx, who), bead)
	}
	// ada has a plain ask on pk-ready: while open it is hers to answer, not a
	// bead to move. An ask to ada is no part of hal's.
	seq := ask("pk-ready", "ada", "hal")
	queue("ada", "pk-siding", "pk-review")
	queue("hal", "pk-ready", "pk-siding")
	// Answered, a plain ask is not the stage's own ask: pk-ready stays in
	// ada's queue with its moves, and DecidedAsk.StageAsk is false.
	answer("pk-ready", store.Answer{Ask: seq, Option: 1}, "ada")
	queue("ada", "pk-ready", "pk-siding", "pk-review")
	queue("hal", "pk-ready", "pk-siding")
	moves := []store.Move{{Kind: store.MoveDone, Label: "done: move to review", Outcome: "done", To: "review"}}
	if row, err := s.BeadMoves(ctx, "pk-ready", "ada", "ada", "ada"); err != nil || row == nil || !slices.Equal(row.Actions, moves) {
		t.Errorf("BeadMoves(pk-ready, ada) after plain ask = %+v, %v, want %+v", row, err, moves)
	}
	if q, err := s.UserAsks(ctx, "ada", "ada"); err != nil {
		t.Fatal(err)
	} else if i := slices.IndexFunc(q.Decided, func(d store.DecidedAsk) bool { return d.Bead == "pk-ready" && d.Ask == seq }); i < 0 || q.Decided[i].StageAsk {
		t.Errorf("plain decided ask in UserAsks = %+v, want StageAsk false", q.Decided)
	}
	// solo lists ada alone, so no other member is left: an ask open on its
	// bead takes it from her queue, put aside it stands while the question
	// sleeps, and answered she moves it herself.
	seq = ask("pk-review", "ada", "hal")
	queue("ada", "pk-ready", "pk-siding")
	answer("pk-review", store.Answer{Ask: seq, Later: true}, "ada")
	queue("ada", "pk-ready", "pk-siding", "pk-review")
	// (Another asker: the one who put the first aside writing on the bead
	// again would bring it back.)
	seq = ask("pk-review", "ada", "eve")
	queue("ada", "pk-ready", "pk-siding")
	answer("pk-review", store.Answer{Ask: seq, Option: 1}, "ada")
	queue("ada", "pk-ready", "pk-siding", "pk-review")

	// An ask the yard will take the default of is no wait: the bead keeps its
	// row, with its moves, beside it, as the web's waits lists it, where a plain
	// ask beside it still takes the bead out and one taken back leaves it in.
	if err := s.SetSetting(ctx, store.AskDefaultsSetting, "on", "ada"); err != nil {
		t.Fatal(err)
	}
	by := time.Now().Add(2 * time.Hour).UTC().Truncate(time.Second)
	due := store.AskDefault{Default: []int{1}, By: &by}
	// hal's row of the bead, from Waiting and from BeadMoves, which give the same.
	rowOf := func(bead string) (listed, one *store.WaitingBead) {
		t.Helper()
		rows, err := s.Waiting(ctx, "hal", "hal")
		if err != nil {
			t.Fatal(err)
		}
		if i := slices.IndexFunc(rows, func(r store.WaitingBead) bool { return r.Bead == bead }); i >= 0 {
			listed = &rows[i]
		}
		if one, err = s.BeadMoves(ctx, bead, "hal", "hal", "hal"); err != nil {
			t.Fatal(err)
		}
		return listed, one
	}
	wantRow := func(bead, when string) {
		t.Helper()
		listed, one := rowOf(bead)
		if listed == nil || one == nil || !slices.Equal(listed.Actions, moves) || !slices.Equal(one.Actions, moves) {
			t.Errorf("%s: hal's row of %s is %+v and BeadMoves has %+v, want the row with %+v", when, bead, listed, one, moves)
		}
	}
	wantNone := func(bead, when string) {
		t.Helper()
		if listed, one := rowOf(bead); listed != nil || one != nil {
			t.Errorf("%s: hal's row of %s is %+v and BeadMoves has %+v, want none", when, bead, listed, one)
		}
	}
	if _, err := s.CreateBead(ctx, store.NewBead{ID: "pk-quiet", Title: "One quiet ask", Depot: "shop", Stage: "ready"}, "ada"); err != nil {
		t.Fatal(err)
	}
	askBy("pk-quiet", "hal", "eve", due)
	wantRow("pk-quiet", "with the yard to take the default")
	if !inQueue("ada", "pk-quiet") {
		t.Error("ada, who was asked nothing, lost the bead with the quiet ask from her queue")
	}
	plain := ask("pk-quiet", "hal", "eve")
	wantNone("pk-quiet", "with a plain ask beside it")
	if err := s.TakeBackAsk(ctx, "pk-quiet", plain, "asked in error", "eve"); err != nil {
		t.Fatal(err)
	}
	wantRow("pk-quiet", "with the plain ask taken back")

	// Give ready a stage ask template (input with move: none so answers record
	// without leaving the stage) for the hand-on cases below.
	const readyStageAsk = "Check ready.\n\n## Ask\nkind: input\nquestion: Is it ready to go?\ncontext:\n- the proofs are in.\nmove: none\n"
	if _, err := s.PutStageFile(ctx, "shop", "ready", readyStageAsk, "", "ada", true); err != nil {
		t.Fatal(err)
	}
	// stageAskForHal creates bead in ready, takes back ada's stage ask so ada
	// stays the other member left to move it, and returns hal's open stage ask.
	stageAskForHal := func(bead, title string) uint64 {
		t.Helper()
		if _, err := s.CreateBead(ctx, store.NewBead{ID: bead, Title: title, Depot: "shop", Stage: "ready"}, "ada"); err != nil {
			t.Fatal(err)
		}
		var adaSeq, halSeq uint64
		for _, r := range stageAsks(t, s, bead) {
			if r.State != store.AskOpen || r.Ask.Stage != "ready" {
				continue
			}
			switch r.Ask.To {
			case "ada":
				adaSeq = r.Note.Seq
			case "hal":
				halSeq = r.Note.Seq
			}
		}
		if adaSeq == 0 || halSeq == 0 {
			t.Fatalf("%s: stage asks ada=%d hal=%d, want both", bead, adaSeq, halSeq)
		}
		if err := s.TakeBackAsk(ctx, bead, adaSeq, "handing to hal first", "ada"); err != nil {
			t.Fatal(err)
		}
		return halSeq
	}

	// What the person did with the stage's own ask decides whether their part
	// is in. Answering it, declining it and putting it aside are: ada is the
	// member left to move the bead. Taking it back is nobody's answer, though
	// UserAsks lists it among the decided: hal never took part, and the bead
	// stays in his queue as it does in ada's.
	for _, c := range []struct {
		way  string
		deal func(bead string, seq uint64)
		kept bool // the bead stays in hal's queue
	}{
		{"answered", func(bead string, seq uint64) { answer(bead, store.Answer{Ask: seq, Words: "ready"}, "hal") }, false},
		{"put aside", func(bead string, seq uint64) { answer(bead, store.Answer{Ask: seq, Later: true}, "hal") }, false},
		{"declined", func(bead string, seq uint64) {
			answer(bead, store.Answer{Ask: seq, Decline: true, Words: "not mine"}, "hal")
		}, false},
		{"taken back", func(bead string, seq uint64) {
			if err := s.TakeBackAsk(ctx, bead, seq, "asked in error", "ada"); err != nil {
				t.Fatal(err)
			}
		}, true},
	} {
		bead := "pk-" + strings.ReplaceAll(c.way, " ", "-")
		seq := stageAskForHal(bead, "One "+c.way)
		if inQueue("hal", bead) || !inQueue("ada", bead) {
			t.Errorf("%s: with the stage ask open, hal's queue holds it = %v and ada's = %v, want the first not and the second", c.way, inQueue("hal", bead), inQueue("ada", bead))
		}
		c.deal(bead, seq)
		if got := inQueue("hal", bead); got != c.kept {
			t.Errorf("%s: hal's queue holds the bead = %v, want %v", c.way, got, c.kept)
		}
		if !inQueue("ada", bead) {
			t.Errorf("%s: ada, who did not answer, lost the bead from her queue", c.way)
		}
		if q, err := s.UserAsks(ctx, "hal", "hal"); err != nil {
			t.Fatal(err)
		} else if i := slices.IndexFunc(q.Decided, func(d store.DecidedAsk) bool { return d.Bead == bead && d.Ask == seq }); i < 0 || !q.Decided[i].StageAsk {
			t.Errorf("%s: stage ask in hal's UserAsks = %+v, want StageAsk true", c.way, q.Decided)
		}
	}

	// Leaving ready and re-entering starts a new stay: the earlier stay's
	// answered stage ask no longer counts as part in, and its StageAsk is false.
	if _, err := s.Advance(ctx, "pk-answered", "review", store.Expect{}, "ada"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Advance(ctx, "pk-answered", "ready", store.Expect{}, "ada"); err != nil {
		t.Fatal(err)
	}
	for _, r := range stageAsks(t, s, "pk-answered") {
		if r.State == store.AskOpen {
			if err := s.TakeBackAsk(ctx, "pk-answered", r.Note.Seq, "skip new stay ask", "ada"); err != nil {
				t.Fatal(err)
			}
		}
	}
	if !inQueue("hal", "pk-answered") {
		t.Error("pk-answered on a new stay in ready is still missing from hal's queue")
	}
	if q, err := s.UserAsks(ctx, "hal", "hal"); err != nil {
		t.Fatal(err)
	} else {
		for _, d := range q.Decided {
			if d.Bead == "pk-answered" && d.State == store.AskAnswered.String() && d.StageAsk {
				t.Errorf("earlier stay's answered stage ask still has StageAsk true: %+v", d)
			}
		}
	}

	// While an ask stands open the bead is theirs to answer, so the part hal took
	// in the stage ask is not in, as the web's waits has it. With ada the other
	// member left, his answer to the stage ask takes the bead from him, a quiet
	// ask after it brings it back, and his answer to that takes it from him again.
	partSeq := stageAskForHal("pk-part", "One answered, one quiet")
	answer("pk-part", store.Answer{Ask: partSeq, Words: "ready"}, "hal")
	wantNone("pk-part", "with his stage-ask answer in")
	again := askBy("pk-part", "hal", "eve", due)
	wantRow("pk-part", "with a quiet ask open after his stage-ask answer")
	answer("pk-part", store.Answer{Ask: again, Option: 1}, "hal")
	wantNone("pk-part", "with the quiet ask answered too")

	// The operator turns defaults off, and that write drops the rows, which makes
	// the ask a plain wait: the rows Waiting kept before it, read here as a
	// client holds them, are not served after it. It drops a second row too, the
	// one of the ask hal answered, which answers nothing, so the pass has none
	// left to drop.
	wantRow("pk-quiet", "with the setting on, before it is switched off")
	if err := s.SetSetting(ctx, store.AskDefaultsSetting, "off", "ada"); err != nil {
		t.Fatal(err)
	}
	wantNone("pk-quiet", "after the default was dropped")
	pass, err := own.FireTimers(ctx, by.Add(time.Minute))
	if err != nil || pass.Dropped != 0 {
		t.Fatalf("FireTimers with the setting off = %+v, %v, want no row left to drop", pass, err)
	}
	if !inQueue("ada", "pk-quiet") {
		t.Error("ada, who was asked nothing, lost the bead whose default was dropped from her queue")
	}

	// Reported case: a manual group of one user and one crew member, a bead
	// parked in its stage, a non-stage ask to the user answered, and Waiting
	// for the user still gives the bead with its moves.
	if _, err := s.PutCrew(ctx, store.CrewMember{Name: "yardmaster", Runner: "herdr"}, "ada"); err != nil {
		t.Fatal(err)
	}
	if err := s.PutGroup(ctx, store.Group{Name: "decisions", Runner: "manual", Members: []string{"ada", "yardmaster"}}, "ada"); err != nil {
		t.Fatal(err)
	}
	putFlow(t, s, "shop", "design", "draft -> decide\ndecide -> approved on done | draft on changes\napproved terminal\n")
	if _, err := s.AddRoute(ctx, store.Route{Stage: "decide", Group: "decisions"}, "ada"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateBead(ctx, store.NewBead{ID: "pk-design", Title: "Design choices", Depot: "shop", Type: "design", Stage: "decide"}, "ada"); err != nil {
		t.Fatal(err)
	}
	qSeq := ask("pk-design", "ada", "yardmaster")
	answer("pk-design", store.Answer{Ask: qSeq, Option: 1}, "ada")
	wantDesignMoves := []store.Move{
		{Kind: store.MoveDone, Label: "done: finish as approved (closes the bead)", Outcome: "done", To: "approved", Terminal: true},
		{Kind: store.MoveDone, Label: "changes: send back to draft (note required)", Outcome: "changes", To: "draft", NoteRequired: true},
	}
	rows, err := s.Waiting(ctx, "ada", "ada")
	if err != nil {
		t.Fatal(err)
	}
	if i := slices.IndexFunc(rows, func(r store.WaitingBead) bool { return r.Bead == "pk-design" }); i < 0 || !slices.Equal(rows[i].Actions, wantDesignMoves) {
		t.Errorf("ada's Waiting for pk-design after content ask = %+v, want row with %+v", rows, wantDesignMoves)
	}
	if row, err := s.BeadMoves(ctx, "pk-design", "ada", "ada", "ada"); err != nil || row == nil || !slices.Equal(row.Actions, wantDesignMoves) {
		t.Errorf("ada's BeadMoves for pk-design = %+v, %v, want %+v", row, err, wantDesignMoves)
	}
}

// A bead that leaves a templated stage takes the stage asks still open on it
// back as it moves, and that is nobody's answer: in the next stage, worked by
// the same group, it waits in every member's queue. The rule that counted a
// taken-back ask as the person's own left it in nobody's, though nobody had
// answered anything.
func TestWaitingStageAsksTakenBackOnMoveAreNobodysAnswer(t *testing.T) {
	t.Parallel()
	s, ctx := stageAskYard(t, stageAskChoice)
	if _, err := s.AddRoute(ctx, store.Route{Stage: "approved", Group: "reviewers"}, "jo"); err != nil {
		t.Fatal(err)
	}
	b, err := s.CreateBead(ctx, store.NewBead{Title: "x", Depot: "web", Stage: "new"}, "me")
	if err != nil {
		t.Fatal(err)
	}
	// In review each member holds the stage ask, open: the bead is among
	// their decisions and in no queue.
	if b, err = s.Advance(ctx, b.ID, "review", store.Expect{}, "me"); err != nil {
		t.Fatal(err)
	}
	for _, who := range []string{"ada", "mckean"} {
		if got := waitingIDs(t, s, ctx, who); len(got) != 0 {
			t.Errorf("%s's queue in review = %v, want the bead among their decisions alone", who, got)
		}
	}
	// A hand move takes both asks back, the mover's own among them: neither
	// member answered.
	if b, err = s.Advance(ctx, b.ID, "approved", store.Expect{}, "ada"); err != nil {
		t.Fatal(err)
	}
	for _, r := range stageAsks(t, s, b.ID) {
		if r.State != store.AskTakenBack {
			t.Fatalf("the stage ask to %s is %s, want it taken back by the move", r.Ask.To, r.State)
		}
	}
	for _, who := range []string{"ada", "mckean"} {
		if got := waitingIDs(t, s, ctx, who); !slices.Equal(got, []string{b.ID}) {
			t.Errorf("%s's queue in approved = %v, want %s: nobody answered", who, got, b.ID)
		}
	}
}

// A held bead is a fault, to mend and not a move to make, and the web's
// waits keep it apart from the parked beads this call serves: a bead both
// parked and held stands nowhere here until it is released.
func TestWaitingAHeldBeadIsNotParked(t *testing.T) {
	t.Parallel()
	s, _, ctx := parkedYard(t)
	if _, err := s.SetHold(ctx, "pk-ready", true, store.Expect{}, "ada"); err != nil {
		t.Fatal(err)
	}
	if got := waitingIDs(t, s, ctx, "ada"); !sameBeads(got, []string{"pk-siding", "pk-review"}) {
		t.Fatalf("ada's queue with pk-ready held = %v, want pk-siding and pk-review", got)
	}
	if _, err := s.SetHold(ctx, "pk-ready", false, store.Expect{}, "ada"); err != nil {
		t.Fatal(err)
	}
	if got := waitingIDs(t, s, ctx, "ada"); !sameBeads(got, []string{"pk-ready", "pk-siding", "pk-review"}) {
		t.Errorf("ada's queue after the release = %v, want pk-ready back", got)
	}
}

// The viewer's sight bounds the queue, as it bounds every listing; the gate
// is the inbox's: the user reads their own, the operator anyone's.
func TestWaitingTheViewerAndTheGate(t *testing.T) {
	t.Parallel()
	s, own, ctx := parkedYard(t)
	own.SetPolicy(policyFunc(func(ctx context.Context, tx *bolt.Tx, actor string, act store.Action, obj store.Object) error {
		if act == store.ActSee && obj.Kind == store.KindBead && obj.Name == "pk-ready" && actor == "hal" {
			return errors.New("hidden from hal")
		}
		if act == store.ActSee && obj.Kind == store.KindBead && obj.Name == "pk-siding" && actor == "pk-building-building" {
			return errors.New("hidden from the builder")
		}
		return store.CorePolicy.May(ctx, tx, actor, act, obj)
	}))
	if got := waitingIDs(t, s, ctx, "hal", "hal"); !sameBeads(got, []string{"pk-siding"}) {
		t.Errorf("hal's queue as hal sees it = %v, want pk-siding", got)
	}
	if got := waitingIDs(t, s, ctx, "hal"); !sameBeads(got, []string{"pk-ready", "pk-siding"}) {
		t.Errorf("hal's queue as the yard sees it = %v, want pk-ready and pk-siding", got)
	}
	// The operator reads hal's queue; hal does not read ada's; a name that
	// is no user's is refused.
	if _, err := s.Waiting(ctx, "hal", "ada"); err != nil {
		t.Errorf("the operator reading hal's queue: %v", err)
	}
	if _, err := s.Waiting(ctx, "ada", "hal"); err == nil || !strings.Contains(err.Error(), "ada's inbox") {
		t.Errorf("hal reading ada's queue = %v, want it refused", err)
	}
	if _, err := s.Waiting(ctx, "ghost", "ghost"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("a queue for no user = %v, want not found", err)
	}

	// WaitingOf follows the same queue without granting its moves.
	want, err := s.Waiting(ctx, "hal", "ada", "ada")
	if err != nil || len(want) != 2 || want[0].Why != "member of people" || want[1].Why != "crowd lists no members: anyone's" {
		t.Fatalf("hal's Waiting = %+v, %v", want, err)
	}
	for i := range want {
		want[i].Actions = nil
	}
	check := func(ctx context.Context, actor string, rows []store.WaitingBead) {
		t.Helper()
		if got, err := s.WaitingOf(ctx, "hal", actor); err != nil || !reflect.DeepEqual(got, rows) {
			t.Errorf("WaitingOf(hal, %s) = %+v, %v, want %+v without actions", actor, got, err, rows)
		}
	}
	check(ctx, "ada", want)
	check(ctx, "hal", want[1:])
	if _, err := s.PutCrew(ctx, store.CrewMember{Name: "yardmaster", Runner: "herdr"}, "ada"); err != nil {
		t.Fatal(err)
	}
	for _, actor := range []string{"eve", "yardmaster"} {
		if _, err := s.WaitingOf(ctx, "hal", actor); err == nil || !strings.Contains(err.Error(), "only hal or the operator (ada) may read hal's Waiting; this is "+actor) {
			t.Errorf("%s reading hal's Waiting outside a pane = %v, want refusal", actor, err)
		}
	}

	// Each pane reads as itself, even when the command names hal.
	// Waiting still refuses the pane access to hal's moves.
	pane := store.WithCaller(ctx, os.Getpid())
	checkPane := func(rows []store.WaitingBead) {
		t.Helper()
		check(pane, "eve", rows)
		check(pane, "hal", rows)
		if _, err := s.Waiting(pane, "hal", "hal"); err == nil {
			t.Error("Waiting let a pane read as hal")
		}
	}
	if err := s.CrewStartedFor(ctx, "yardmaster", "", paneShell(t, "yardmaster")); err != nil {
		t.Fatal(err)
	}
	checkPane(want)
	if err := own.CrewStoppedFor(ctx, "yardmaster", "", "finished"); err != nil {
		t.Fatal(err)
	}
	sess, err := s.Claim(ctx, "pk-building", "builders", "building", "yard")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.MarkRunning(ctx, sess.ID, paneShell(t, "pk-building-building")); err != nil {
		t.Fatal(err)
	}
	checkPane(want[:1])
}

// Each depot's repository is read once for a call, however many of its
// beads wait, where NextStages for each would read it once a bead; and what
// the repository's flows make of a bead is told in its row: one in a stage
// its flow lacks is stranded, a fault, and is not there; one whose pinned
// flow the repository no longer carries stands with the reason and no
// move; and a stage whose ask template broke says so, where its ask would
// stand, and still moves by hand.
func TestWaitingReadsEachRepositoryOnce(t *testing.T) {
	t.Parallel()
	dir := gitRepo(t, map[string]string{
		".yardr/flows/default.flow": "backlog -> ready\nready -> old | merged\nold -> ready\nmerged terminal\n",
		".yardr/flows/alt.flow":     "backlog -> parked\nparked -> merged\nmerged terminal\n",
	})
	s, own := storetest.NewOwned(t)
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	_, err := s.AddUser(ctx, "ada", "ada")
	must(err)
	must(s.SetSetting(ctx, store.OperatorSetting, "ada", "ada"))
	must(s.PutDepot(ctx, store.Depot{Name: "shop", Path: dir, Base: "main"}, "ada"))
	must(s.PutGroup(ctx, store.Group{Name: "people", Runner: "manual", Members: []string{"ada"}}, "ada"))
	for _, stage := range []string{"backlog", "ready", "old", "parked"} {
		_, err := s.AddRoute(ctx, store.Route{Stage: stage, Group: "people"}, "ada")
		must(err)
	}
	const n = 5
	for i := range n {
		id := fmt.Sprintf("pk-r%d", i)
		_, err := s.CreateBead(ctx, store.NewBead{ID: id, Title: "ready " + id, Depot: "shop", Stage: "ready"}, "ada")
		must(err)
	}
	_, err = s.CreateBead(ctx, store.NewBead{ID: "pk-old", Title: "old", Depot: "shop", Stage: "old"}, "ada")
	must(err)
	_, err = s.CreateBead(ctx, store.NewBead{ID: "pk-pin", Title: "pinned", Depot: "shop", Stage: "parked",
		Metadata: map[string]any{"flow": "alt"}}, "ada")
	must(err)
	// One that waits in backlog and enters ready later, after the template
	// there breaks.
	_, err = s.CreateBead(ctx, store.NewBead{ID: "pk-new", Title: "new", Depot: "shop", Stage: "backlog"}, "ada")
	must(err)

	read := func() map[string]store.WaitingBead {
		t.Helper()
		before := own.RepoReads()
		rows, err := s.Waiting(ctx, "ada", "ada")
		if err != nil {
			t.Fatal(err)
		}
		if got := own.RepoReads() - before; got != 1 {
			t.Errorf("a queue of %d beads read the repository %d times, want once", len(rows), got)
		}
		byBead := map[string]store.WaitingBead{}
		for _, r := range rows {
			byBead[r.Bead] = r
		}
		return byBead
	}
	rows := read()
	if len(rows) != n+2 {
		t.Fatalf("the queue has %d beads, want the %d ready, the old and the pinned: %+v", len(rows), n, rows)
	}
	for _, r := range rows {
		if r.FlowError != "" || len(r.Actions) == 0 {
			t.Errorf("%s: flow error %q and %d moves, want its moves", r.Bead, r.FlowError, len(r.Actions))
		}
	}

	// The repository moves on: old is no stage of its flow, alt is gone, and
	// the ready template is broken for a bead that enters it now.
	must(os.Remove(filepath.Join(dir, ".yardr", "flows", "alt.flow")))
	commitFiles(t, dir, map[string]string{
		".yardr/flows/default.flow":     "backlog -> ready\nready -> merged\nmerged terminal\n",
		".yardr/flows/default/ready.md": "Ready.\n\n## Ask\nkind: chek\n",
	})
	_, err = s.AdvanceNote(ctx, "pk-new", "ready", "", store.Expect{}, "ada")
	must(err)
	rows = read()
	if _, stranded := rows["pk-old"]; stranded {
		t.Errorf("the queue holds pk-old, stranded in a stage its flow lacks: %+v", rows["pk-old"])
	}
	if pin := rows["pk-pin"]; !strings.Contains(pin.FlowError, "pins flow alt") || len(pin.Actions) != 0 || pin.Actions == nil {
		t.Errorf("the pinned bead's row = %+v, want its flow's error and an empty list of moves", pin)
	}
	if fresh := rows["pk-new"]; !strings.Contains(fresh.TemplateError, "ask line") || len(fresh.Actions) != 1 || fresh.Actions[0].Label != "done: finish as merged (closes the bead)" {
		t.Errorf("the bead that met the broken template = %+v, want the error and its move by hand", fresh)
	}
	if early := rows["pk-r0"]; early.TemplateError != "" || len(rows) != n+2 {
		t.Errorf("a bead that entered before the template broke = %+v in a queue of %d, want none of its error in a queue of %d", early, len(rows), n+2)
	}

	// A depot whose checkout cannot be read leaves its beads' flows unknown,
	// so none is known to be stranded or at its first stage: each stands with
	// the reason and no move, and the repository is still read once.
	depot, err := s.GetDepot(ctx, "shop")
	must(err)
	depot.Path = t.TempDir()
	must(s.PutDepot(ctx, *depot, "ada"))
	rows = read()
	if len(rows) != n+3 {
		t.Errorf("the queue has %d beads with the checkout unreadable, want all %d of the depot's", len(rows), n+3)
	}
	for _, r := range rows {
		if !strings.Contains(r.FlowError, "depot shop") || len(r.Actions) != 0 || r.Actions == nil {
			t.Errorf("%s with the checkout unreadable: flow error %q and moves %v, want the reason and an empty list", r.Bead, r.FlowError, r.Actions)
		}
	}
}

// BeadMoves reads one bead's moves for a person, serving a flow's first
// stage where Waiting leaves it out, and returning nil where the bead has
// no row for the person: non-member, hidden, open ask, held, closed,
// missing, or stranded. It reads only that bead's depot repository and
// keeps Waiting's inbox gate.
func TestBeadMovesFirstStageAndFilters(t *testing.T) {
	t.Parallel()
	s, own, ctx := parkedYard(t)

	// (a) First stage in a manual group: Waiting omits pk-backlog, BeadMoves
	// gives its moves to a member, and MoveBead makes one.
	if slices.Contains(waitingIDs(t, s, ctx, "ada"), "pk-backlog") {
		t.Fatal("Waiting includes first-stage bead pk-backlog")
	}
	row, err := s.BeadMoves(ctx, "pk-backlog", "ada", "ada", "ada")
	if err != nil {
		t.Fatalf("BeadMoves(pk-backlog, ada): %v", err)
	}
	if row == nil || row.Bead != "pk-backlog" || row.Stage != "backlog" || row.Group != "people" {
		t.Fatalf("BeadMoves(pk-backlog, ada) = %+v, want pk-backlog in backlog for people", row)
	}
	if want := []store.Move{
		{Kind: store.MoveAdvance, Label: "Move to building", To: "building"},
		{Kind: store.MoveAdvance, Label: "Move to siding", To: "siding"},
	}; !slices.Equal(row.Actions, want) {
		t.Errorf("pk-backlog moves = %+v, want %+v", row.Actions, want)
	}

	// (b) Non-member of the first stage's manual group: nil, and MoveBead refuses.
	if got, err := s.BeadMoves(ctx, "pk-backlog", "eve", "eve", "eve"); err != nil || got != nil {
		t.Errorf("BeadMoves(pk-backlog, eve) = %+v, %v; want nil, nil", got, err)
	}
	if _, err := s.MoveBead(ctx, "pk-backlog", "", "siding", "", row.Revision, "eve"); err == nil || !strings.Contains(err.Error(), "does not wait for eve") {
		t.Errorf("MoveBead(pk-backlog, eve) = %v, want refusal", err)
	}

	// (d) Open ask to the person on the first-stage bead: nil for them, still
	// offered to another member.
	seq, err := s.AddAsk(ctx, "pk-backlog", store.Ask{
		Question: "Send to siding?", To: "ada",
		Context: []string{"ready to route."},
		Options: []store.AskOption{{Label: "Yes", Consequence: "moves on"}},
	}, "hal")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := s.BeadMoves(ctx, "pk-backlog", "ada", "ada", "ada"); err != nil || got != nil {
		t.Errorf("BeadMoves(pk-backlog, ada) with open ask = %+v, %v; want nil, nil", got, err)
	}
	if got, err := s.BeadMoves(ctx, "pk-backlog", "hal", "hal", "hal"); err != nil || got == nil {
		t.Errorf("BeadMoves(pk-backlog, hal) with ask to ada = %+v, %v; want row", got, err)
	}
	if err := s.TakeBackAsk(ctx, "pk-backlog", seq, "not needed", "hal"); err != nil {
		t.Fatal(err)
	}

	// Now ada moves pk-backlog using its fresh BeadMoves revision.
	row, err = s.BeadMoves(ctx, "pk-backlog", "ada", "ada", "ada")
	if err != nil || row == nil {
		t.Fatalf("BeadMoves(pk-backlog, ada) after take-back = %+v, %v", row, err)
	}
	moved, err := s.MoveBead(ctx, "pk-backlog", "", "siding", "", row.Revision, "ada")
	if err != nil {
		t.Fatalf("MoveBead(pk-backlog, ada): %v", err)
	}
	if *moved != (store.MovedBead{Bead: "pk-backlog", Stage: "siding"}) {
		t.Errorf("MoveBead answered %+v, want pk-backlog in siding", moved)
	}

	// (c) Hidden bead: answers nil, never an error naming it.
	own.SetPolicy(policyFunc(func(ctx context.Context, tx *bolt.Tx, actor string, act store.Action, obj store.Object) error {
		if act == store.ActSee && obj.Kind == store.KindBead && obj.Name == "pk-ready" && actor == "hal" {
			return errors.New("hidden from hal")
		}
		return store.CorePolicy.May(ctx, tx, actor, act, obj)
	}))
	if got, err := s.BeadMoves(ctx, "pk-ready", "hal", "hal", "hal"); err != nil || got != nil {
		t.Errorf("BeadMoves on hidden bead = %+v, %v; want nil, nil", got, err)
	}
	// Missing and closed beads answer nil too.
	if got, err := s.BeadMoves(ctx, "pk-nope", "ada", "ada", "ada"); err != nil || got != nil {
		t.Errorf("BeadMoves on missing bead = %+v, %v; want nil, nil", got, err)
	}
	if _, err := s.AdvanceNote(ctx, "pk-review", "merged", "", store.Expect{}, "ada"); err != nil {
		t.Fatal(err)
	}
	if got, err := s.BeadMoves(ctx, "pk-review", "ada", "ada", "ada"); err != nil || got != nil {
		t.Errorf("BeadMoves on closed bead = %+v, %v; want nil, nil", got, err)
	}

	// Gate matches Waiting: operator reads another's, non-operator refused,
	// unknown user not found.
	if got, err := s.BeadMoves(ctx, "pk-ready", "hal", "ada"); err != nil || got == nil {
		t.Errorf("operator reading hal's BeadMoves = %+v, %v; want row", got, err)
	}
	if _, err := s.BeadMoves(ctx, "pk-ready", "ada", "hal"); err == nil || !strings.Contains(err.Error(), "ada's inbox") {
		t.Errorf("hal reading ada's BeadMoves = %v, want refusal", err)
	}
	if _, err := s.BeadMoves(ctx, "pk-ready", "ghost", "ghost"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("BeadMoves for unknown user = %v, want not found", err)
	}

	s2, ctx2 := parkedSidingOutsideYard(t)
	for _, bead := range []string{"pk-siding-test", "pk-outside-test"} {
		for _, who := range []string{"ada", "eve"} {
			if row, err := s2.BeadMoves(ctx2, bead, who, who, who); err != nil || row != nil {
				t.Errorf("BeadMoves(%s, %s) = %+v, %v; want nil, nil", bead, who, row, err)
			}
		}
	}
}

// BeadMoves reads only the requested bead's depot repository (not other
// depots'), and still returns nil for a stranded bead.
func TestBeadMovesReadsOnlyBeadDepotAndSkipsStranded(t *testing.T) {
	t.Parallel()
	dirA := gitRepo(t, map[string]string{
		".yardr/flows/default.flow": "backlog -> ready\nready -> old | merged\nold -> ready\nmerged terminal\n",
	})
	dirB := gitRepo(t, map[string]string{
		".yardr/flows/default.flow": "backlog -> merged\nmerged terminal\n",
	})
	s, own := storetest.NewOwned(t)
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	_, err := s.AddUser(ctx, "ada", "ada")
	must(err)
	must(s.SetSetting(ctx, store.OperatorSetting, "ada", "ada"))
	must(s.PutDepot(ctx, store.Depot{Name: "alpha", Path: dirA, Base: "main"}, "ada"))
	must(s.PutDepot(ctx, store.Depot{Name: "beta", Path: dirB, Base: "main"}, "ada"))
	must(s.PutGroup(ctx, store.Group{Name: "people", Runner: "manual", Members: []string{"ada"}}, "ada"))
	for _, stage := range []string{"backlog", "ready", "old"} {
		_, err := s.AddRoute(ctx, store.Route{Stage: stage, Group: "people"}, "ada")
		must(err)
	}
	_, err = s.CreateBead(ctx, store.NewBead{ID: "bm-a", Title: "Alpha first", Depot: "alpha", Stage: "backlog"}, "ada")
	must(err)
	_, err = s.CreateBead(ctx, store.NewBead{ID: "bm-b", Title: "Beta first", Depot: "beta", Stage: "backlog"}, "ada")
	must(err)
	_, err = s.CreateBead(ctx, store.NewBead{ID: "bm-old", Title: "Old", Depot: "alpha", Stage: "old"}, "ada")
	must(err)

	before := own.RepoReads()
	row, err := s.BeadMoves(ctx, "bm-a", "ada", "ada", "ada")
	must(err)
	if row == nil || len(row.Actions) != 1 || row.Actions[0].To != "ready" {
		t.Fatalf("BeadMoves(bm-a) = %+v, want move to ready", row)
	}
	if got := own.RepoReads() - before; got != 1 {
		t.Errorf("BeadMoves read %d repositories, want 1 (only bm-a's depot)", got)
	}

	// Stranded bead still has no row.
	commitFiles(t, dirA, map[string]string{
		".yardr/flows/default.flow": "backlog -> ready\nready -> merged\nmerged terminal\n",
	})
	if got, err := s.BeadMoves(ctx, "bm-old", "ada", "ada", "ada"); err != nil || got != nil {
		t.Errorf("BeadMoves on stranded bead = %+v, %v; want nil, nil", got, err)
	}
}
