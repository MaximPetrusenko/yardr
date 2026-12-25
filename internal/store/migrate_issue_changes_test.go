package store_test

import (
	"context"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	bolt "go.etcd.io/bbolt"

	"yardr.dev/yardr/internal/agents"
	"yardr.dev/yardr/internal/store"
)

// A store of schema 38 has a bucket for the issue moves still to make and one
// for the comments still to post. Opened by this build, all that waited waits
// in one, as it was, and the old buckets are gone; the move and the comment
// that one event queued through one hook both end, each with its own event. The
// upgrade logs nothing on the bead, and the next start changes nothing.
//
// The fixture's bytes are the last build's of schema 38: commentYard with a map
// of new and decide on its hook, set_state and the comment grant, a bead that
// asked its question at new, and then one failed try of its first move and two
// of its comment.
func TestSchema38StoreCarriesIssueChanges(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "yard.db")
	copyFile(t, "testdata/schema38.db", path)
	if got := schemaOf(t, path); got != 38 {
		t.Fatalf("fixture schema = %d; want 38", got)
	}
	retry := time.Date(2026, 10, 5, 12, 0, 30, 0, time.UTC)
	at := func(s string) time.Time {
		v, err := time.Parse(time.RFC3339Nano, s)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	move := store.IssueChange{ID: "19/linear", Seq: 19, Hook: "linear", As: "yardmaster", Bead: "yard-1", Type: "task", Stage: "new", State: "started",
		Source: "linear", URL: commentIssue, At: at("2026-12-24T15:10:08.586516Z"), Attempts: 1, Error: "linear: 503", RetryAt: &retry}
	second := move
	second.ID, second.Seq, second.Stage, second.State, second.At = "22/linear", 22, "decide", "review", at("2026-12-24T15:10:08.586967Z")
	second.Attempts, second.Error, second.RetryAt = 0, "", nil
	comment := second
	comment.ID, comment.Type, comment.State, comment.At = "22/linear/comment", "", "", at("2026-12-24T15:10:08.588013Z")
	comment.Key, comment.Body = "ca7c7b0c-4ab4-47a8-a777-3b0fb1d54bb8", commentBody("yard-1")
	comment.Attempts, comment.Error, comment.RetryAt = 2, "linear: 502", &retry
	want := []store.IssueChange{move, second, comment}

	for _, pass := range []string{"the upgrade", "the next start"} {
		s, err := store.Open(path, agents.Catalogue())
		if err != nil {
			t.Fatalf("%s: %v", pass, err)
		}
		if got, err := s.IssueChanges(ctx); err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %+v, %v\nwant %+v", pass, got, err, want)
		}
		if e := lastEvent(t, s, "yard-1"); e.Seq != 23 {
			t.Errorf("%s: the bead's last event is %+v; want 23, the fixture's", pass, e)
		}
		if err := s.Close(ctx); err != nil {
			t.Fatal(err)
		}
		if got := schemaOf(t, path); got != 39 {
			t.Fatalf("%s: schema = %d; want 39", pass, got)
		}
	}
	db, err := bolt.Open(path, 0o600, nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = db.View(func(tx *bolt.Tx) error {
		for _, name := range []string{"issue_moves", "issue_comments"} {
			if tx.Bucket([]byte(name)) != nil {
				t.Errorf("bucket %s is still there", name)
			}
		}
		return nil
	})
	db.Close()

	s, err := store.Open(path, agents.Catalogue())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close(ctx)
	for _, c := range want[1:] {
		if skip, err := s.IssueChangeAllowed(ctx, c.ID); err != nil || skip.Reason != "" {
			t.Errorf("%s: allowed: %+v, %v", c.ID, skip, err)
		}
		if err := s.IssueChanged(ctx, c.ID, store.IssueAnswer{Status: "In Review", Comment: "6a1d"}); err != nil {
			t.Errorf("%s: %v", c.ID, err)
		}
	}
	if left, err := s.IssueChanges(ctx); err != nil || !reflect.DeepEqual(left, want[:1]) {
		t.Errorf("left %+v, %v; want the first move", left, err)
	}
	evs, err := s.EventsSince(ctx, 23, 0)
	if err != nil {
		t.Fatal(err)
	}
	var kinds []string
	for _, e := range evs {
		if strings.HasPrefix(e.Kind, "thread_") {
			kinds = append(kinds, e.Kind)
		}
	}
	if !slices.Equal(kinds, []string{"thread_state", "thread_comment"}) {
		t.Errorf("logged %v", kinds)
	}
}
