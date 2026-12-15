package store

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// NoteAskSays is a note of lines signed onto an open ask, {"ask": <seq>,
// "lines": [...]}: nothing of the ask (options, recommend, default) changes.
const NoteAskSays = "ask_says"

// AnnotateAsk signs 1 to 3 lines onto the open or put-aside ask seq on the
// bead id, 3 times at most. A bead's agent is refused whatever actor it
// names, so no session puts words on a card the person reads as the yard's.
func (s *Store) AnnotateAsk(ctx context.Context, id string, seq uint64, lines []string, actor string) error {
	for _, line := range lines {
		if strings.TrimSpace(line) == "" || strings.ContainsAny(line, "\r\n") || len([]rune(line)) > 200 {
			return fmt.Errorf("each line of an annotation is one line of words, at most 200 characters: %q is not", line)
		}
	}
	return s.writeVia(ctx, func(w *wtx) error {
		row, err := w.loadBead(id)
		if err != nil {
			return err
		}
		notes, nerr := beadNotes(w.Tx, row.UUID)
		r, err := findAsk(row.ID, notes, seq, now())
		sess, aerr := beadAgent(w.Tx, ctx)
		switch {
		case nerr != nil || err != nil || aerr != nil:
			return cmp.Or(nerr, err, aerr)
		case sess != nil:
			return fmt.Errorf("ask %d on %s: an annotation is a crew member's or the operator's, and this is the pane of session %s, whatever actor the command names; write a note on the bead instead", seq, row.ID, sess.ID)
		case len(lines) == 0 || len(lines) > 3:
			return fmt.Errorf("an annotation takes 1 to 3 lines, and this has %d", len(lines))
		case r.Ask.Secret != nil:
			return fmt.Errorf("ask %d on %s asks for a secret, and its card takes no annotation", seq, row.ID)
		case r.State != AskOpen && r.State != AskAside:
			return fmt.Errorf("ask %d on %s is %s: only an open card takes an annotation", seq, row.ID, r.State)
		case len(r.SaysNotes) >= 3:
			return fmt.Errorf("ask %d on %s has 3 annotations already, the most a card takes", seq, row.ID)
		}
		author, err := paneAuthor(w.Tx, callerOf(ctx), actor)
		if err == nil {
			text, _ := json.Marshal(map[string]any{"ask": seq, "lines": lines})
			_, err = w.addNoted(row, NoteAskSays, string(text), author)
		}
		return err
	})
}

// withSays is r with its ask's annotations among notes, each line headed by its author.
func (r ResolvedAsk) withSays(notes []Note) ResolvedAsk {
	for _, n := range notes {
		var a struct {
			Ask   uint64
			Lines []string
		}
		if n.Kind != NoteAskSays || json.Unmarshal([]byte(n.Text), &a) != nil || a.Ask != r.Note.Seq {
			continue
		}
		r.SaysNotes = append(r.SaysNotes, n.Seq)
		for _, line := range a.Lines {
			r.Says = append(r.Says, WithoutWeightMark(OneLine(n.Author)+" says: "+OneLine(NoteLetters(line))))
		}
	}
	return r
}

// Context is the card's context, then its annotations, as shown: a name heads each, so none is a weight line.
func (r ResolvedAsk) Context() []string { return append(slices.Clip(r.Ask.Context), r.Says...) }
