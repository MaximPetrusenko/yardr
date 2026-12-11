package store

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	bolt "go.etcd.io/bbolt"
)

// TestErasedPageTombstoneAndClosedPageRetention checks what only package-internal
// code can inspect: the erased_pages bucket holds only {id, at} (no title,
// originator, file or note), Prune removes tombstones under DefaultRetention
// with events, and a closed page ages unerased.
func TestErasedPageTombstoneAndClosedPageRetention(t *testing.T) {
	// Sequential: the package's fake clock.
	ctx := context.Background()
	t0 := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	cur := t0
	was := clock
	clock = func() time.Time { return cur }
	t.Cleanup(func() { clock = was })

	s, err := openStore(t, filepath.Join(t.TempDir(), "yard.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close(ctx) })
	if err := s.SetSetting(ctx, OperatorSetting, "jo", "jo"); err != nil {
		t.Fatal(err)
	}
	ref, err := s.PutBlob(ctx, []byte("<!DOCTYPE html><html><body>secret</body></html>"))
	if err != nil {
		t.Fatal(err)
	}
	erased, err := s.PublishPage(ctx, NewPage{Title: "Secret Title", Files: []BlobFile{{Hash: ref.Hash, Name: "s.html"}}}, "jo")
	if err != nil {
		t.Fatal(err)
	}
	closed, err := s.PublishPage(ctx, NewPage{Title: "Closed Report", Files: []BlobFile{{Hash: ref.Hash, Name: "c.html"}}}, "jo")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CloseBead(ctx, closed.Bead.ID, "done", Expect{}, "jo"); err != nil {
		t.Fatal(err)
	}
	if err := s.ErasePage(ctx, erased.Bead.ID, "jo"); err != nil {
		t.Fatal(err)
	}

	// Verify tombstone carries only {id, at}.
	seen := 0
	if err := s.read(func(tx *bolt.Tx) error {
		return tx.Bucket(bErasedPages).ForEach(func(k, v []byte) error {
			seen++
			var raw map[string]any
			if err := json.Unmarshal(v, &raw); err != nil {
				return err
			}
			if len(raw) != 2 || raw["id"] != string(k) || raw["at"] == nil {
				t.Errorf("erased_pages[%s] = %v, want only {id, at}", k, raw)
			}
			return nil
		})
	}); err != nil {
		t.Fatal(err)
	}
	if seen != 2 { // handle and UUID
		t.Fatalf("erased_pages count = %d, want 2", seen)
	}

	// Advance past DefaultRetention.Events and Prune: tombstones go, closed page stays.
	cur = t0.Add(DefaultRetention.Events + time.Hour)
	if _, err := s.Prune(ctx, DefaultRetention, "jo"); err != nil {
		t.Fatal(err)
	}
	left := 0
	if err := s.read(func(tx *bolt.Tx) error {
		return tx.Bucket(bErasedPages).ForEach(func(_, _ []byte) error {
			left++
			return nil
		})
	}); err != nil {
		t.Fatal(err)
	}
	if left != 0 {
		t.Errorf("erased_pages after retention prune = %d, want 0", left)
	}
	if b, err := s.GetBead(ctx, closed.Bead.ID); err != nil || b.Status != "closed" {
		t.Errorf("closed page after retention prune = %+v, %v; want closed and unerased", b, err)
	}

	held, err := s.PublishPage(ctx, NewPage{Title: "Held", Files: []BlobFile{{Hash: ref.Hash, Name: "held.html"}}}, "jo")
	if err != nil {
		t.Fatal(err)
	}
	const sessionID = "held-session"
	if err := s.write(func(w *wtx) error {
		row, err := w.loadBead(held.Bead.ID)
		if err != nil {
			return err
		}
		sess := Session{ID: sessionID, Bead: row.UUID, Group: "builders", Stage: StagePage, State: "running", StartedAt: now()}
		if err := putSession(w.Tx, &sess); err != nil {
			return err
		}
		row.Session = &sess.ID
		return w.mintBead(row, "jo")
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.ErasePage(ctx, held.Bead.ID, "jo"); err == nil || !strings.Contains(err.Error(), sessionID) {
		t.Errorf("ErasePage while session names page = %v, want session %s refusal", err, sessionID)
	}

	// An unread inbox entry can retain later page events after their age
	// cutoff, so their tombstones must stay until those events are removed.
	retained, err := openStore(t, filepath.Join(t.TempDir(), "retained.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = retained.Close(ctx) })
	if err := retained.SetSetting(ctx, OperatorSetting, "jo", "jo"); err != nil {
		t.Fatal(err)
	}
	if _, err := retained.PutCrew(ctx, CrewMember{Name: "yardmaster", Runner: "herdr"}, "jo"); err != nil {
		t.Fatal(err)
	}
	if err := retained.CrewStarted(ctx, "yardmaster", map[string]any{"agent": "first"}); err != nil {
		t.Fatal(err)
	}
	if err := retained.Mail(ctx, "yardmaster", "unread", "jo"); err != nil {
		t.Fatal(err)
	}
	if err := retained.CrewStopped(ctx, "yardmaster", "restart"); err != nil {
		t.Fatal(err)
	}
	retainedBlob, err := retained.PutBlob(ctx, []byte("<!DOCTYPE html><html><body>retained</body></html>"))
	if err != nil {
		t.Fatal(err)
	}
	page, err := retained.PublishPage(ctx, NewPage{Title: "Retained", Files: []BlobFile{{Hash: retainedBlob.Hash, Name: "retained.html"}}}, "jo")
	if err != nil {
		t.Fatal(err)
	}
	if err := retained.ErasePage(ctx, page.Bead.ID, "jo"); err != nil {
		t.Fatal(err)
	}
	retentionStart := cur
	cur = retentionStart.Add(150 * time.Minute)
	if err := retained.CrewStarted(ctx, "yardmaster", map[string]any{"agent": "second"}); err != nil {
		t.Fatal(err)
	}
	cur = retentionStart.Add(3 * time.Hour)
	keep := Retention{Events: time.Hour, Inbox: 24 * time.Hour}
	if _, err := retained.Prune(ctx, keep, "jo"); err != nil {
		t.Fatal(err)
	}
	count := func(bucket []byte, prefix string) int {
		t.Helper()
		n := 0
		if err := retained.read(func(tx *bolt.Tx) error {
			n = len(keys(tx, bucket, prefix))
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := count(bErasedPages, ""); n != 2 {
		t.Errorf("tombstones with unread retained events = %d, want handle and UUID", n)
	}
	if n := count(bEventsBy, page.Bead.UUID+"\x00"); n == 0 {
		t.Error("the page events were pruned despite the unread inbox entry")
	}
	head, err := retained.Head(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := retained.AckInbox(ctx, "yardmaster", head); err != nil {
		t.Fatal(err)
	}
	if _, err := retained.Prune(ctx, keep, "jo"); err != nil {
		t.Fatal(err)
	}
	if n := count(bEventsBy, page.Bead.UUID+"\x00"); n != 0 {
		t.Errorf("page events after the inbox was read = %d, want none", n)
	}
	if n := count(bErasedPages, ""); n != 0 {
		t.Errorf("tombstones after their events were pruned = %d, want none", n)
	}
}
