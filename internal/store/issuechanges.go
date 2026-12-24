package store

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	bolt "go.etcd.io/bbolt"
)

// bIssueChanges holds the issue changes still to make: <event seq>\x00<hook>
// for a move, <event seq>\x00<hook>/comment for a comment.
var bIssueChanges = []byte("issue_changes")

func init() { allBuckets = append(allBuckets, bIssueChanges) }

// commentID ends the ID of a comment. One event of a bead can both move its
// issue and ask its person a question, through one hook, and no hook's name
// has a slash.
const commentID = "/comment"

// IssueChange is a change to make to the issue a bead tracks, of one of two
// kinds. A move puts the issue in State, because the bead entered a stage a
// hook's map names. A comment puts Body on it, because the bead came to a
// stage on the outcome question and the yard put a card there for its person
// (putStageAsks): one who lives in the issue's source sees the question there
// as well, and answers on the card.
//
// It is written with the bead's event, in the same transaction, so that none
// is missed and none is made twice; the call to the source is made afterwards
// by the daemon, which holds the crew member's credential where the store
// never does, and the change is gone once IssueChanged or IssueChangeSkipped
// has logged how it ended. Until then it survives any restart.
//
// It keeps what the event meant when it was logged: the hook's crew member and
// word, the card's words and the link. Only the crew member's grant and
// credential are read when the call is made.
type IssueChange struct {
	// ID is "<seq>/<hook>", with "/comment" after it for a comment: one of
	// each kind per bead event and hook.
	ID   string `json:"id"`
	Seq  uint64 `json:"seq"` // the bead's event
	Hook string `json:"hook"`
	As   string `json:"as"`
	Bead string `json:"bead"` // stored as the UUID, returned as the handle
	Type string `json:"type,omitempty"`
	// Stage is the stage the bead entered. A comment is not posted once the
	// bead has left it.
	Stage string `json:"stage"`
	// State is the word the hook's map has for the stage: "" for a comment.
	State  string `json:"state,omitempty"`
	Source string `json:"source"`
	URL    string `json:"url"`
	Thread string `json:"thread,omitempty"`
	// Body is what a comment says, "" for a move: fixed when the card is put,
	// so that it says what the card does however long it waits. So is Key: the
	// comment's own id where the source takes one, so a retry after an answer
	// was lost finds the comment the first try left and posts nothing again.
	Key  string `json:"key,omitempty"`
	Body string `json:"body,omitempty"`
	// At is when the change was queued.
	At time.Time `json:"at"`
	// Attempts counts the calls that failed, Error is what the last one
	// said, and RetryAt when the next is due.
	Attempts int        `json:"attempts,omitempty"`
	Error    string     `json:"error,omitempty"`
	RetryAt  *time.Time `json:"retry_at,omitempty"`
}

// Why an issue change was not made, as thread_state_skipped and
// thread_comment_skipped name it.
const (
	SkipNoGrant = "no_grant"     // the crew member acted as may not make it in the source
	SkipPast    = "already_past" // the issue stands at or past the status
	SkipFailed  = "failed"       // the source failed for good
	// SkipStale is a comment that had stopped being the yard's to post before
	// it could be: the bead left the stay the question was asked in, so a
	// person who read it on the issue would read one already answered, or the
	// hook that asked it was removed, and what a hook had still to do is not
	// done behind the back of whoever removed it.
	SkipStale = "stale"
)

// issueChangeKey reads "<seq>/<hook>", an ID, into the key.
func issueChangeKey(id string) (string, error) {
	n, hook, ok := strings.Cut(id, "/")
	seq, err := strconv.ParseUint(n, 10, 64)
	if !ok || err != nil || hook == "" {
		return "", fmt.Errorf("issue change %q: want <event seq>/<hook>", id)
	}
	return join(seqKey(seq), hook), nil
}

// queueIssueChanges writes, as the event seq that put row in stage is logged,
// a change of every issue row tracks for each hook of its source that acts as
// a crew member: the one fill completes, or none where it reports false. A
// relates link changes nothing.
func (w *wtx) queueIssueChanges(row *beadRow, seq uint64, stage string, fill func(h *Hook, c *IssueChange) bool) error {
	links, err := beadLinks(w.Tx, row.UUID)
	if err != nil {
		return err
	}
	links = slices.DeleteFunc(links, func(l linkRow) bool { return l.Kind != LinkTracks })
	if len(links) == 0 {
		return nil
	}
	// Collected first: a hook is not read under the cursor a put moves.
	var changes []IssueChange
	err = each(w.Tx, bHooks, "", func(_ []byte, h *Hook) error {
		for _, l := range links {
			c := IssueChange{ID: fmt.Sprintf("%d/%s", seq, h.Name), Seq: seq, Hook: h.Name, As: h.As, Bead: row.UUID,
				Stage: stage, Source: l.Source, URL: l.URL, Thread: l.Thread, At: now()}
			if l.Source == h.Source && h.As != "" && fill(h, &c) {
				changes = append(changes, c)
			}
		}
		return nil
	})
	for _, c := range changes {
		if err == nil {
			err = putIssueChange(w.Tx, c)
		}
	}
	return err
}

func putIssueChange(tx *bolt.Tx, c IssueChange) error {
	key, err := issueChangeKey(c.ID)
	if err != nil {
		return err
	}
	return put(tx, bIssueChanges, key, c)
}

// queueIssueMoves queues a move by every hook with a map for the bead's type
// and stage.
func (w *wtx) queueIssueMoves(row *beadRow, seq uint64, stage string) error {
	return w.queueIssueChanges(row, seq, stage, func(h *Hook, c *IssueChange) (mapped bool) {
		c.Type = row.Type
		c.State, mapped = h.Map[MapKey(row.Type, stage)]
		return mapped
	})
}

// hearStage queues the issue moves of bead event e, when it is one that put
// the bead in another stage. A bead sent back to the stage it was in (open
// to open on failed) entered nothing. A bead's creation is heard by
// CreateBead instead, once its links are made.
func (w *wtx) hearStage(e *Event) error {
	if e.Kind != "advanced" {
		return nil
	}
	from, _ := e.Data["from"].(string)
	to, _ := e.Data["to"].(string)
	if to == "" || to == from {
		return nil
	}
	row := new(beadRow)
	if ok, err := get(w.Tx, bBeads, *e.Bead, row); err != nil || !ok {
		return err
	}
	return w.queueIssueMoves(row, e.Seq, to)
}

// hookMoves are the keys of the moves hook has still to make: the ones its
// removal drops. Its comments stay for the daemon to skip, which tells their
// beads.
func hookMoves(tx *bolt.Tx, hook string) ([]string, error) {
	var keys []string
	err := each(tx, bIssueChanges, "", func(k []byte, c *IssueChange) error {
		if c.Hook == hook && c.Body == "" {
			keys = append(keys, string(k))
		}
		return nil
	})
	return keys, err
}

// IssueChanges lists the issue changes still to make, oldest event first.
func (s *Store) IssueChanges(ctx context.Context) ([]IssueChange, error) {
	out := []IssueChange{}
	err := s.read(func(tx *bolt.Tx) error {
		h := handlesIn(tx)
		return each(tx, bIssueChanges, "", func(_ []byte, c *IssueChange) error {
			c.Bead = h.of(c.Bead)
			out = append(out, *c)
			return nil
		})
	})
	return out, err
}

// getIssueChange reads the change id names, and its key.
func getIssueChange(tx *bolt.Tx, id string) (key string, c *IssueChange, err error) {
	if key, err = issueChangeKey(id); err != nil {
		return "", nil, err
	}
	c = new(IssueChange)
	if ok, err := get(tx, bIssueChanges, key, c); err != nil {
		return "", nil, err
	} else if !ok {
		return "", nil, fmt.Errorf("issue change %s: %w", id, ErrNotFound)
	}
	return key, c, nil
}

// endIssueChange ends the change id names with the event end logs.
func (s *Store) endIssueChange(id string, end func(w *wtx, c *IssueChange) error) error {
	return s.write(func(w *wtx) error {
		key, c, err := getIssueChange(w.Tx, id)
		if err != nil {
			return err
		}
		if err := end(w, c); err != nil {
			return err
		}
		return w.Bucket(bIssueChanges).Delete([]byte(key))
	})
}

// IssueChangeFailed records a call that failed and when the next is due. No
// event is logged for a try: the change shows its last error while it waits
// (IssueChanges), and the event of its skip tells of one given up.
func (s *Store) IssueChangeFailed(ctx context.Context, id, reason string, retryAt time.Time) error {
	return s.write(func(w *wtx) error {
		key, c, err := getIssueChange(w.Tx, id)
		if err != nil {
			return err
		}
		at := retryAt.UTC()
		c.Attempts, c.Error, c.RetryAt = c.Attempts+1, reason, &at
		return put(w.Tx, bIssueChanges, key, c)
	})
}

// issueGrant refuses a change whose crew member may not make it: it is gone,
// or it does not hold what the kind takes, a definition that allows the source
// (SetState) for a move and commentGrant for a comment. A zero IssueSkip means
// it may.
func issueGrant(tx *bolt.Tx, c *IssueChange) (IssueSkip, error) {
	var r CrewMember
	if ok, err := get(tx, bCrew, c.As, &r); err != nil {
		return IssueSkip{}, err
	} else if !ok {
		return IssueSkip{Reason: SkipNoGrant, Detail: fmt.Sprintf("crew member %s, which hook %s acts as, is gone", c.As, c.Hook)}, nil
	}
	if c.Body != "" {
		return commentGrant(tx, c)
	}
	if !slices.Contains(r.MaySetState(), c.Source) {
		return IssueSkip{Reason: SkipNoGrant, Detail: fmt.Sprintf("crew member %s may not set the status of threads in %s: its definition does not allow it. The operator allows it with yardr crew set %s %s=%s",
			c.As, c.Source, c.As, SetState, strings.Join(append(r.MaySetState(), c.Source), ","))}, nil
	}
	return IssueSkip{}, nil
}

// IssueChangeAllowed says why the change id names may not be made: the crew
// member's refusal (issueGrant), or that a comment is stale (staleComment). A
// zero IssueSkip when it may. The daemon asks before it calls the source.
func (s *Store) IssueChangeAllowed(ctx context.Context, id string) (IssueSkip, error) {
	var skip IssueSkip
	err := s.read(func(tx *bolt.Tx) error {
		_, c, err := getIssueChange(tx, id)
		if err != nil {
			return err
		}
		if c.Body != "" {
			if skip, err = staleComment(tx, c); err != nil || skip.Reason != "" {
				return err
			}
		}
		skip, err = issueGrant(tx, c)
		return err
	})
	return skip, err
}

// data is what each event of the change says: the hook that caused it, the
// crew member acted as, the issue, the stage entered, the word a move's map has
// for it, the event that put the bead there, and what of extra is not "".
func (c *IssueChange) data(extra map[string]string) map[string]any {
	data := map[string]any{"hook": c.Hook, "crew": c.As, "source": c.Source, "url": c.URL, "stage": c.Stage, "cause": c.Seq}
	if c.State != "" {
		data["state"] = c.State
	}
	if c.Thread != "" {
		data["thread"] = c.Thread
	}
	for k, v := range extra {
		if v != "" {
			data[k] = v
		}
	}
	return data
}

// IssueAnswer is what the source answered of a change it took. Of a move, its
// thread and title, the status the issue was put in, the one it was in, and
// the word acted on when the source has no status for the one asked (see
// ThreadState). Of a comment, its id, the one the claim stage leaves out of
// the words it copies, and where it stands.
type IssueAnswer struct {
	Thread  string `json:"thread,omitempty"`
	Title   string `json:"title,omitempty"`
	Status  string `json:"status,omitempty"`
	Was     string `json:"was,omitempty"`
	Instead string `json:"instead,omitempty"`

	Comment    string `json:"comment,omitempty"`
	CommentURL string `json:"comment_url,omitempty"`
}

// IssueChanged ends the change id names: it was made. It logs thread_state on
// the bead, as StateSet does on a crew member's journal, or thread_comment
// with the note that has the comment's id on its first line. A change whose
// crew member may not make it (issueGrant) is refused, so nothing is on record
// that it was not allowed. Whether a comment is stale is not asked: it is on
// the issue already.
func (s *Store) IssueChanged(ctx context.Context, id string, a IssueAnswer) error {
	return s.endIssueChange(id, func(w *wtx, c *IssueChange) error {
		if skip, err := issueGrant(w.Tx, c); err != nil {
			return err
		} else if skip.Reason != "" {
			return fmt.Errorf("issue change %s: %s", id, skip.Detail)
		}
		actor := "hook:" + c.Hook
		if c.Body == "" {
			if a.Status == "" {
				return fmt.Errorf("issue change %s: the status set is required", id)
			}
			return w.event(c.Bead, "thread_state", actor, c.data(map[string]string{"thread": a.Thread, "title": a.Title, "status": a.Status, "was": a.Was, "instead": a.Instead}))
		}
		if a.Comment == "" {
			return fmt.Errorf("issue change %s: the id of the comment posted is required", id)
		}
		if err := w.event(c.Bead, "thread_comment", actor, c.data(map[string]string{"comment": a.Comment, "comment_url": a.CommentURL})); err != nil {
			return err
		}
		return w.addNote(c.Bead, NoteNote, commentNote(c, a), actor)
	})
}

// IssueSkip is why a change was not made: Reason is one of the Skip words,
// Detail says it in words, and Status is the status the issue was found in,
// when it was read.
type IssueSkip struct {
	Reason string `json:"reason"`
	Detail string `json:"detail,omitempty"`
	Status string `json:"status,omitempty"`
	Title  string `json:"title,omitempty"`
	Thread string `json:"thread,omitempty"`
}

// IssueChangeSkipped ends the change id names without it having been made, and
// logs thread_state_skipped or thread_comment_skipped on the bead with the
// reason.
func (s *Store) IssueChangeSkipped(ctx context.Context, id string, skip IssueSkip) error {
	if !slices.Contains([]string{SkipNoGrant, SkipPast, SkipFailed, SkipStale}, skip.Reason) {
		return fmt.Errorf("issue change %s: %q is no reason to skip it", id, skip.Reason)
	}
	return s.endIssueChange(id, func(w *wtx, c *IssueChange) error {
		data := c.data(map[string]string{"thread": skip.Thread, "title": skip.Title, "status": skip.Status,
			"reason": skip.Reason, "detail": skip.Detail})
		if c.Attempts > 0 {
			data["attempts"] = c.Attempts
		}
		if c.Body != "" {
			return w.event(c.Bead, "thread_comment_skipped", "hook:"+c.Hook, data)
		}
		return w.event(c.Bead, "thread_state_skipped", "hook:"+c.Hook, data)
	})
}
