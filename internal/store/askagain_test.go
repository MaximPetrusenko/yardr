package store

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// The card of the daemon's loss, filed by the yard and drawn in words the
// yard no longer uses, is taken back and asked again, and approves then.
func TestAskedAgainTheYardsOwnCard(t *testing.T) {
	y := listYard(t)
	bead, _, err := y.NoteDaemonLost(y.ctx, y.now.Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	y.bead = bead
	notes, err := y.Notes(y.ctx, bead)
	if err != nil {
		t.Fatal(err)
	}
	old := notes[len(notes)-1]
	ask, err := ParseAsk(old)
	if err != nil {
		t.Fatal(err)
	}
	ask.Run.Does[0] += " and the BDP server"
	text, _ := json.Marshal(ask)
	var seq uint64
	if err := y.write(func(w *wtx) error {
		row, err := w.loadBead(bead)
		if err != nil {
			return err
		}
		n, err := w.addNoted(row, NoteAsk, string(text), "yard")
		seq = n.Seq
		return err
	}); err != nil {
		t.Fatal(err)
	}
	_, err = y.ApproveAsk(y.ctx, bead, seq, "mckean", true, nil, 0)
	again := askedAgainSeq(t, err)
	if old := y.asked(t, seq); old.State != AskTakenBack {
		t.Fatalf("the old card is %s", old.State)
	}
	if r := y.asked(t, again); r.State != AskOpen || r.Note.Author != "yard" {
		t.Fatalf("asked again = %+v", r)
	}
	if _, err := y.ApproveAsk(y.ctx, bead, again, "mckean", true, nil, 0); err != nil {
		t.Fatal(err)
	}
}

func TestAskedAgainLeavesAnExpiredGeneralCard(t *testing.T) {
	y := generalYard(t)
	pinClock(t, &y.now)
	seq := y.ask(t, generalAsk("bead", "create", "Gone"), "yardmaster")
	y.now = y.now.Add(2 * generalTTL)
	_, err := y.ApproveAsk(y.ctx, y.bead, seq, "mckean", true, nil, 0)
	if err == nil || !strings.HasSuffix(err.Error(), nothingRan) || strings.Contains(err.Error(), "ask again:") || y.asked(t, seq).State != AskOpen {
		t.Fatalf("an expired card = %v", err)
	}
}
