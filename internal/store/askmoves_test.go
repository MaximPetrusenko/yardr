package store_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"yardr.dev/yardr/internal/agents"
	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/yardkey"
)

// askMovesFlow is the shape of the depot's own flow: work stages send a bead
// to decide on the outcome question, and decide leaves by bare edges, to
// backlog or back to new, the stage that asked allowed back alongside.
const askMovesFlow = "backlog -> new | decide\n" +
	"new -> review on done | decide on question | backlog\n" +
	"review -> approved on done | new on changes | decide on question\n" +
	"decide -> backlog | new\n" +
	"approved -> merged\n" +
	"merged terminal\n"

// An agent that sends its bead to decide with a question of options says what
// each option does (--move), and the stage's card takes the question over:
// its options are the card's choices, each firing its move, the
// recommendation marked, and the pick reaches whoever works the bead next as
// the option picked. A question that named none is quoted on the stage's card
// of moves; a move no longer offered falls back to the same, saying so. Either
// way the question is taken back, naming the card.
func askMovesTakeOverTheQuestion(t *testing.T) {
	t.Helper()
	y := stageMovesYardOf(t, askMovesFlow, map[string]string{"decide": stageMovesFile},
		map[string][]string{"decide": {"ada", "hal"}})
	newBead := func(title, stage string) string {
		t.Helper()
		b, err := y.api.CreateBead(y.ctx, store.NewBead{Title: title, Depot: "web", Stage: stage}, "me")
		if err != nil {
			t.Fatal(err)
		}
		return b.ID
	}
	file := func(id string, ask store.Ask) uint64 {
		t.Helper()
		seq, err := y.api.AddAsk(y.ctx, id, ask, "the-agent")
		if err != nil {
			t.Fatal(err)
		}
		return seq
	}
	toDecide := func(id string) {
		t.Helper()
		if _, err := y.api.Done(y.ctx, id, "question", "", store.Expect{}, "me"); err != nil {
			t.Fatal(err)
		}
	}
	other := newBead("the other", "new")
	ship := store.Ask{
		Question: "Ship it so, add a fallback, or drop it?", To: "ada",
		Context: []string{"The export ignores the locale setting.", "A fallback costs a day."},
		Options: []store.AskOption{
			{Label: "Ship it so", Consequence: "it ships as built"},
			{Label: "Add a fallback", Consequence: "a fallback is added before it ships"},
			{Label: "Drop it", Consequence: "the export is dropped"},
		},
		Recommend: 2, Why: "the fallback is a day, and the locale is the point",
		About: []string{other}, Move: []string{"new", "new", "backlog"},
	}

	// Three options with their moves and a recommendation: one card for each
	// of decide's people, in place of the question, with the agent's options as
	// its choices, each saying in the yard's words where it sends the bead, and
	// no You decide.
	id := newBead("ship it?", "new")
	seq := file(id, ship)
	if got := stageAsks(t, y.api, id); len(got) != 1 || !slices.Equal(got[0].Ask.Move, ship.Move) || len(got[0].Ask.Options) != 4 {
		t.Fatalf("the question as filed: %+v, want its moves kept and You decide last", got)
	}
	toDecide(id)
	got := stageAsks(t, y.api, id)
	if len(got) != 3 {
		t.Fatalf("asks on arrival: %+v, want the question and a card for each of two people", got)
	}
	hand, cards := got[0], got[1:]
	if hand.Note.Seq != seq || hand.State != store.AskTakenBack {
		t.Fatalf("the question on arrival: ask %d %s, want ask %d taken back", hand.Note.Seq, hand.State, seq)
	}
	if lines := strings.Join(hand.Lines(agents.Catalogue()), "\n"); !strings.Contains(lines,
		fmt.Sprintf("taken back by yard: asks %d and %d are the question now, with its options", cards[0].Note.Seq, cards[1].Note.Seq)) {
		t.Fatalf("the question reads:\n%s", lines)
	}
	wantCard := [][3]string{
		{"Ship it so", "->new", "it ships as built (the bead goes back to new, with your words as the note)"},
		{"Add a fallback", "->new", "a fallback is added before it ships (the bead goes back to new, with your words as the note)"},
		{"Drop it", "->backlog", "the export is dropped (the bead goes back to backlog, with your words as the note. It comes through new again)"},
	}
	for i, who := range []string{"ada", "hal"} {
		c := cards[i].Ask
		if c.To != who || c.Stage != "decide" || c.Entry == 0 || c.Moves || cards[i].State != store.AskOpen {
			t.Fatalf("%s's card = %+v (%s)", who, c, cards[i].State)
		}
		if want := ship.Question + " — " + id + ": ship it?"; c.Question != want {
			t.Fatalf("%s's card asks %q, want %q", who, c.Question, want)
		}
		wantContext := []string{"Bead: " + id + " — ship it? (branch yard/" + id + ")", ship.Context[0], ship.Context[1]}
		if !slices.Equal(c.Context, wantContext) {
			t.Fatalf("%s's card context %q, want %q", who, c.Context, wantContext)
		}
		if diff := cardOf(c); !slices.Equal(diff, wantCard) {
			t.Fatalf("%s's card offers\n%q\nwant\n%q", who, diff, wantCard)
		}
		// Every move here goes back, but an asker's label says what was picked.
		if got := wordsOf(c); !slices.Equal(got, []bool{false, false, false}) {
			t.Fatalf("%s's card's picks need words %v, want none", who, got)
		}
		if c.Recommend != 2 || c.Why != ship.Why || !slices.Equal(c.About, []string{other}) {
			t.Fatalf("%s's card recommends %d (%q) about %q", who, c.Recommend, c.Why, c.About)
		}
	}

	// A pick moves the bead by the option's move, in the answer's write, and
	// is recorded as the option picked, with the words beside it.
	if err := y.api.AddAnswer(y.ctx, id, store.Answer{Ask: cards[0].Note.Seq, Option: 2, Words: "as you suggest"}, "ada"); err != nil {
		t.Fatal(err)
	}
	if y.stage(t, id) != "new" {
		t.Fatalf("after the pick of the second option the bead is in %s, want new", y.stage(t, id))
	}
	after := stageAsks(t, y.api, id)
	if c := after[1]; c.State != store.AskAnswered || c.Current.Answer.Option != 2 || c.Current.Answer.Words != "as you suggest" {
		t.Fatalf("the card after the pick: %s, %+v", c.State, c.Current)
	}
	// The pick moved the bead, so the card says no more of how to answer it: the
	// yard takes no pick after one that moved it.
	if lines := strings.Join(after[1].Lines(agents.Catalogue()), "\n"); !strings.Contains(lines, "ada picked 2 (Add a fallback): as you suggest") ||
		strings.Contains(lines, "answer with") {
		t.Fatalf("the card reads:\n%s\nwant the pick and no way to answer again", lines)
	}
	if after[2].State != store.AskTakenBack {
		t.Fatalf("the other person's card is %s, want it taken back with the move", after[2].State)
	}
	if err := y.api.AddAnswer(y.ctx, id, store.Answer{Ask: seq, Option: 1}, "ada"); err == nil || !strings.Contains(err.Error(), "is asked no more") {
		t.Fatalf("a pick on the question the card took over: %v", err)
	}

	// The stage that asked is a move too, and Later and Decline are what they
	// always were: they move nothing.
	id = newBead("from review", "new")
	if _, err := y.api.Advance(y.ctx, id, "review", store.Expect{}, "me"); err != nil {
		t.Fatal(err)
	}
	back := ship
	back.Options, back.Recommend, back.Why, back.About, back.Move = ship.Options[:2], 0, "", nil, []string{"review", "backlog"}
	file(id, back)
	toDecide(id)
	cards = stageAsks(t, y.api, id)[1:]
	if len(cards) != 2 || cards[0].Ask.Move[0] != "->review" || cards[0].Ask.Move[1] != "->backlog" || cards[0].Ask.Recommend != 0 {
		t.Fatalf("the cards of a question from review: %+v, want its moves back to review and on to backlog", cards)
	}
	if err := y.api.AddAnswer(y.ctx, id, store.Answer{Ask: cards[0].Note.Seq, Decline: true, Words: "not mine to say"}, "ada"); err != nil {
		t.Fatal(err)
	}
	if err := y.api.AddAnswer(y.ctx, id, store.Answer{Ask: cards[1].Note.Seq, Later: true}, "hal"); err != nil {
		t.Fatal(err)
	}
	if now := stageAsks(t, y.api, id)[1:]; y.stage(t, id) != "decide" || now[0].State != store.AskDeclined || now[1].State != store.AskAside {
		t.Fatalf("after a decline and a later the bead is in %s with cards %s and %s", y.stage(t, id), now[0].State, now[1].State)
	}
	if err := y.api.AddAnswer(y.ctx, id, store.Answer{Ask: cards[1].Note.Seq, Option: 1}, "hal"); err != nil {
		t.Fatal(err)
	}
	if y.stage(t, id) != "review" {
		t.Fatalf("after the put-aside card's pick of the first option the bead is in %s, want review", y.stage(t, id))
	}

	// A question that named no moves is quoted on the stage's card of moves,
	// recommendation marked, and taken back naming the card. The card is a
	// question's like any other: it says that new asked, and offers the answer
	// to new first and recommended, the flow's own move to new listed once.
	id = newBead("no moves", "new")
	plain := ship
	plain.Move, plain.About = nil, nil
	file(id, plain)
	toDecide(id)
	got = stageAsks(t, y.api, id)
	if len(got) != 3 || got[0].State != store.AskTakenBack || !got[1].Ask.Moves {
		t.Fatalf("asks after a question with no moves: %+v, want it taken back and the cards of moves", got)
	}
	wantQuote := []string{
		"Bead: " + id + " — no moves (branch yard/" + id + ")",
		"Asked at new by me.",
		"The question: " + ship.Question,
		ship.Context[0], ship.Context[1],
		"1. Ship it so - it ships as built",
		"2. Add a fallback - a fallback is added before it ships (recommended: " + ship.Why + ")",
		"3. Drop it - the export is dropped",
		"The bead waits for a person; the options are the moves of this stage.",
	}
	c := got[1].Ask
	if !slices.Equal(c.Context, wantQuote) || len(cardOf(c)) != 2 || c.Move[0] != "->new" || c.Move[1] != "->backlog" {
		t.Fatalf("the card of moves: context %q, moves %q, want the question quoted and decide's two moves, new first", c.Context, c.Move)
	}
	if want := "new asks a question before the bead goes on — " + id + ": no moves"; c.Question != want ||
		c.Recommend != 1 || c.Why != "It answers the question new asked; the bead goes on from there." {
		t.Fatalf("the card of moves asks %q and recommends %d (%q), want %q and the answer to new", c.Question, c.Recommend, c.Why, want)
	}

	// A move the stage no longer offers falls back to the same, and says so:
	// the bead was moved to decide by hand, which brings the asking stage no
	// way back, though the question named it.
	id = newBead("moved by hand", "new")
	if _, err := y.api.Advance(y.ctx, id, "review", store.Expect{}, "me"); err != nil {
		t.Fatal(err)
	}
	file(id, back)
	if _, err := y.api.Advance(y.ctx, id, "decide", store.Expect{}, "me"); err != nil {
		t.Fatal(err)
	}
	got = stageAsks(t, y.api, id)
	if len(got) != 3 || got[0].State != store.AskTakenBack || !got[1].Ask.Moves {
		t.Fatalf("asks after a move no longer offered: %+v, want it taken back and the cards of moves", got)
	}
	last := got[1].Ask.Context[len(got[1].Ask.Context)-2]
	if want := "The moves it named are no longer offered here (review): pick where the bead goes."; last != want {
		t.Fatalf("the card says %q, want %q", last, want)
	}

	// The moves move nothing but through the card: the question answered where
	// the bead is, as a hand ask always was, records the pick.
	id = newBead("answered early", "new")
	seq = file(id, ship)
	if err := y.api.AddAnswer(y.ctx, id, store.Answer{Ask: seq, Option: 3}, "ada"); err != nil {
		t.Fatal(err)
	}
	if got := stageAsks(t, y.api, id); y.stage(t, id) != "new" || got[0].State != store.AskAnswered || got[0].Current.Answer.Option != 3 {
		t.Fatalf("a pick before the bead arrived: bead in %s, ask %s", y.stage(t, id), got[0].State)
	}
	// A hand ask takes a newer pick whatever moves it names, so it still says
	// how to give one.
	if lines := strings.Join(stageAsks(t, y.api, id)[0].Lines(agents.Catalogue()), "\n"); !strings.Contains(lines, fmt.Sprintf("answer with: yardr bead answer %s %d <n> [words]", id, seq)) {
		t.Fatalf("the hand ask answered early reads:\n%s\nwant its way to answer again", lines)
	}

	// An early pick moves nothing, so the bead that goes on to decide after it
	// gets the stage's ordinary card: it is never left without one.
	toDecide(id)
	got = stageAsks(t, y.api, id)
	if len(got) != 3 || got[0].State != store.AskAnswered || got[1].State != store.AskOpen || got[2].State != store.AskOpen {
		t.Fatalf("on arrival after an early pick: %+v, want the answered ask and a card for each of two people", got)
	}
	if c = got[1].Ask; !c.Moves || !slices.Equal(c.Move, []string{"->new", "->backlog"}) {
		t.Fatalf("the card after an early pick: %+v, want the stage's card of moves", c)
	}

	// The shape of a design's card (packs/design, critique.md): filed to the
	// agent that files it, a line for each of nine questions, two options that
	// move to one stage. Until the bead arrives it is in no person's queue, so
	// no pick comes early; then decide's people hold the card with all nine
	// lines, and the pick with words moves the bead.
	id = newBead("nine questions", "new")
	var nine []string
	for i := 1; i <= 9; i++ {
		nine = append(nine, fmt.Sprintf("Q%d. Which way? Pick: a, this one.", i))
	}
	file(id, store.Ask{
		Question: "Approve with these picks?", To: "the-agent", Context: nine,
		Options: []store.AskOption{{Label: "Approve with the picks", Consequence: "all nine as listed"}, {Label: "Approve with Q2 as b", Consequence: "the rest as listed"}},
		Move:    []string{"new", "new"},
	})
	queued := func() (asks []uint64) {
		t.Helper()
		q, err := y.api.UserAsks(y.ctx, "ada", "ada")
		if err != nil {
			t.Fatal(err)
		}
		for _, o := range q.Open {
			if o.Bead == id {
				asks = append(asks, o.Ask)
			}
		}
		return asks
	}
	if before := queued(); len(before) != 0 {
		t.Fatalf("ada's queue before the bead arrives holds asks %v of it, want none", before)
	}
	toDecide(id)
	cards = stageAsks(t, y.api, id)[1:]
	if len(cards) != 2 || !slices.Equal(queued(), []uint64{cards[0].Note.Seq}) {
		t.Fatalf("on arrival: cards %+v, ada's queue %v, want ada's card in it", cards, queued())
	}
	if want := append([]string{"Bead: " + id + " — nine questions (branch yard/" + id + ")"}, nine...); !slices.Equal(cards[0].Ask.Context, want) {
		t.Fatalf("the card says %q, want every line: %q", cards[0].Ask.Context, want)
	}
	if err := y.api.AddAnswer(y.ctx, id, store.Answer{Ask: cards[0].Note.Seq, Option: 1, Words: "Q5 b"}, "ada"); err != nil {
		t.Fatal(err)
	}
	if picked := stageAsks(t, y.api, id)[1].Current.Answer; y.stage(t, id) != "new" || picked.Option != 1 || picked.Words != "Q5 b" {
		t.Fatalf("after the pick with words the bead is in %s with %+v, want new with option 1 and the words", y.stage(t, id), picked)
	}
}

// Where no person of the stage can be given a card, it goes to the operator as
// every stage card does, and the question is taken over all the same.
func askMovesTakeOverForTheOperator(t *testing.T) {
	t.Helper()
	y := stageMovesYardOf(t, askMovesFlow, map[string]string{"decide": stageMovesFile},
		map[string][]string{"decide": {"bob@elsewhere"}})
	b, err := y.api.CreateBead(y.ctx, store.NewBead{Title: "work", Depot: "web", Stage: "new"}, "me")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := y.api.AddAsk(y.ctx, b.ID, store.Ask{
		Question: "Which?", To: "ada", Context: []string{"Two ways."},
		Options: []store.AskOption{{Label: "A", Consequence: "goes one way"}, {Label: "B", Consequence: "goes the other"}},
		Move:    []string{"new", "backlog"},
	}, "the-agent"); err != nil {
		t.Fatal(err)
	}
	if _, err := y.api.Done(y.ctx, b.ID, "question", "", store.Expect{}, "me"); err != nil {
		t.Fatal(err)
	}
	got := stageAsks(t, y.api, b.ID)
	if len(got) != 2 || got[0].State != store.AskTakenBack || got[1].State != store.AskOpen ||
		got[1].Ask.To != "jo" || !got[1].Ask.Fallback || got[1].Ask.Moves || len(got[1].Ask.Options) != 2 {
		t.Fatalf("asks for an operator's card: %+v, want the question taken back and the card for jo, as fallback", got)
	}
}

// A move is refused when it is filed, with what the stage offers, so that the
// agent that mistyped it is told then and not when the bead arrives: all
// options name one or none does, a name must be one decide's card offers from
// the stage the bead is in, and a bead that no outcome of its stage sends to
// decide, or that no flow governs, or that is made with its question, has no
// moves to name.
func askMovesRefusals(t *testing.T) {
	t.Helper()
	y := stageMovesYardOf(t, askMovesFlow, map[string]string{"decide": stageMovesFile},
		map[string][]string{"decide": {"ada"}})
	ask := func(moves ...string) store.Ask {
		return store.Ask{
			Question: "Which?", To: "ada", Context: []string{"Two ways."},
			Options: []store.AskOption{{Label: "A", Consequence: "goes one way"}, {Label: "B", Consequence: "goes the other"}},
			Move:    moves,
		}
	}
	work, err := y.api.CreateBead(y.ctx, store.NewBead{Title: "work", Depot: "web", Stage: "new"}, "me")
	if err != nil {
		t.Fatal(err)
	}
	waiting, err := y.api.CreateBead(y.ctx, store.NewBead{Title: "waiting", Depot: "web", Stage: "backlog"}, "me")
	if err != nil {
		t.Fatal(err)
	}
	free, err := y.api.CreateBead(y.ctx, store.NewBead{Title: "no flow"}, "me")
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		id   string
		ask  store.Ask
		want string
	}{
		{"a name decide does not offer", work.ID, ask("new", "nowhere"), `--move "nowhere" (option 2): stage decide offers backlog, new`},
		{"the asking stage is offered, not another", work.ID, ask("review", "new"), `--move "review" (option 1): stage decide offers backlog, new`},
		{"a stage no outcome sends to decide", waiting.ID, ask("new", "backlog"), "has none"},
		{"a bead no flow governs", free.ID, ask("new", "backlog"), "no flow governs bead " + free.ID},
		{"one move of two", work.ID, ask("new"), "the ask has 2 options and 1 moves"},
		{"a blank move", work.ID, ask("new", " "), "--move 2 is empty"},
	}
	for _, c := range cases {
		if _, err := y.api.AddAsk(y.ctx, c.id, c.ask, "the-agent"); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", c.name, err, c.want)
		}
	}
	if _, err := y.api.AskNew(y.ctx, store.NewBead{Title: "Which?", Depot: "web", Stage: "decide"}, ask("new", "backlog"), "the-agent"); err == nil ||
		!strings.Contains(err.Error(), "--new makes the bead with the ask") {
		t.Errorf("a question asked into decide with moves: %v", err)
	}
	for _, id := range []string{work.ID, waiting.ID, free.ID} {
		if got := stageAsks(t, y.api, id); len(got) != 0 {
			t.Fatalf("refused asks left %+v on %s", got, id)
		}
	}
	// Moves that are offered are kept as the writer named them.
	seq, err := y.api.AddAsk(y.ctx, work.ID, ask(" backlog", "new "), "the-agent")
	if err != nil {
		t.Fatal(err)
	}
	if got := stageAsks(t, y.api, work.ID); len(got) != 1 || got[0].Note.Seq != seq || !slices.Equal(got[0].Ask.Move, []string{"backlog", "new"}) {
		t.Fatalf("the ask with moves as filed: %+v", got)
	}
}

// askPickFlow is the flow of a pick between pictures: directions puts the
// question, and picked finishes the bead. directions is a way on from decide
// only for a bead whose question brought it there.
const askPickFlow = "backlog -> directions\n" +
	"directions -> decide on question | backlog\n" +
	"decide -> picked | backlog\n" +
	"picked terminal\n"

// A question of pictures that names each pick's move becomes the card of moves,
// files and all: each option keeps its picture and the card keeps the context
// ones, its note naming them so that the yard keeps and serves them. Where a
// named move is no longer offered, the stage's card has them all as context, and
// a card for a person of another yard is sent without them.
func askMovesCarryFiles(t *testing.T) {
	t.Helper()
	y := stageMovesYardOf(t, askPickFlow, map[string]string{"decide": stageMovesFile},
		map[string][]string{"decide": {"ada"}})
	picture := func(name string) store.BlobRef {
		t.Helper()
		ref, err := y.api.PutBlob(y.ctx, []byte("\x89PNG\r\n\x1a\n a picture: "+name))
		if err != nil {
			t.Fatal(err)
		}
		ref.Name = name
		return *ref
	}
	before, a, b, c := picture("before.png"), picture("a.png"), picture("b.png"), picture("c.png")
	all := []store.BlobRef{before, a, b, c}
	asked := func(title string) (string, uint64) {
		t.Helper()
		bead, err := y.api.CreateBead(y.ctx, store.NewBead{Title: title, Depot: "web", Stage: "directions"}, "me")
		if err != nil {
			t.Fatal(err)
		}
		seq, err := y.api.AddAsk(y.ctx, bead.ID, store.Ask{
			Question: "Which direction?", To: "ada", Context: []string{"One picture each."},
			Files: []store.BlobRef{before},
			Options: []store.AskOption{
				{Label: "Rail", Consequence: "the rail stays", File: &a},
				{Label: "Tiles", Consequence: "the tiles win", File: &b},
				{Label: "Again", Consequence: "three more are drawn", File: &c},
			},
			Move: []string{"picked", "picked", "directions"},
		}, "the-agent")
		if err != nil {
			t.Fatal(err)
		}
		return bead.ID, seq
	}
	toDecide := func(id string) {
		t.Helper()
		if _, err := y.api.Done(y.ctx, id, "question", "", store.Expect{}, "me"); err != nil {
			t.Fatal(err)
		}
	}
	files := func(a store.Ask) (out []*store.BlobRef) {
		for _, o := range a.Options {
			out = append(out, o.File)
		}
		return out
	}

	// One card stands with the question, its options and their files, and the
	// hand ask is taken back.
	id, seq := asked("the rail")
	toDecide(id)
	got := stageAsks(t, y.api, id)
	if len(got) != 2 || got[0].Note.Seq != seq || got[0].State != store.AskTakenBack || got[1].State != store.AskOpen {
		t.Fatalf("asks on arrival: %+v, want the question taken back and one card", got)
	}
	card := got[1].Ask
	if !strings.HasPrefix(card.Question, "Which direction? — "+id) || !slices.Equal(card.Move, []string{"->picked", "->picked", "->directions"}) {
		t.Fatalf("the card asks %q, moves %q", card.Question, card.Move)
	}
	if !reflect.DeepEqual(card.Files, all[:1]) || !reflect.DeepEqual(files(card), []*store.BlobRef{&a, &b, &c}) {
		t.Fatalf("the card holds %+v and on its options %+v, want the question's files where they were", card.Files, files(card))
	}
	// Its note names them, context first. The question's note names them too and
	// stays on the bead, so a prune alone cannot show that the card's does.
	if !reflect.DeepEqual(got[1].Note.Files, all) {
		t.Fatalf("the card's note carries %+v, want %+v", got[1].Note.Files, all)
	}
	old := time.Now().Add(-2 * store.BlobGrace)
	for _, ref := range all {
		if err := os.Chtimes(y.own.BlobPath(ref.Hash), old, old); err != nil {
			t.Fatal(err)
		}
	}
	if res, err := y.api.Prune(y.ctx, store.Retention{}, "jo"); err != nil || res.Blobs != 0 {
		t.Fatalf("a prune of the card's files = %+v, %v", res, err)
	}
	if err := y.api.AddAnswer(y.ctx, id, store.Answer{Ask: got[1].Note.Seq, Option: 2}, "ada"); err != nil {
		t.Fatal(err)
	}
	moved, err := y.api.GetBead(y.ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	answered := stageAsks(t, y.api, id)[1]
	if lines := strings.Join(answered.Lines(agents.Catalogue()), "\n"); moved.Stage != "picked" || moved.Status != "closed" ||
		answered.State != store.AskAnswered || !strings.Contains(lines, "ada picked 2 (Tiles)") {
		t.Fatalf("after the pick of option 2: stage %s, %s, card %s:\n%s", moved.Stage, moved.Status, answered.State, lines)
	}

	// Moved to decide by hand, the bead has no way back to directions, so the
	// card is the stage's own and quotes the question. Every file stands as
	// context, and each quoted option names its own.
	id, _ = asked("by hand")
	if _, err := y.api.Advance(y.ctx, id, "decide", store.Expect{}, "me"); err != nil {
		t.Fatal(err)
	}
	got = stageAsks(t, y.api, id)
	if len(got) != 2 || got[0].State != store.AskTakenBack || !got[1].Ask.Moves {
		t.Fatalf("asks after a move no longer offered: %+v, want the question taken back and the card of moves", got)
	}
	card = got[1].Ask
	if !reflect.DeepEqual(card.Files, all) || !reflect.DeepEqual(files(card), []*store.BlobRef{nil, nil}) || !reflect.DeepEqual(got[1].Note.Files, all) {
		t.Fatalf("the card of moves holds %+v, its options %+v and its note %+v, want every file as context", card.Files, files(card), got[1].Note.Files)
	}
	for _, want := range []string{"1. Rail - the rail stays (file: a.png)", "3. Again - three more are drawn (file: c.png)", "no longer offered here (directions)"} {
		if quote := strings.Join(card.Context, "\n"); !strings.Contains(quote, want) {
			t.Errorf("the card of moves says %q, want %q", quote, want)
		}
	}

	// A person of another yard is sent the card without the files, since a link
	// carries no blobs. The card this yard keeps for them has them.
	k, _, err := yardkey.Ensure(filepath.Join(t.TempDir(), "north.key"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := y.api.AddPeer(y.ctx, store.Peer{Name: "north", Key: store.Public(k)}, "jo"); err != nil {
		t.Fatal(err)
	}
	if _, err := y.api.AllowPeer(y.ctx, "north", store.PeerAllow{Send: []string{"ask"}}, "jo"); err != nil {
		t.Fatal(err)
	}
	if err := y.api.PutGroup(y.ctx, store.Group{Name: "decide-people", Runner: "manual", Members: []string{"ada@north"}}, "jo"); err != nil {
		t.Fatal(err)
	}
	id, _ = asked("far away")
	toDecide(id)
	got = stageAsks(t, y.api, id)
	if len(got) != 2 || got[1].Ask.To != "ada@north" || !reflect.DeepEqual(got[1].Note.Files, all) {
		t.Fatalf("the card for a person of another yard: %+v, want it here with its files", got)
	}
	out, err := y.api.PeerOutbox(y.ctx, "north", 0)
	if err != nil || len(out) != 1 {
		t.Fatalf("outbox = %+v, %v", out, err)
	}
	var sent askBody
	if err := json.Unmarshal(out[0].Body, &sent); err != nil {
		t.Fatal(err)
	}
	if len(sent.Ask.Options) != 3 || len(sent.Ask.Files) != 0 || !reflect.DeepEqual(files(sent.Ask), []*store.BlobRef{nil, nil, nil}) {
		t.Fatalf("what crossed the link: %+v, want the options and no file", sent.Ask)
	}
}
