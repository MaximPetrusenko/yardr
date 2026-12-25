package store

import (
	"context"
	"fmt"
	"slices"
	"time"

	bolt "go.etcd.io/bbolt"
)

// An ask that still waits for its answer a day after it was asked is told of,
// once, on its bead. A bead in a stage of people has a wait of its own
// (`waited`, where the group sets `wait`), and that covers the card a stage
// puts. A question asked on any other bead would otherwise stand unseen.
//
// The clock is FireTimers', as for an ask's default (askdefault.go): the index
// below holds each ask by the end of its day, so that the pass reads only what
// is due. tellAsk writes the rows, none for an ask with a default, which the
// yard answers, or for a general card, which runs out within the hour.

// AskWaited is the event on the bead of an ask that has stood for a day. It is
// the store's own, written by the pass, and not a DispatchKind: a client of the
// socket could otherwise log a wait that never happened. It is not of the class
// attention, or every crew member that hears the class would hear of every
// card.
const AskWaited = "ask_waited"

// askWaitFor is how long an ask stands before it is told of: the span after
// which a put-aside ask comes back.
const askWaitFor = LaterFor

var bAskWaits = []byte("ask_waits") // <due RFC3339> NUL <bead uuid> NUL <ask seq> -> askDefaultRow

func init() { allBuckets = append(allBuckets, bAskWaits) }

// indexAskWait has the ask seq of the bead uuid told of once its day is over.
func (w *wtx) indexAskWait(uuid string, seq uint64) error {
	by := now().UTC().Truncate(time.Second).Add(askWaitFor)
	return put(w.Tx, bAskWaits, askDefaultKey(by, uuid, seq), askDefaultRow{Bead: uuid, Ask: seq, By: by})
}

// raiseAskWaits is the last part of FireTimers: it raises AskWaited for each
// ask whose day is over at at, and says when the next one's is. A row goes in
// the write that raises its event, so an ask raises one, also across a restart.
// A row that fails stays for the next pass and holds up no other.
func (s *Store) raiseAskWaits(ctx context.Context, at time.Time) (next *time.Time, err error) {
	var due []askDefaultDue
	if err := s.read(func(tx *bolt.Tx) (err error) {
		due, next, err = askRowsDue(tx, bAskWaits, at)
		return err
	}); err != nil {
		return nil, err
	}
	var failed error
	for _, d := range due {
		if err := s.write(func(w *wtx) error { return w.askWaited(d) }); err != nil && failed == nil {
			failed = fmt.Errorf("ask %d on bead %s: %w", d.Ask, d.Bead, err)
		}
	}
	return next, failed
}

// askWaited drops the row d and raises the event of its ask where the ask still
// waits, open or put aside, as a card of its own. An ask that has ended raises
// none, nor does a follow-on on its lead's card, which the lead's event covers,
// or an ask of a bead that is gone.
func (w *wtx) askWaited(d askDefaultDue) error {
	rows := w.Bucket(bAskWaits)
	if rows.Get([]byte(d.key)) == nil {
		return nil // another pass has had it since this one read it
	}
	var row beadRow
	ok, err := get(w.Tx, bBeads, d.Bead, &row)
	if err != nil {
		return err
	}
	if ok {
		notes, err := beadNotes(w.Tx, row.UUID)
		if err != nil {
			return err
		}
		asks := ResolveAsks(notes, now())
		i := slices.IndexFunc(asks, func(r ResolvedAsk) bool { return r.Note.Seq == d.Ask })
		if i >= 0 && asks[i].AskErr == nil && stands(asks[i]) && !Folded(asks[i], asks) {
			r := asks[i]
			if err := w.event(row.UUID, AskWaited, "yard", map[string]any{"ask": d.Ask, "to": r.Ask.To, "asker": r.Note.Author,
				"state": r.State.String(), "since": r.Note.At.UTC().Format(time.RFC3339)}); err != nil {
				return err
			}
		}
	}
	return rows.Delete([]byte(d.key))
}
