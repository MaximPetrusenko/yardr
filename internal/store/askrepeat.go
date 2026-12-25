// A client on a bad connection, or an MCP client that retries, sends a call
// again when it got no reply. Such a repeat of the answer that stands writes
// nothing and gets what the first call got, not the refusal an answered ask
// gives. A call is a repeat where the answer that stands is the same person's
// (paneAuthor) and not the yard's default, the call gives that same answer (the
// same picks with the same words, the same words alone, a decline with the same
// words, or for a run or depot-push ask a second approval), and it names no turn
// or revision it was drawn from. Every other call goes on to the refusals it
// meets without this.
package store

import (
	"context"
	"fmt"
	"slices"

	bolt "go.etcd.io/bbolt"
)

// asksFor reads the asks of the bead id as actor, who must see the bead, and
// says who actor is by the pane rule (paneAuthor).
func (s *Store) asksFor(ctx context.Context, id, actor string) (who string, asks []ResolvedAsk, err error) {
	err = s.read(func(tx *bolt.Tx) error {
		row, err := loadBead(tx, id)
		if err != nil {
			return err
		}
		if who, err = paneAuthor(tx, callerOf(ctx), actor); err != nil {
			return err
		}
		if err := s.may(ctx, tx, who, ActSee, Object{Kind: KindBead, Name: row.ID}); err != nil {
			return fmt.Errorf("bead %s: %w", id, ErrNotFound)
		}
		notes, err := beadNotes(tx, row.UUID)
		if err != nil {
			return err
		}
		asks = resolveAsksIn(tx, row.UUID, notes, now())
		return nil
	})
	return who, asks, err
}

// answeredBy is the ask seq among asks, if who gave the answer or decline that
// stands on it: nil for one open, put aside or taken back, one another
// answered, and one the yard's default answered.
func answeredBy(asks []ResolvedAsk, seq uint64, who string) *ResolvedAsk {
	i := slices.IndexFunc(asks, func(r ResolvedAsk) bool { return r.Note.Seq == seq })
	if i < 0 {
		return nil
	}
	r := &asks[i]
	if r.State != AskAnswered && r.State != AskDeclined || r.Current.Note.Author != who || r.Current.Answer.Default {
		return nil
	}
	return r
}

// answerRepeats reports whether ans, by actor, is the answer that stands on its
// ask sent once more. Only what a person sends is compared, in the form an answer
// is stored in (answerShape), not what the yard added to the stored one. Putting
// aside is no repeat: a second one starts the 24 hours again.
func (s *Store) answerRepeats(ctx context.Context, id string, ans Answer, actor string) bool {
	if answerShape(id, &ans) != nil || ans.Later {
		return false
	}
	who, asks, err := s.asksFor(ctx, id, actor)
	if err != nil {
		return false
	}
	r := answeredBy(asks, ans.Ask, who)
	if r == nil {
		return false
	}
	was := r.Current.Answer
	return ans.Decline == was.Decline && ans.Words == was.Words && slices.Equal(pickNumbers(ans), pickNumbers(was))
}

// repeatedApproval is what the first approval of the run or depot-push ask seq
// answered, made again from the record, where actor approved it and approves it
// once more; nil for any other call. A call that carries values is no repeat,
// since they are not kept and the yard cannot tell whether they are the same.
// Nor is one on a device pairing, whose code is answered once and stored
// nowhere.
func (s *Store) repeatedApproval(ctx context.Context, id string, seq uint64, actor string, values map[string]string) *AskApproved {
	if len(values) > 0 {
		return nil
	}
	who, asks, err := s.asksFor(ctx, id, actor)
	if err != nil {
		return nil
	}
	r := answeredBy(asks, seq, who)
	if r == nil || r.Current.Answer.Ran == nil || r.Ask.Run != nil && IsDevicePairRun(r.Ask.Run.Argv) {
		return nil
	}
	out := recordedApproval(*r)
	out.Follows = recordedFollows(asks, seq)
	return out
}

// recordedApproval is what ApproveAsk answers for the approved ask r as its
// record holds it now: a carrying out that has ended since the approval shows
// its end, or its failure.
func recordedApproval(r ResolvedAsk) *AskApproved {
	ran := *r.Current.Answer.Ran
	out := &AskApproved{Bead: r.Note.Bead, Ask: r.Note.Seq, Asker: r.Note.Author, Argv: ran.Argv, Result: ran.Result, Command: ran.CommandOf(r.Ask.Run)}
	switch {
	case r.Ask.Run != nil:
		out.Does = r.Ask.Run.Does
	case r.Ask.DepotPush != nil:
		out.Does = r.Ask.DepotPush.Does
	}
	return out
}

// recordedFollows is what the follow-ons of the approved ask lead have done:
// each one approved, as its record holds it, and each that still waits. Nil
// where there is neither.
func recordedFollows(asks []ResolvedAsk, lead uint64) *FollowsRan {
	out := &FollowsRan{}
	for _, r := range asks {
		if f := following(r); f == nil || f.Lead != lead {
			continue
		}
		switch {
		case r.State == AskAnswered && r.Current.Answer.Ran != nil:
			out.Ran = append(out.Ran, *recordedApproval(r))
		case stands(r):
			out.Wait = append(out.Wait, r.Note.Seq)
		}
	}
	if len(out.Wait) > 0 {
		out.Refused = "the first approval did not run it, and the reason it gave then is not kept"
	}
	if len(out.Ran)+len(out.Wait) == 0 {
		return nil
	}
	return out
}
