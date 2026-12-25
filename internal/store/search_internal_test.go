package store

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	bolt "go.etcd.io/bbolt"
)

func searchYard(t testing.TB) *Store {
	t.Helper()
	s, err := openStore(t, filepath.Join(t.TempDir(), "yard.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close(context.Background()) })
	return s
}

// searched is what the yard itself finds by words, by id.
func searched(t testing.TB, s *Store, words string) []string {
	t.Helper()
	res, err := s.Search(context.Background(), words, false, false, "")
	if err != nil {
		t.Fatal(err)
	}
	return foundIDs(res)
}

func foundIDs(res *SearchResult) []string {
	ids := []string{}
	for _, b := range res.Beads {
		ids = append(ids, b.ID)
	}
	return ids
}

// sameAsFresh holds the kept list to one read from the file now.
func sameAsFresh(t *testing.T, s *Store, after string) {
	t.Helper()
	kept, err := s.search.current(s)
	if err != nil {
		t.Fatal(err)
	}
	fresh, err := new(searchList).current(s)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(kept, fresh) {
		t.Errorf("after %s the kept list has %d beads and is not the file's %d", after, len(kept), len(fresh))
	}
}

// One store stays open and the search follows every kind of write to a bead.
// A search after no write reads no bead, and one after a write that failed
// finds what stood before it.
func TestSearchFollowsWrites(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := searchYard(t)
	if got := searched(t, s, "gate"); len(got) != 0 {
		t.Fatalf("an empty yard finds %v", got)
	}
	do := func(_ any, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	make := func(id, title string) {
		t.Helper()
		do(s.CreateBead(ctx, NewBead{ID: id, Title: title, Type: "task"}, "me"))
	}
	title := "Mend the fence"
	typ := TypeMemory
	steps := []struct {
		name  string
		write func()
		words string
		want  []string
	}{
		{"create", func() { make("yd-one", "Paint the gate"); make("yd-two", "Oil the gate") }, "gate", []string{"yd-two", "yd-one"}},
		{"retitle", func() { do(s.UpdateBead(ctx, "yd-one", BeadPatch{Title: &title}, Expect{}, "me")) }, "fence", []string{"yd-one"}},
		{"retitle, by the old title", func() {}, "gate", []string{"yd-two"}},
		{"label", func() { do(s.UpdateBead(ctx, "yd-one", BeadPatch{AddLabels: []string{"spring"}}, Expect{}, "me")) }, "spring", []string{"yd-one"}},
		{"move", func() { do(s.Advance(ctx, "yd-one", "inspection", Expect{}, "me")) }, "inspection", []string{"yd-one"}},
		{"close", func() { make("yd-old", "A fence"); do(s.CloseBead(ctx, "yd-one", "done", Expect{}, "me")) }, "fence", []string{"yd-old", "yd-one"}},
		{"reopen", func() { do(s.Reopen(ctx, "yd-one", Expect{}, "me")) }, "fence", []string{"yd-one", "yd-old"}},
		{"to a memory", func() { do(s.UpdateBead(ctx, "yd-old", BeadPatch{Type: &typ}, Expect{}, "me")) }, "fence", []string{"yd-one"}},
		{"removal", func() {
			do(nil, s.write(func(w *wtx) error {
				row, err := w.loadBead("yd-one")
				if err == nil {
					_, err = w.deleteBeadRecords(row)
				}
				return err
			}))
		}, "fence", []string{}},
	}
	for _, c := range steps {
		c.write()
		if got := searched(t, s, c.words); !slices.Equal(got, c.want) {
			t.Errorf("%s: %q finds %v, want %v", c.name, c.words, got, c.want)
		}
		sameAsFresh(t, s, c.name)
	}

	// A fold closes its members and makes their carrier.
	make("yd-left", "Sweep the left yard")
	make("yd-right", "Sweep the right yard")
	carrier, err := s.FoldBeads(ctx, []string{"yd-left", "yd-right"}, FoldOptions{To: "ready", Title: "Sweep the yards"}, "me")
	if err != nil {
		t.Fatal(err)
	}
	if got := searched(t, s, "sweep"); len(got) != 3 || got[0] != carrier.ID {
		t.Errorf("after a fold sweep finds %v, want the open carrier %s before its closed members", got, carrier.ID)
	}
	sameAsFresh(t, s, "a fold")

	reads := s.beadReads.Load()
	searched(t, s, "sweep")
	if n := s.beadReads.Load() - reads; n != 0 {
		t.Errorf("a search after no write read %d beads, want none", n)
	}
	if _, err := s.UpdateBead(ctx, "yd-two", BeadPatch{Title: &title}, Expect{Revision: "stale"}, "me"); !errors.Is(err, ErrConflict) {
		t.Fatalf("the stale write: %v, want it refused", err)
	}
	if err := s.write(func(w *wtx) error {
		row, err := w.loadBead("yd-two")
		if err != nil {
			return err
		}
		row.Title = title
		if err := w.mintBead(row); err != nil {
			return err
		}
		return errors.New("refused after the bead was written")
	}); err == nil {
		t.Fatal("the failing write passed")
	}
	if got := searched(t, s, "gate"); !slices.Equal(got, []string{"yd-two"}) {
		t.Errorf("after a write that failed gate finds %v, want the bead as it was", got)
	}
	sameAsFresh(t, s, "a write that failed")
}

// A search that comes between a write's change and its commit reads the bead
// as it was, and the next search after the commit still finds it as it is.
func TestSearchDuringAWrite(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := searchYard(t)
	if _, err := s.CreateBead(ctx, NewBead{ID: "yd-one", Title: "Paint the gate"}, "me"); err != nil {
		t.Fatal(err)
	}
	searched(t, s, "gate")
	attempts := 0
	s.afterWriteAttempt = func() error {
		if got := searched(t, s, "gate"); !slices.Equal(got, []string{"yd-one"}) {
			t.Errorf("before the commit gate finds %v, want the bead as it was", got)
		}
		if attempts++; attempts == 1 {
			return errors.New("forced batch rollback")
		}
		return nil
	}
	title := "Mend the fence"
	_, err := s.UpdateBead(ctx, "yd-one", BeadPatch{Title: &title}, Expect{}, "me")
	s.afterWriteAttempt = nil
	if err != nil || attempts != 2 {
		t.Fatalf("the write: %v after %d attempts, want it done on the second", err, attempts)
	}
	if got := searched(t, s, "fence"); !slices.Equal(got, []string{"yd-one"}) {
		t.Errorf("after the commit fence finds %v, want yd-one", got)
	}
	sameAsFresh(t, s, "the commit")
}

// Writers and searches at once leave the list as the file has it.
func TestSearchBesideWriters(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := searchYard(t)
	var wg sync.WaitGroup
	for w := range 4 {
		wg.Add(2)
		go func() {
			defer wg.Done()
			for i := range 10 {
				id := fmt.Sprintf("yd-w%dn%d", w, i)
				if _, err := s.CreateBead(ctx, NewBead{ID: id, Title: "Paint the gate"}, "me"); err != nil {
					t.Error(err)
					return
				}
				title := fmt.Sprintf("Mend fence %d", i)
				if _, err := s.UpdateBead(ctx, id, BeadPatch{Title: &title}, Expect{}, "me"); err != nil {
					t.Error(err)
				}
				if i%2 == 0 {
					if _, err := s.CloseBead(ctx, id, "done", Expect{}, "me"); err != nil {
						t.Error(err)
					}
				}
			}
		}()
		go func() {
			defer wg.Done()
			for range 20 {
				if _, err := s.Search(ctx, "gate", true, true, ""); err != nil {
					t.Error(err)
				}
			}
		}()
	}
	wg.Wait()
	sameAsFresh(t, s, "the writers")
	res, err := s.Search(ctx, "fence", false, false, "")
	if err != nil || len(res.Beads) != SearchBeads || res.More != 40-SearchBeads {
		t.Errorf("fence finds %d beads and %d more (%v), want 40 in all", len(res.Beads), res.More, err)
	}
}

// A full search reads the bodies and plain notes: of a bead closed long ago
// only with all, and until its time is up or its caller leaves.
func TestSearchFull(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := searchYard(t)
	for _, b := range []NewBead{
		{ID: "yd-body", Title: "Order bricks", Body: "Ask the Quarry first."},
		{ID: "yd-note", Title: "Order sand"},
		{ID: "yd-title", Title: "Visit the quarry"},
		{ID: "yd-recent", Title: "Closed lately", Body: "quarry"},
		{ID: "yd-old", Title: "Closed long ago", Body: "quarry"},
	} {
		if _, err := s.CreateBead(ctx, b, "me"); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.AddNote(ctx, "yd-note", "The quarry is shut on Mondays.", "me"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddAsk(ctx, "yd-note", Ask{Question: "Which pit?", To: "me", Context: []string{"limestone or chalk"}, Options: []AskOption{{Label: "chalk", Consequence: "dig there"}, {Label: "limestone", Consequence: "dig here"}}}, "me"); err != nil {
		t.Fatal(err)
	}
	for id, days := range map[string]int{"yd-recent": 29, "yd-old": 31} {
		if _, err := s.CloseBead(ctx, id, "done", Expect{}, "me"); err != nil {
			t.Fatal(err)
		}
		if err := s.write(func(w *wtx) error {
			row, err := w.loadBead(id)
			if err != nil {
				return err
			}
			at := row.ClosedAt.Add(-time.Duration(days) * 24 * time.Hour)
			row.ClosedAt = &at
			return w.mintBead(row)
		}); err != nil {
			t.Fatal(err)
		}
	}
	gone, leave := context.WithCancel(ctx)
	leave()
	for _, c := range []struct {
		name      string
		ctx       context.Context
		words     string
		full, all bool
		within    time.Duration
		want      []string // id and in
		cut       bool
	}{
		{"titles alone", ctx, "quarry", false, false, time.Hour, []string{"yd-title"}, false},
		{"full", ctx, "quarry", true, false, time.Hour, []string{"yd-title", "yd-body text", "yd-recent text", "yd-note note"}, false},
		{"full and all", ctx, "quarry", true, true, time.Hour, []string{"yd-title", "yd-body text", "yd-old text", "yd-recent text", "yd-note note"}, false},
		{"a word of the title and one of a note", ctx, "sand Mondays", true, false, time.Hour, []string{"yd-note note"}, false},
		{"an ask", ctx, "chalk", true, true, time.Hour, []string{}, false},
		{"out of time", ctx, "quarry", true, true, 0, []string{"yd-title"}, true},
		{"the caller left", gone, "quarry", true, true, time.Hour, []string{"yd-title"}, true},
	} {
		res, err := s.searchWithin(c.ctx, c.words, c.full, c.all, "", c.within)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		got := []string{}
		for _, b := range res.Beads {
			got = append(got, strings.TrimSpace(b.ID+" "+b.In))
		}
		// yd-old and yd-recent were closed in either order.
		if len(got) == 5 {
			slices.Sort(got[2:4])
		}
		if !slices.Equal(got, c.want) || res.Cut != c.cut {
			t.Errorf("%s: found %v, cut %v, want %v, %v", c.name, got, res.Cut, c.want, c.cut)
		}
	}
	hidden := searchYard(t)
	if _, err := hidden.CreateBead(ctx, NewBead{ID: "yd-hidden", Title: "Private", Body: "secret phrase"}, "me"); err != nil {
		t.Fatal(err)
	}
	hidden.SetPolicy(storePolicyFunc(func(ctx context.Context, tx *bolt.Tx, actor string, act Action, obj Object) error {
		if act == ActSee && actor == "sam" && obj.Name == "yd-hidden" {
			return ErrNotFound
		}
		return CorePolicy.May(ctx, tx, actor, act, obj)
	}))
	res, err := hidden.searchWithin(ctx, "secret", true, true, "sam", 0)
	if err != nil || len(res.Beads) != 0 || res.More != 0 || res.Cut {
		t.Errorf("sam finds hidden text as %+v (%v), want no result or cut", res, err)
	}
}

// The quick part of a search over 70,000 beads, the list filled: ten times a
// busy yard. The bead that asked for it wants it under 30 ms.
func BenchmarkSearch(b *testing.B) {
	s := searchYard(b)
	words := strings.Fields("wall sidebar order remember width stage flow route mail card page link edge token yard crew depot line group session")
	depot := "yard"
	const n = 70000
	for at := 0; at < n; at += 5000 {
		if err := s.write(func(w *wtx) error {
			for i := at; i < at+5000; i++ {
				var u [16]byte
				binary.BigEndian.PutUint64(u[:8], uuidHigh(time.Now()))
				binary.BigEndian.PutUint64(u[8:], uint64(i))
				row := &beadRow{Bead: Bead{UUID: formatUUID(u), ID: fmt.Sprintf("yard-%05x", i), Type: "task", Stage: "merged", Status: "closed", Depot: &depot,
					Title:  fmt.Sprintf("Keep the %s of a %s where the %s was %d", words[i%20], words[(i/20)%20], words[(i/7)%20], i),
					Labels: []string{"kind:fix", "shaped"}, CreatedAt: now()}}
				if err := w.mintBead(row); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			b.Fatal(err)
		}
	}
	searched(b, s, "wall")
	for _, words := range []string{"e", "wall", "side wid", "zzzz", "11170"} {
		b.Run(words, func(b *testing.B) {
			for b.Loop() {
				searched(b, s, words)
			}
		})
	}
	b.Run("after a write", func(b *testing.B) {
		var first string
		if err := s.read(func(tx *bolt.Tx) error {
			k, _ := tx.Bucket(bBeads).Cursor().First()
			first = string(k)
			return nil
		}); err != nil {
			b.Fatal(err)
		}
		for b.Loop() {
			s.search.mark([]string{first})
			searched(b, s, "wall")
		}
	})
}
