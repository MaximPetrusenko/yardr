package store

import (
	"fmt"
	"maps"
	"testing"
	"time"

	bolt "go.etcd.io/bbolt"
)

// waitRows are the rows of the asks still to be told of.
func (y *askYard) waitRows(t *testing.T) []askDefaultRow {
	t.Helper()
	var rows []askDefaultRow
	if err := y.read(func(tx *bolt.Tx) error {
		return each(tx, bAskWaits, "", func(_ []byte, r *askDefaultRow) error {
			rows = append(rows, *r)
			return nil
		})
	}); err != nil {
		t.Fatal(err)
	}
	return rows
}

// waited are the ask_waited events the yard has logged, oldest first.
func (y *askYard) waited(t *testing.T) []Event {
	t.Helper()
	evs, err := y.EventsOfKind(y.ctx, AskWaited, 100)
	if err != nil {
		t.Fatal(err)
	}
	return evs
}

// An ask nobody has answered for a day raises one ask_waited on its bead: no
// sooner, no second one on a later pass, and none again once the store is
// opened anew. The pass wakes for it.
func TestAskWaitedOnceADayAfterTheAsk(t *testing.T) {
	// Sequential: the package's fake clock.
	pinClockFixed(t, askNow)
	y := answerYard(t)
	pinClock(t, &y.now)
	seq := y.ask(t, linksAsk(), "yardmaster")
	if pass := y.fire(t); pass.Next == nil || !pass.Next.Equal(askNow.Add(24*time.Hour)) {
		t.Fatalf("next = %v, want the end of the ask's day", pass.Next)
	}
	y.tick(24*time.Hour - time.Second)
	if y.fire(t); len(y.waited(t)) != 0 {
		t.Fatalf("told before the day was over: %+v", y.waited(t))
	}
	y.tick(time.Second)
	if pass := y.fire(t); pass.Next != nil {
		t.Errorf("next = %v, want nothing left", pass.Next)
	}
	got := y.waited(t)
	if len(got) != 1 || got[0].Actor != "yard" || got[0].Bead == nil || *got[0].Bead != y.bead {
		t.Fatalf("told = %+v, want one event of the yard's on %s", got, y.bead)
	}
	for k, want := range map[string]string{"ask": fmt.Sprint(seq), "to": "mckean", "asker": "yardmaster", "state": "open", "since": "2026-10-12T12:00:00Z"} {
		if v := fmt.Sprint(got[0].Data[k]); v != want {
			t.Errorf("%s = %s, want %s", k, v, want)
		}
	}
	y.tick(time.Hour)
	if y.fire(t); len(y.waited(t)) != 1 {
		t.Errorf("a later pass told it again: %+v", y.waited(t))
	}
	path := y.db.Path()
	if err := y.Close(y.ctx); err != nil {
		t.Fatal(err)
	}
	s, err := openStore(t, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close(y.ctx) })
	y.Store = s
	y.tick(time.Hour)
	if y.fire(t); len(y.waited(t)) != 1 {
		t.Errorf("told again once the store was opened anew: %+v", y.waited(t))
	}
}

// Only an ask that still waits for its answer as a card of its own is told of:
// one put aside says so, and one that ended, one with a default, a general
// card, a follow-on on its lead's card and an ask of a bead that is gone raise
// nothing. Every row goes once its day is over.
func TestAskWaitedOnlyWhatStillWaits(t *testing.T) {
	// Sequential: the package's fake clock.
	pinClockFixed(t, askNow)
	y := generalYard(t)
	pinClock(t, &y.now)
	if err := y.SetSetting(y.ctx, AskDefaultsSetting, "on", "mckean"); err != nil {
		t.Fatal(err)
	}
	open := y.ask(t, linksAsk(), "yardmaster")
	aside := y.ask(t, linksAsk(), "yardmaster")
	answered := y.ask(t, linksAsk(), "yardmaster")
	declined := y.ask(t, linksAsk(), "yardmaster")
	takenBack := y.ask(t, linksAsk(), "yardmaster")
	y.ask(t, y.withDefault(48*time.Hour), "yardmaster")
	y.ask(t, generalAsk("bead", "create", "Soon"), "yardmaster")
	lead := y.ask(t, listAsk("mckean", "source set crm calls_per_hour=30"), "yardmaster")
	y.ask(t, followAsk(lead, 0, "source set crm updates_per_hour=3"), "yardmaster")
	mem, err := y.Remember(y.ctx, NewMemory{Title: "kept", Body: "the words", Scope: "all"}, "mckean")
	if err != nil {
		t.Fatal(err)
	}
	removed := *y
	removed.bead = mem.ID
	removed.ask(t, linksAsk(), "yardmaster")
	if _, err := y.RemoveBead(y.ctx, mem.ID, "mckean"); err != nil {
		t.Fatal(err)
	}
	y.answer(t, Answer{Ask: answered, Option: 1}, "mckean")
	y.answer(t, Answer{Ask: declined, Decline: true, Words: "not mine"}, "mckean")
	if err := y.TakeBackAsk(y.ctx, y.bead, takenBack, "asked again", "yardmaster"); err != nil {
		t.Fatal(err)
	}
	// Put aside half a day in, so it is still aside when its day is over.
	y.tick(12 * time.Hour)
	if err := y.DeferAsk(y.ctx, y.bead, aside, "mckean"); err != nil {
		t.Fatal(err)
	}
	y.tick(12 * time.Hour)
	y.fire(t)
	told := map[string]any{} // ask -> state
	for _, e := range y.waited(t) {
		told[fmt.Sprint(e.Data["ask"])] = e.Data["state"]
	}
	want := map[string]any{fmt.Sprint(open): "open", fmt.Sprint(aside): "put aside", fmt.Sprint(lead): "open"}
	if !maps.Equal(told, want) {
		t.Errorf("told of %v, want %v", told, want)
	}
	if rows := y.waitRows(t); len(rows) != 0 {
		t.Errorf("rows left: %+v", rows)
	}
}
