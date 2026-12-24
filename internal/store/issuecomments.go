package store

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	bolt "go.etcd.io/bbolt"
)

// CommentCall is the name of the call a source declares for a comment on an
// issue: the call an agent is granted to post one, the grant the crew member a
// hook acts as must hold for the yard to post one in its name, and the call
// the daemon makes to post it where the source has no thread commands.
const CommentCall = "comment"

// reportedEntry is who reported the question or failed outcome that brought
// the bead into the stay entry names, the outcome, the group that owned it
// then and the stage it left, all "" where the stay began otherwise. Both are
// for the person to read; only a question is told to the issue.
func reportedEntry(tx *bolt.Tx, entry uint64) (actor, outcome, group, from string, err error) {
	var e Event
	if ok, err := get(tx, bEvents, seqKey(entry), &e); err != nil || !ok {
		return "", "", "", "", err
	}
	if outcome, _ := e.Data["outcome"].(string); outcome == questionOutcome || outcome == failedOutcome {
		group, _ = e.Data["group"].(string)
		from, _ = e.Data["from"].(string)
		return e.Actor, outcome, group, from, nil
	}
	return "", "", "", "", nil
}

// askComment says an ask on an issue, for a reader who has the issue and not
// the card: the question the card has, the lines it quotes under it, each
// option with what picking it does, and where the answer is given. The card's
// first context line is the bead's header with its branch, which is the
// yard's and no use there; the bead's id is in the question. Nor is the line of
// an earlier answer after it (hereBefore), which names a person. Answering on
// the issue is not offered: nothing reads a comment as an answer to a card.
func askComment(id string, ask Ask) string {
	var b strings.Builder
	fmt.Fprintf(&b, "**%s**\n", OneLine(ask.Question))
	for i, line := range ask.Context[min(1, len(ask.Context)):] {
		if i == 0 && strings.HasPrefix(line, "Here before: ") {
			continue
		}
		fmt.Fprintf(&b, "\n- %s", OneLine(line))
	}
	if len(ask.Options) > 0 {
		b.WriteString("\n\nThe options:\n")
		for i, o := range ask.Options {
			fmt.Fprintf(&b, "\n%d. **%s**", i+1, OneLine(o.Label))
			if o.Consequence != "" {
				fmt.Fprintf(&b, ": %s", OneLine(o.Consequence))
			}
		}
	}
	fmt.Fprintf(&b, "\n\nAnswer on the yard's card for %s: `yardr review` at the yard, or in footplate. A reply on this issue does not answer it.", id)
	return b.String()
}

// queueAskComments queues ask, put as the event seq that put row in stage is
// logged, as a comment on every issue row tracks. The first hook of a source by
// name makes it: a second would comment twice. A bead tracks at most one issue
// per source, so one comment goes to each.
func (w *wtx) queueAskComments(row *beadRow, seq uint64, stage string, ask Ask) error {
	body, told := askComment(row.ID, ask), map[string]bool{}
	return w.queueIssueChanges(row, seq, stage, func(h *Hook, c *IssueChange) bool {
		if told[h.Source] {
			return false
		}
		told[h.Source] = true
		c.ID, c.Key, c.Body = c.ID+commentID, newReplyKey(), body
		return true
	})
}

// commentGrant refuses a comment when the source declares no comment call, or
// the crew member holds no explicit grant of it. A general read grant cannot
// authorize a write, even when the source misdeclares its comment call as a
// read. Only the operator gives a grant for a comment on this source.
func commentGrant(tx *bolt.Tx, c *IssueChange) (IssueSkip, error) {
	_, d, err := sourceIn(tx, c.Source)
	if errors.Is(err, ErrNotFound) {
		return IssueSkip{Reason: SkipFailed, Detail: fmt.Sprintf("source %s is declared by no line or connector of this yard, so it has no %s call and the yard cannot post in it", c.Source, CommentCall)}, nil
	} else if err != nil {
		return IssueSkip{}, err
	}
	if _, ok := d.Call(CommentCall); !ok {
		return IssueSkip{Reason: SkipFailed, Detail: fmt.Sprintf("source %s declares no %s call, so the yard cannot post in it", c.Source, CommentCall)}, nil
	}
	var g SourceGrant
	if _, err := get(tx, bSourceGrants, grantKey(d.Name, Grantee{Crew: c.As}, ""), &g); err != nil {
		return IssueSkip{}, err
	}
	if !slices.Contains(g.Calls, CommentCall) {
		return IssueSkip{Reason: SkipNoGrant, Detail: fmt.Sprintf("crew member %s may not comment in %s: it holds no grant of the %s call. The operator allows it with yardr source grant %s %s --crew %s",
			c.As, c.Source, CommentCall, c.Source, CommentCall, c.As)}, nil
	}
	return IssueSkip{}, nil
}

// staleComment refuses a comment whose hook was removed, or whose bead is no
// longer in the stay the question was asked in: it may have gone on, or come
// back to the stage with a question of its own.
func staleComment(tx *bolt.Tx, c *IssueChange) (IssueSkip, error) {
	if tx.Bucket(bHooks).Get([]byte(c.Hook)) == nil {
		return IssueSkip{Reason: SkipStale, Detail: fmt.Sprintf("hook %s was removed before the question was commented", c.Hook)}, nil
	}
	entry, err := latestStayEntry(tx, c.Bead)
	if err != nil || entry == c.Seq {
		return IssueSkip{}, err
	}
	return IssueSkip{Reason: SkipStale, Detail: fmt.Sprintf("bead %s has left the stay the question was asked in (%s), so the issue is not told it", handlesIn(tx).of(c.Bead), c.Stage)}, nil
}

// commentNote is the note a posted comment leaves on its bead. Its first line
// is "comment <id>", the form the Result: note of a post has, so that whoever
// reads the issue's comments back can tell the yard's from the person's by the
// ids in the bead's notes.
func commentNote(c *IssueChange, a IssueAnswer) string {
	text := fmt.Sprintf("comment %s\nThe question asked of the person was commented on %s", a.Comment, c.URL)
	if a.CommentURL != "" {
		text += " (" + a.CommentURL + ")"
	}
	return text + "."
}
