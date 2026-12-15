package store

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

// TakeBackAsk ends an open or put-aside ask with an answer note by actor.
// It removes the ask from the person's open decisions and shows it as
// "taken back by <actor>: <reason>". The ask takes no further answers.
//
// The asker, the operator, or a stage ask's crew addressee may take it back.
// A bead@peer names a question another yard asked, which is taken back
// there. Copies in other yards are settled in the same write (settleCopies).
//
// From a session's or a crew member's pane, paneAuthor binds the actor to
// that session or crew member. A caller with ExpectTakeBackTurn takes back
// only the turn it read.
func (s *Store) TakeBackAsk(ctx context.Context, id string, seq uint64, reason, actor string) error {
	reason = strings.TrimSpace(reason)
	switch {
	case seq == 0:
		return fmt.Errorf("taking an ask back needs the ask: yardr bead ask --take-back %s <ask> - with why on stdin", id)
	case reason == "":
		return fmt.Errorf("taking ask %d back needs a reason, which the person reads in its place: yardr bead ask --take-back %s %d - with why on stdin", seq, id, seq)
	case strings.Contains(id, "@"):
		// A bead's handle never holds an "@" (validID).
		return fmt.Errorf("ask %d on %s was asked in another yard, and is taken back there by whoever asked it", seq, id)
	}
	unlock := s.lockAsk(id, seq)
	defer unlock()
	return s.writeVia(ctx, func(w *wtx) error {
		who, err := paneAuthor(w.Tx, callerOf(ctx), actor)
		if err != nil {
			return err
		}
		actor = who
		row, err := w.loadBead(id)
		if err != nil {
			return err
		}
		notes, err := beadNotes(w.Tx, row.UUID)
		if err != nil {
			return err
		}
		r, err := findAsk(row.ID, notes, seq, now())
		if err != nil {
			return err
		}
		if err := w.may(ctx, actor, ActTakeBackAsk, Object{Kind: KindAsk, Name: row.ID, Seq: seq, Whose: r.Note.Author}); err != nil {
			return err
		}
		expect := expectedAskTurn(ctx)
		if err := expect.check(row, r); err != nil {
			return err
		}
		switch r.State {
		case AskAnswered:
			return fmt.Errorf("ask %d is answered already: nothing is left to take back", seq)
		case AskDeclined:
			return fmt.Errorf("ask %d was declined: %s", seq, declinedLine(*r.Current))
		case AskTakenBack:
			return fmt.Errorf("ask %d is taken back already: %s", seq, takenBackLine(*r.Current))
		}
		ans := Answer{Ask: seq, Words: reason, TakeBack: true}
		text, err := json.Marshal(ans)
		if err != nil {
			return err
		}
		if _, err = w.addNoted(row, NoteAnswer, string(text), actor); err != nil {
			return err
		}
		// A mapping card taken back ends without an answer: what it
		// held goes with it, as it does when its bead closes. A settle
		// takes its cards back beside its own delivery (takeBackStage
		// in retireMappingCards), never through here.
		if r.Ask.Identity != nil {
			if err := w.dropHeld(row.UUID); err != nil {
				return err
			}
		}
		return w.settleCopies(row, ans, nil, "")
	})
}
