package hooks

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"yardr.dev/yardr/internal/source"
)

// Opening a thread is the other outbound call: a crew member starts one in a
// source instead of answering in one. The rules are those of a reply: the
// CLI in the crew member's pane makes the call with the crew member's own
// credential, and the server only keeps the record.

// OpenerFor is ReplierFor for a source threads can be opened in, by Open.
func OpenerFor(source string, d *source.Declaration, home, mint string) (Declared, bool) {
	return capable(source, d, home, mint, Declared.openable)
}

// Openable lists the sources among decls a thread can be opened in, sorted.
func Openable(decls ...*source.Declaration) []string {
	return capableOf(decls, Declared.openable)
}

// Assignable lists the sources whose Open takes an assignee, of Openable's.
func Assignable(decls ...*source.Declaration) []string {
	return capableOf(decls, func(d Declared) bool { return d.openable() && d.Assignee() != "" })
}

// Place says what Open's `in` is in this source, for messages: "team" or
// "repository".
func (d Declared) Place() string { return d.D.Thread.Place }

// Assignee says which part of a person's identity in the source Open takes
// as assignee, source.AssigneeID or source.AssigneeKey; "" for a source whose
// Open assigns nobody.
func (d Declared) Assignee() string { return d.D.Thread.Assignee }

// Open starts a thread titled title, with body, in the place in, by
// thread.open: in {in, title, body, key, assignee?}, out {id, title,
// url}. The key marks the thread as Reply marks a comment, so a retry
// finds it with Opened instead of opening it twice. assignee is there
// only when the thread is opened assigned, which the caller asks of a
// source with thread.assignee alone.
func (d Declared) Open(ctx context.Context, in, title, body, key, assignee, cred string) (Thread, error) {
	input := map[string]any{"in": in, "title": title, "body": body, "key": key}
	if assignee != "" {
		input["assignee"] = assignee
	}
	var t Thread
	err := d.runThread(ctx, "thread.open", d.D.Thread.Open, input, cred, func(out []byte) error {
		var o struct {
			ID    string `json:"id"`
			Title string `json:"title"`
			URL   string `json:"url"`
		}
		if err := json.Unmarshal(out, &o); err != nil {
			return fmt.Errorf("its answer is no {id, title, url}: %v", err)
		}
		t = Thread{ID: firstOf(o.ID, key), Title: firstOf(o.Title, title), URL: o.URL}
		return nil
	})
	if err != nil {
		return Thread{}, err
	}
	return t, nil
}

// Opened finds the thread an earlier Open with key left in the place in,
// by thread.opened: in {in, key, since?}, out {id, title, url} or {} for
// none. A retry asks before it opens, so an attempt whose answer was lost
// is not opened twice. since is when the attempt was put on record, in
// RFC 3339, so the command can bound its search; a command that needs no
// bound ignores the field.
func (d Declared) Opened(ctx context.Context, in, key, cred string, since time.Time) (*Thread, error) {
	input := map[string]any{"in": in, "key": key}
	if !since.IsZero() {
		input["since"] = since.UTC().Format(time.RFC3339)
	}
	var found *Thread
	err := d.runThread(ctx, "thread.opened", d.D.Thread.Opened, input, cred, func(out []byte) error {
		var o struct {
			ID    string `json:"id"`
			Title string `json:"title"`
			URL   string `json:"url"`
		}
		if err := json.Unmarshal(out, &o); err != nil {
			return fmt.Errorf("its answer is no {id, title, url}: %v", err)
		}
		if o.ID != "" {
			found = &Thread{ID: o.ID, Title: o.Title, URL: o.URL}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return found, nil
}
