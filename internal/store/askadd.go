package store

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
)

// A card that takes several picks takes more options while it is open by being
// replaced, not edited. An ask's number fixes what its options say, and every
// client, linked yard and answer counts on that, with You decide standing
// last: options added in place would leave a phone that still shows the old
// card sending "3" for You decide and the yard reading it as the new third
// option. So the old ask is taken back and a new one filed in the same write,
// and an answer to the old number is refused.

// AddAskOptions files the ask seq of the bead id again with options added to
// it, and takes the old one back naming the new one, in one write; it answers
// the new ask's seq. Who may is who may take the ask back (ActTakeBackAsk).
// The new ask is the old asker's, whoever adds, and keeps the question, the
// person, the context with the lines signed onto it (AnnotateAsk), the files,
// the about-beads, the recommendation and why, and the default with its time,
// which must still be as far off as a new ask's (tellAsk). Its options are the
// old ones in their order, then the new ones, then You decide. The person is
// not told again outside the yard (carryTelling), and the card waits its day
// from when the old one was asked (carryAskWait). It is refused, with nothing
// written, for an ask that takes one pick, one that is answered, put aside,
// declined or taken back, one put to a person of another yard and one that
// commands follow (--follows), and for no option or one whose label the card
// has already.
func (s *Store) AddAskOptions(ctx context.Context, id string, seq uint64, options []AskOption, actor string) (uint64, error) {
	switch {
	case seq == 0:
		return 0, fmt.Errorf("adding options needs the ask: yardr bead ask --add-to %s <ask> - with an O: line for each on stdin", id)
	case strings.Contains(id, "@"):
		// A bead's handle never holds an "@" (validID).
		return 0, fmt.Errorf("ask %d on %s was asked in another yard, and options are added to it there by whoever asked it", seq, id)
	case len(options) == 0:
		return 0, fmt.Errorf("adding to ask %d needs an option: an O: <label>: <consequence> line for each, on stdin", seq)
	}
	// Held as an answer holds it, so that no pick and no follow-on lands
	// between what is read here and the write that takes the ask back.
	defer s.lockFollowCard(id, seq)()
	notes, asks, _, _, err := s.resolveAsks(ctx, id, "", now())
	if err != nil {
		return 0, err
	}
	// The refusal of a number that is no ask, worded as every call on one
	// words it.
	if _, err := findAsk(id, notes, seq, now()); err != nil {
		return 0, err
	}
	// Read as the store draws it, so a default it no longer takes is not
	// filed again.
	old := asks[slices.IndexFunc(asks, func(r ResolvedAsk) bool { return r.Note.Seq == seq })]
	if err := addable(id, old, asks); err != nil {
		return 0, err
	}
	again, err := withOptions(old, options)
	if err != nil {
		return 0, err
	}
	// The replacement is the old asker's ask and not the adder's call: it
	// names no caller and no session of the adder's, so the asker's gates are
	// the asker's.
	add, err := s.newAsk(WithSession(WithCaller(ctx, 0), ""), again, old.Note.Author)
	if err != nil {
		return 0, err
	}
	var fresh uint64
	err = s.onAsk(ctx, id, seq, actor, fmt.Sprintf("add options to ask %d", seq), func(w *wtx, row *beadRow, r *ResolvedAsk, who string) error {
		notes, err := beadNotes(w.Tx, row.UUID)
		if err != nil {
			return err
		}
		if err := addable(row.ID, *r, ResolveAsks(notes, now())); err != nil {
			return err
		}
		// AnnotateAsk takes no lock, so a line signed since the read would be
		// left behind on the old card.
		if !slices.Equal(r.SaysNotes, old.SaysNotes) {
			return fmt.Errorf("lines were signed onto ask %d on %s while its options were added, so nothing was written: run it again: %w", seq, row.ID, ErrConflict)
		}
		carry, err := w.carryTelling(r.Ask.To, row.UUID, seq)
		if err != nil {
			return err
		}
		fresh, err = w.refileAsk(row, r, who, add, func(fresh uint64) string {
			return fmt.Sprintf("asked again as ask %d, with %s", fresh, moreOptions(len(options)))
		})
		if err != nil {
			return err
		}
		if err := w.keepSession(row.UUID, fresh, r.Note.Session); err != nil {
			return err
		}
		if err := w.carryAskWait(row.UUID, seq, fresh); err != nil {
			return err
		}
		return carry(fresh)
	})
	if err != nil {
		return 0, err
	}
	return fresh, nil
}

// keepSession puts the note seq on the bead uuid in the crew session session,
// where the card it replaces was asked from: its answer is routed there.
func (w *wtx) keepSession(uuid string, seq uint64, session string) error {
	if session == "" {
		return nil
	}
	key := join(uuid, seqKey(seq))
	var n Note
	if _, err := get(w.Tx, bNotes, key, &n); err != nil {
		return err
	}
	n.Session = session
	return put(w.Tx, bNotes, key, n)
}

// carryAskWait keeps the day of a card filed again: the ask fresh, which
// stands in old's place on the bead uuid, is told of as waiting
// (raiseAskWaits) when old would have been, not a day after its own filing,
// and not at all where old has no day left to end. To whoever hears of it, it is
// one card, told of once.
func (w *wtx) carryAskWait(uuid string, old, fresh uint64) error {
	rows := map[uint64]string{}
	var by time.Time
	if err := each(w.Tx, bAskWaits, "", func(k []byte, r *askDefaultRow) error {
		if r.Bead == uuid && (r.Ask == old || r.Ask == fresh) {
			rows[r.Ask] = string(k)
			if r.Ask == old {
				by = r.By
			}
		}
		return nil
	}); err != nil {
		return err
	}
	for _, k := range rows {
		if err := w.Bucket(bAskWaits).Delete([]byte(k)); err != nil {
			return err
		}
	}
	if rows[old] == "" {
		return nil
	}
	return put(w.Tx, bAskWaits, askDefaultKey(by, uuid, fresh), askDefaultRow{Bead: uuid, Ask: fresh, By: by})
}

// addable refuses options for the ask r of the bead id, as it stands among
// asks, saying why.
func addable(id string, r ResolvedAsk, asks []ResolvedAsk) error {
	seq := r.Note.Seq
	switch {
	case !r.Ask.Several:
		return fmt.Errorf("ask %d on %s takes one pick, and options are added only to an ask that takes several (yardr bead ask --several)", seq, id)
	case strings.Contains(r.Ask.To, "@"):
		return fmt.Errorf("ask %d on %s is put to %s, of another yard, which holds its own copy: options are added only to a card of this yard. Take it back and ask anew", seq, id, r.Ask.To)
	case r.State == AskAnswered:
		return refuse(RefusedNotOpen, fmt.Errorf("ask %d on %s is answered already, and the pick stands: ask the rest as a card of its own", seq, id))
	case r.State == AskAside:
		return fmt.Errorf("ask %d on %s was put aside, and a card filed in its place would undo that: add to it when it returns, by %s", seq, id, Clock(r.ReturnAt, now()))
	case r.State != AskOpen:
		return closedAskErr(seq, &r, "")
	case len(followsOf(asks, r)) > 0:
		return fmt.Errorf("commands follow ask %d on %s (--follows) and hang on its number, so a card filed in its place would leave them behind: ask anew", seq, id)
	}
	return nil
}

// withOptions is what the ask old is filed again as with options added: the ask
// as it stood, its context with the lines signed onto it, and its own options
// in their order, then the new ones. You decide is left out, since newAsk adds
// it last. A label the card has already is refused.
func withOptions(old ResolvedAsk, options []AskOption) (Ask, error) {
	ask := old.Ask
	ask.Context = old.Context()
	ask.Options = slices.Clone(ask.Options)
	if n := len(ask.Options); n > 0 && ask.Options[n-1].Label == YouDecide {
		ask.Options = ask.Options[:n-1]
	}
	has := slices.Clone(old.Ask.Options) // You decide among them
	for _, o := range options {
		if slices.ContainsFunc(has, func(h AskOption) bool { return strings.EqualFold(foldSpaces(h.Label), foldSpaces(o.Label)) }) {
			return Ask{}, fmt.Errorf("the card has an option %q already: give each option a label of its own", strings.TrimSpace(o.Label))
		}
		has = append(has, o)
		ask.Options = append(ask.Options, o)
	}
	return ask, nil
}

// moreOptions says how many options a card gained.
func moreOptions(n int) string {
	if n == 1 {
		return "1 more option"
	}
	return fmt.Sprintf("%d more options", n)
}

// carryTelling keeps the person of a card from being told of it twice where the
// yard files it again in this write: what is still owed them outside the yard
// for the ask old on the bead uuid is owed for the one that takes its place
// instead, and what the write queues for them as news of the replacement is not
// sent. It is called before the write files anything, and what it answers once
// the new ask stands. Mail is left as it is: it has news of its own.
func (w *wtx) carryTelling(user, uuid string, old uint64) (func(fresh uint64) error, error) {
	since := w.Bucket(bEvents).Sequence()
	var pushes, rows []string
	for _, k := range keys(w.Tx, bPushes, user+"\x00") {
		var p Push
		if _, err := get(w.Tx, bPushes, k, &p); err != nil {
			return nil, err
		}
		if p.Part == PushAsk && p.AskBead == uuid && p.AskSeq == old {
			pushes = append(pushes, k)
		}
	}
	for _, k := range keys(w.Tx, bFoot, user+"\x00") {
		var f FootItem
		if _, err := get(w.Tx, bFoot, k, &f); err != nil {
			return nil, err
		}
		if f.Kind != FootDecision || f.AskBead != uuid || f.AskSeq != old {
			continue
		}
		// A row that waited for a return the person is not to be told of
		// again is left to the sweep.
		if news, err := f.askFresh(w.Tx, w.catalogue(), now()); err != nil {
			return nil, err
		} else if news {
			rows = append(rows, k)
		}
	}
	return func(fresh uint64) error {
		// What this write queued as a new telling goes first, before what is
		// owed is named for the new ask.
		if err := dropFootAsk(w.Tx, user, uuid, fresh, ""); err != nil {
			return err
		}
		for _, k := range keys(w.Tx, bPushes, user+"\x00") {
			var p Push
			if _, err := get(w.Tx, bPushes, k, &p); err != nil {
				return err
			}
			if p.Seq > since && p.Part != PushMail {
				if err := w.Bucket(bPushes).Delete([]byte(k)); err != nil {
					return err
				}
			}
		}
		for _, k := range pushes {
			var p Push
			if _, err := get(w.Tx, bPushes, k, &p); err != nil {
				return err
			}
			p.AskSeq = fresh
			if err := put(w.Tx, bPushes, k, p); err != nil {
				return err
			}
		}
		for _, k := range rows {
			var f FootItem
			if _, err := get(w.Tx, bFoot, k, &f); err != nil {
				return err
			}
			// Told now or on its way: it waits for no return.
			f.AskSeq, f.AsideSeq = fresh, 0
			if err := put(w.Tx, bFoot, k, f); err != nil {
				return err
			}
		}
		return nil
	}, nil
}
