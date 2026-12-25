package store

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

// optionLabels are the labels of the ask's options, in card order.
func optionLabels(a Ask) []string {
	var out []string
	for _, o := range a.Options {
		out = append(out, o.Label)
	}
	return out
}

// Options added to an open several-pick ask are on a new ask in its place,
// after the old ones and before You decide, with everything else as it stood.
// The old one ends naming the new one, an answer to its number is refused, and
// the new one takes options too.
func TestAddAskOptions(t *testing.T) {
	// Sequential: the package's fake clock.
	y := defaultYard(t)
	other, err := y.CreateBead(y.ctx, NewBead{Title: "related"}, "yardmaster")
	if err != nil {
		t.Fatal(err)
	}
	findings := y.blob(t, "the findings\n")
	findings.Name = "findings.txt"
	ask := severalAsk()
	ask.About, ask.Files = []string{other.ID}, []BlobRef{findings}
	ask.AskDefault = AskDefault{Default: []int{1, 3}, By: y.byIn(2 * time.Hour)}
	first := y.ask(t, ask, "yardmaster")
	if err := y.AnnotateAsk(y.ctx, y.bead, first, []string{"The second is a repeat."}, "yardmaster"); err != nil {
		t.Fatal(err)
	}
	// Asked from a crew session, which is where its answer goes.
	if err := y.write(func(w *wtx) error {
		row, err := w.loadBead(y.bead)
		if err != nil {
			return err
		}
		key := join(row.UUID, seqKey(first))
		var n Note
		if _, err := get(w.Tx, bNotes, key, &n); err != nil {
			return err
		}
		n.Session = "s-review"
		return put(w.Tx, bNotes, key, n)
	}); err != nil {
		t.Fatal(err)
	}
	before := y.one(t, first)

	second, err := y.AddAskOptions(y.ctx, y.bead, first, []AskOption{
		{Label: "The typo", Consequence: "fixed here"},
		{Label: "The log line", Consequence: "left for its own change"},
	}, "yardmaster")
	if err != nil {
		t.Fatal(err)
	}
	got := y.one(t, second)
	want := []string{"The race in the queue", "The stale comment", "The slow test", "The typo", "The log line", YouDecide}
	if labels := optionLabels(got.Ask); !slices.Equal(labels, want) {
		t.Fatalf("options = %q, want %q", labels, want)
	}
	if got.State != AskOpen || got.Note.Author != "yardmaster" || got.Note.Session != "s-review" || !got.Ask.Several {
		t.Fatalf("the new ask is %s, by %q in session %q: %+v", got.State, got.Note.Author, got.Note.Session, got.Ask)
	}
	if got.Ask.Question != before.Ask.Question || got.Ask.To != "mckean" || got.Ask.Why != before.Ask.Why ||
		got.Ask.Recommend != 1 || !slices.Equal(got.Ask.Recommended, []int{1, 3}) {
		t.Errorf("question, person or recommendation changed: %+v", got.Ask)
	}
	if !slices.Equal(got.Ask.Default, []int{1, 3}) || got.Ask.By == nil || !got.Ask.By.Equal(*before.Ask.By) {
		t.Errorf("default = %v by %v, want %v by %v", got.Ask.Default, got.Ask.By, before.Ask.Default, before.Ask.By)
	}
	if !reflect.DeepEqual(got.Ask.Files, before.Ask.Files) || !slices.Equal(got.Ask.About, []string{other.ID}) {
		t.Errorf("files %+v about %q", got.Ask.Files, got.Ask.About)
	}
	context := append(slices.Clone(before.Ask.Context), "yardmaster says: The second is a repeat.")
	if !slices.Equal(got.Ask.Context, context) {
		t.Errorf("context = %q, want %q", got.Ask.Context, context)
	}
	old := y.one(t, first)
	wantWords := fmt.Sprintf("asked again as ask %d, with 2 more options", second)
	if old.State != AskTakenBack || old.Current.Answer.Words != wantWords {
		t.Fatalf("the old ask is %s: %+v", old.State, old.Current)
	}

	// Nothing lands on the old number: not the old You decide's, which names
	// an added option on the new card.
	for _, ans := range []Answer{
		{Ask: first, Option: 1},
		{Ask: first, Option: 4},
		{Ask: first, Option: 1, Picks: []int{1, 2}},
		{Ask: first, Words: "all of them"},
		{Ask: first, Later: true},
		{Ask: first, Decline: true, Words: "not mine"},
	} {
		err := y.AddAnswer(y.ctx, y.bead, ans, "mckean")
		if err == nil || !strings.Contains(err.Error(), "asked no more") || !strings.Contains(err.Error(), wantWords) {
			t.Errorf("answer %+v to the old number = %v", ans, err)
		}
	}

	third, err := y.AddAskOptions(y.ctx, y.bead, second, []AskOption{{Label: "The last one", Consequence: "fixed here"}}, "yardmaster")
	if err != nil {
		t.Fatal(err)
	}
	want = slices.Insert(want, len(want)-1, "The last one")
	got = y.one(t, third)
	if labels := optionLabels(got.Ask); !slices.Equal(labels, want) || got.State != AskOpen || got.Note.Session != "s-review" {
		t.Fatalf("added to again: %s in session %q, options %q", got.State, got.Note.Session, labels)
	}
	if words := y.one(t, second).Current.Answer.Words; words != fmt.Sprintf("asked again as ask %d, with 1 more option", third) {
		t.Errorf("the second ask ends %q", words)
	}
	// The default is the yard's to take at its time, on the card that stands.
	y.now = *before.Ask.By
	y.fire(t)
	if got := y.one(t, third); got.State != AskAnswered || !answeredByTheYard(got) || !slices.Equal(got.Current.Answer.Picks, []int{1, 3}) {
		t.Errorf("at the default's time the card is %s: %+v", got.State, got.Current)
	}
	for _, seq := range []uint64{first, second} {
		if got := y.one(t, seq); got.State != AskTakenBack || answeredByTheYard(got) {
			t.Errorf("at the default's time ask %d is %s", seq, got.State)
		}
	}
}

// Each refusal of adding options says why and writes nothing.
func TestAddAskOptionsRefused(t *testing.T) {
	// Sequential: the package's fake clock.
	y := defaultYard(t)
	if err := y.SetSetting(y.ctx, OperatorSetting, "mckean", "mckean"); err != nil {
		t.Fatal(err)
	}
	// asked puts a several-pick card on the bead, and after that does to it.
	asked := func(after func(seq uint64) error) uint64 {
		t.Helper()
		seq := y.ask(t, severalAsk(), "yardmaster")
		if after != nil {
			if err := after(seq); err != nil {
				t.Fatal(err)
			}
		}
		return seq
	}
	// written puts a note on the bead as no call would take it here.
	written := func(kind string, v any) (seq uint64) {
		t.Helper()
		text, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		if err := y.write(func(w *wtx) error {
			row, err := w.loadBead(y.bead)
			if err != nil {
				return err
			}
			n, err := w.addNoted(row, kind, string(text), "yardmaster")
			seq = n.Seq
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return seq
	}
	open := asked(nil)
	abroad := severalAsk()
	abroad.To = "ada@north"
	followed := asked(nil)
	written(NoteAsk, Ask{Question: "May I?", To: "mckean", Context: []string{"it follows the pick"},
		Run: &AskRun{Follows: &AskFollows{Lead: followed, Option: 1}}})
	typo := []AskOption{{Label: "The typo", Consequence: "fixed here"}}
	for _, c := range []struct {
		name    string
		bead    string
		ask     uint64
		options []AskOption
		actor   string
		want    string
	}{
		{name: "one pick", ask: y.ask(t, linksAsk(), "yardmaster"), want: "takes one pick"},
		{name: "answered", ask: asked(func(seq uint64) error {
			return y.AddAnswer(y.ctx, y.bead, Answer{Ask: seq, Option: 2}, "mckean")
		}), want: "answered already, and the pick stands: ask the rest as a card of its own"},
		{name: "declined", ask: asked(func(seq uint64) error {
			return y.DeclineAsk(y.ctx, y.bead, seq, "not mine", "mckean")
		}), want: "was declined"},
		{name: "taken back", ask: asked(func(seq uint64) error {
			return y.TakeBackAsk(y.ctx, y.bead, seq, "settled", "yardmaster")
		}), want: "is asked no more"},
		{name: "another yard's person", ask: written(NoteAsk, abroad), want: "of another yard"},
		{name: "followed by commands", ask: followed, want: "commands follow"},
		{name: "asked in another yard", bead: y.bead + "@north", ask: open, want: "asked in another yard"},
		{name: "a label the card has", ask: open, options: []AskOption{{Label: "the  STALE comment", Consequence: "x"}}, want: "already"},
		{name: "You decide", ask: open, options: []AskOption{{Label: "you decide", Consequence: "x"}}, want: "already"},
		{name: "one label twice", ask: open, options: append(slices.Clone(typo), typo...), want: "already"},
		{name: "no consequence", ask: open, options: []AskOption{{Label: "The typo"}}, want: "needs a consequence"},
		{name: "no option", ask: open, options: []AskOption{}, want: "needs an option"},
		{name: "no ask number", ask: 0, want: "needs the ask"},
		{name: "no such ask", ask: 999999, want: "has no ask"},
		{name: "not the asker", ask: open, actor: "ada", want: "may add options to ask"},
		// Last to be set up: anything the asker writes on the bead after it
		// would bring it back.
		{name: "put aside", ask: asked(func(seq uint64) error {
			return y.DeferAsk(y.ctx, y.bead, seq, "mckean")
		}), want: "was put aside"},
	} {
		if c.options == nil {
			c.options = typo
		}
		if c.bead == "" {
			c.bead = y.bead
		}
		if c.actor == "" {
			c.actor = "yardmaster"
		}
		head := y.headNow(t)
		_, err := y.AddAskOptions(y.ctx, c.bead, c.ask, c.options, c.actor)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", c.name, err, c.want)
		}
		if after := y.headNow(t); after != head {
			t.Errorf("%s: a refused call wrote events %d to %d", c.name, head+1, after)
		}
	}
	// The person must have time to see the new option before the yard takes
	// the default.
	late := y.ask(t, func() Ask {
		a := severalAsk()
		a.AskDefault = AskDefault{Default: []int{1}, By: y.byIn(90 * time.Minute)}
		return a
	}(), "yardmaster")
	y.now = y.now.Add(45 * time.Minute)
	head := y.headNow(t)
	if _, err := y.AddAskOptions(y.ctx, y.bead, late, typo, "yardmaster"); err == nil || !strings.Contains(err.Error(), "sooner than the yard allows") {
		t.Errorf("a default too near: %v", err)
	}
	if after := y.headNow(t); after != head {
		t.Errorf("a refused call wrote events %d to %d", head+1, after)
	}
}

// A card given more options is one card to whoever hears of one that waits:
// its day counts from when it was first asked, and it is told of once.
func TestAddAskOptionsKeepsTheAsksDay(t *testing.T) {
	// Sequential: the package's fake clock.
	pinClockFixed(t, askNow)
	y := answerYard(t)
	pinClock(t, &y.now)
	add := func(seq uint64, label string) uint64 {
		t.Helper()
		fresh, err := y.AddAskOptions(y.ctx, y.bead, seq, []AskOption{{Label: label, Consequence: "fixed here"}}, "yardmaster")
		if err != nil {
			t.Fatal(err)
		}
		return fresh
	}
	first := y.ask(t, severalAsk(), "yardmaster")
	y.tick(23 * time.Hour)
	second := add(first, "The typo")
	if rows := y.waitRows(t); len(rows) != 1 || rows[0].Ask != second || !rows[0].By.Equal(askNow.Add(askWaitFor)) {
		t.Fatalf("the days still to end = %+v, want the first ask's, for ask %d", rows, second)
	}
	y.tick(time.Hour)
	y.fire(t)
	if got := y.waited(t); len(got) != 1 || fmt.Sprint(got[0].Data["ask"]) != fmt.Sprint(second) {
		t.Fatalf("told = %+v, want ask %d a day after the first was asked", got, second)
	}
	add(second, "The log line")
	y.tick(2 * askWaitFor)
	y.fire(t)
	if got, rows := y.waited(t), y.waitRows(t); len(got) != 1 || len(rows) != 0 {
		t.Errorf("a card told of already was told of again: %+v, still to end %+v", got, rows)
	}
}

// The person of a card is told of it once outside the yard however often
// options are added: what was not sent yet tells of the card that took its
// place, and what was sent is not sent again.
func TestAddAskOptionsTellsOnce(t *testing.T) {
	// Sequential: the package's fake clock.
	pinClockFixed(t, footNow)
	y := newFootYard(t)
	pinClock(t, &y.now)
	if _, err := y.PutSource(y.ctx, "pushover.yaml", pushoverSource, "jo"); err != nil {
		t.Fatal(err)
	}
	if _, err := y.SetUser(y.ctx, "ada", map[string]string{UserNotify: "pushover", UserEnvFile: "/home/ada/ada.env"}, "ada"); err != nil {
		t.Fatal(err)
	}
	// ada hears every noted event too, so the write that files a card anew
	// makes a notification of its own for them.
	sub := Subscription{Source: SourceYardr, Scope: ScopeAll, Where: map[string]string{"kind": "noted"}}
	if err := y.AddSubscription(y.ctx, "ada", sub, "ada"); err != nil {
		t.Fatal(err)
	}
	bead := y.bead(t, "Fix the findings")
	ask := severalAsk()
	ask.To = "ada"
	first, err := y.AddAsk(y.ctx, bead, ask, "yardmaster")
	if err != nil {
		t.Fatal(err)
	}
	// owed is what is still to be told ada: each push and phone intent, by
	// the ask it is about.
	owed := func() (pushes, phones []uint64) {
		t.Helper()
		ps, err := y.Pushes(y.ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range ps {
			pushes = append(pushes, p.AskSeq)
		}
		for _, f := range y.due(t) {
			if f.Ask == nil || f.Ask.Ask != f.AskSeq {
				t.Errorf("a phone intent for ask %d tells %+v", f.AskSeq, f.Ask)
			}
			phones = append(phones, f.AskSeq)
		}
		return pushes, phones
	}
	add := func(seq uint64, label string) uint64 {
		t.Helper()
		y.now = y.now.Add(time.Minute)
		fresh, err := y.AddAskOptions(y.ctx, bead, seq, []AskOption{{Label: label, Consequence: "fixed here"}}, "yardmaster")
		if err != nil {
			t.Fatal(err)
		}
		return fresh
	}
	check := func(when string, wantPushes, wantPhones []uint64) {
		t.Helper()
		if pushes, phones := owed(); !slices.Equal(pushes, wantPushes) || !slices.Equal(phones, wantPhones) {
			t.Fatalf("%s: pushes of asks %v and phone intents of asks %v, want %v and %v", when, pushes, phones, wantPushes, wantPhones)
		}
	}
	check("asked", []uint64{first}, []uint64{first, first})

	second := add(first, "The typo")
	check("nothing sent yet", []uint64{second}, []uint64{second, second})

	// Sent: the push, and each phone's intent, landed.
	sent := func() {
		t.Helper()
		ps, err := y.Pushes(y.ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range ps {
			if err := y.DropPushes(y.ctx, p.User, []uint64{p.Seq}); err != nil {
				t.Fatal(err)
			}
		}
		for _, f := range y.due(t) {
			if _, err := y.FootLanded(y.ctx, f.EventID); err != nil {
				t.Fatal(err)
			}
		}
	}
	sent()
	third := add(second, "The log line")
	check("sent already", nil, nil)

	// Put aside and returned: the return is still to be told the phones.
	if err := y.DeferAsk(y.ctx, bead, third, "ada"); err != nil {
		t.Fatal(err)
	}
	y.now = y.now.Add(LaterFor + time.Minute)
	check("returned", nil, []uint64{third, third})
	fourth := add(third, "The last one")
	check("returned, then added to", nil, []uint64{fourth, fourth})
}

// Only whoever asked and the operator may add options, as they alone may take
// the ask back: not the person it is for, not another crew member, and not a
// caller who names no one. A refusal writes nothing.
func TestAddAskOptionsIsTheAskersAndTheOperators(t *testing.T) {
	t.Parallel()
	y := reachYard(t)
	ask := linksAsk()
	ask.Several = true
	ask.Options = append(ask.Options, AskOption{Label: "Never", Consequence: "leave them"})
	ask.Recommend, ask.Why = 0, ""
	bead, seq := y.asked(t, ask)
	for _, who := range []string{"mckean", "ada", "clerk", ""} {
		_, err := y.AddAskOptions(y.ctx, bead, seq, []AskOption{{Label: "Another", Consequence: "done"}}, who)
		if err == nil || !strings.Contains(err.Error(), "only yardmaster, who asked it, or the operator (jo) may add options to ask ") {
			t.Errorf("options added by %q = %v", who, err)
		}
	}
	if r := y.state(t, bead, seq); r.State != AskOpen || len(r.Answers) != 0 {
		t.Fatalf("a refused add wrote: %v, %+v", r.State, r.Answers)
	}
}
