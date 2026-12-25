package store

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	bolt "go.etcd.io/bbolt"

	"yardr.dev/yardr/internal/peer"
)

// A card asked again stays in the crew session that asked the first one,
// where its answer is routed, and takes none from whoever approves: a card
// with no session is asked again with none.
func TestAskedAgainKeepsTheAsksSession(t *testing.T) {
	t.Parallel()
	me := os.Getpid()
	ps, err := peer.Describe(me)
	if err != nil {
		t.Skipf("this process cannot be described: %v", err)
	}
	y := listYard(t)
	// stale is a card the yardmaster asked from session, stored as a yard
	// that kept no plan of it stored it, so that its approval is refused.
	stale := func(preset, session string) uint64 {
		t.Helper()
		seq := y.ask(t, listAsk("mckean", "crew", "set", "yardmaster", "preset="+preset), "yardmaster")
		if err := y.write(func(w *wtx) error {
			row, err := w.loadBead(y.bead)
			if err != nil {
				return err
			}
			return w.keepSession(row.UUID, seq, session)
		}); err != nil {
			t.Fatal(err)
		}
		y.dropPlan(t, seq)
		return seq
	}
	// again is the note of the card asked again when ctx approves seq.
	again := func(ctx context.Context, seq uint64) Note {
		t.Helper()
		_, err := y.ApproveAsk(ctx, y.bead, seq, "mckean", true, nil, 0)
		return y.asked(t, y.askedAnew(t, seq, err)).Note
	}

	if n := again(y.ctx, stale("bypass", "s-review")); n.Author != "yardmaster" || n.Session != "s-review" {
		t.Errorf("a card asked from s-review is asked again by %q in session %q", n.Author, n.Session)
	}

	// The approver is in a crew session of their own, ada's conversation with
	// the crew member clerk. The core policy lets no agent approve, so this
	// one is let through, to see where the card asked again goes.
	if _, err := y.PutCrew(y.ctx, CrewMember{Name: "clerk", Runner: "herdr", Config: map[string]any{"env_for_ada": "/tmp/ada.env"}}, "mckean"); err != nil {
		t.Fatal(err)
	}
	if err := y.CrewStartingFor(y.ctx, "clerk", "ada", map[string]any{"shell_pid": me, "shell_start": ps.Start}); err != nil {
		t.Fatal(err)
	}
	y.SetPolicy(storePolicyFunc(func(ctx context.Context, tx *bolt.Tx, actor string, act Action, obj Object) error {
		if actor == "clerk" && (act == ActApproveRun || act == ActTakeBackAsk) {
			return nil
		}
		return CorePolicy.May(ctx, tx, actor, act, obj)
	}))
	seq := stale("accept-edits", "")
	if n := again(WithCaller(y.ctx, me), seq); n.Author != "yardmaster" || n.Session != "" {
		t.Errorf("a card with no session is asked again by %q in session %q", n.Author, n.Session)
	}
	if by := y.asked(t, seq).Current.Note.Author; by != "clerk" {
		t.Errorf("the approval was %q's, not from clerk's conversation", by)
	}
}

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
