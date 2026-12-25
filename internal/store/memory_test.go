package store_test

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"yardr.dev/yardr/internal/peer"
	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/storetest"
)

func TestRememberReplaces(t *testing.T) {
	t.Parallel()
	s, own := storetest.NewOwned(t)
	ctx := context.Background()

	old1, err := s.Remember(ctx, store.NewMemory{Title: "Backups run at midnight", Scope: "crew:shaper"}, "shaper")
	if err != nil {
		t.Fatal(err)
	}
	old2, err := s.Remember(ctx, store.NewMemory{Title: "Backups run hourly", Scope: "crew:shaper"}, "shaper")
	if err != nil {
		t.Fatal(err)
	}
	shared, err := s.Remember(ctx, store.NewMemory{Title: "Shared rule", Scope: "all"}, "yardmaster")
	if err != nil {
		t.Fatal(err)
	}
	task, err := s.CreateBead(ctx, store.NewBead{Title: "Not a memory", Type: "task"}, "me")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AddDep(ctx, old1.ID, task.ID, store.DepBlocks, "", "review", "shaper"); err != nil {
		t.Fatal(err)
	}

	// One Remember call creates the replacement, closes each named open memory
	// with "replaced by <new>", and records the replaces edges.
	rep, err := s.Remember(ctx, store.NewMemory{
		Title:    "Backups run at 03:00",
		Body:     "After the nightly rebuild.",
		Scope:    "crew:shaper",
		Replaces: []string{old1.ID, old2.ID},
	}, "shaper")
	if err != nil {
		t.Fatalf("Remember with Replaces: %v", err)
	}
	wantReason := "replaced by " + rep.ID
	for _, id := range []string{old1.ID, old2.ID} {
		got, err := s.GetBead(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if got.Status != "closed" || got.CloseReason == nil || *got.CloseReason != wantReason {
			t.Fatalf("%s after replace: status=%q reason=%v, want closed %q", id, got.Status, got.CloseReason, wantReason)
		}
	}
	deps, err := s.Deps(ctx, rep.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(deps) != 2 {
		t.Fatalf("Deps(%s) = %+v, want 2 replaces edges", rep.ID, deps)
	}
	seenTo := map[string]bool{}
	for _, d := range deps {
		if d.From != rep.ID || d.Kind != store.DepReplaces {
			t.Fatalf("unexpected dep %+v", d)
		}
		seenTo[d.To] = true
	}
	if !seenTo[old1.ID] || !seenTo[old2.ID] {
		t.Fatalf("replaces edges to %v, want %s and %s", seenTo, old1.ID, old2.ID)
	}
	wantGate(t, s, ctx, task.ID, []gateEvent{
		{kind: "reblocked", blockers: []string{old1.ID}},
		{kind: "unblocked", blockers: []string{old1.ID}},
	})
	rec, err := s.Recall(ctx, "crew:shaper", "Backups")
	if err != nil {
		t.Fatal(err)
	}
	if len(rec.Memories) != 1 || rec.Memories[0].ID != rep.ID {
		t.Fatalf("Recall after replace = %+v, want only %s", rec.Memories, rep.ID)
	}

	// An all-scoped memory replaces another all-scoped memory.
	sharedRep, err := s.Remember(ctx, store.NewMemory{
		Title:    "Updated shared rule",
		Scope:    "all",
		Replaces: []string{shared.ID},
	}, "yardmaster")
	if err != nil {
		t.Fatalf("Remember replacing all memory: %v", err)
	}
	if got, err := s.GetBead(ctx, shared.ID); err != nil || got.Status != "closed" || got.CloseReason == nil || *got.CloseReason != "replaced by "+sharedRep.ID {
		t.Fatalf("shared after replace = %+v, %v", got, err)
	}

	// An already-closed memory keeps its old close reason and ClosedAt while
	// still receiving the new memory and replaces edge.
	already, err := s.Remember(ctx, store.NewMemory{Title: "Old fact", Scope: "crew:shaper"}, "shaper")
	if err != nil {
		t.Fatal(err)
	}
	alreadyClosed, err := s.CloseBead(ctx, already.ID, "no longer holds", store.Expect{}, "shaper")
	if err != nil {
		t.Fatal(err)
	}
	afterClosed, err := s.Remember(ctx, store.NewMemory{
		Title:    "Fresh fact",
		Scope:    "crew:shaper",
		Replaces: []string{already.ID},
	}, "shaper")
	if err != nil {
		t.Fatalf("Remember replacing already-closed memory: %v", err)
	}
	gotAlready, err := s.GetBead(ctx, already.ID)
	if err != nil {
		t.Fatal(err)
	}
	if gotAlready.CloseReason == nil || *gotAlready.CloseReason != "no longer holds" {
		t.Fatalf("already-closed reason changed to %v, want %q", gotAlready.CloseReason, "no longer holds")
	}
	if gotAlready.ClosedAt == nil || !gotAlready.ClosedAt.Equal(*alreadyClosed.ClosedAt) {
		t.Fatalf("already-closed ClosedAt changed from %v to %v", alreadyClosed.ClosedAt, gotAlready.ClosedAt)
	}
	if deps, err := s.Deps(ctx, afterClosed.ID); err != nil || len(deps) != 1 || deps[0].Kind != store.DepReplaces || deps[0].To != already.ID {
		t.Fatalf("Deps(%s) = %+v, %v; want replaces -> %s", afterClosed.ID, deps, err, already.ID)
	}

	// Refusals: missing id, duplicate, non-memory, different scope, and partial
	// bad list each write nothing and name the id and reason.
	for _, tc := range []struct {
		name    string
		mem     store.NewMemory
		wantErr []string
		isErr   error
	}{
		{
			name:    "missing id",
			mem:     store.NewMemory{Title: "x", Scope: "crew:shaper", Replaces: []string{"mem-missing"}},
			wantErr: []string{"mem-missing", "not found"},
			isErr:   store.ErrNotFound,
		},
		{
			name:    "non-memory bead",
			mem:     store.NewMemory{Title: "x", Scope: "all", Replaces: []string{task.ID}},
			wantErr: []string{task.ID, "not a memory"},
		},
		{
			name:    "different scope all vs crew",
			mem:     store.NewMemory{Title: "x", Scope: "all", Replaces: []string{rep.ID}},
			wantErr: []string{rep.ID, `scope is "crew:shaper", not "all"`},
		},
		{
			name:    "different scope crew vs all",
			mem:     store.NewMemory{Title: "x", Scope: "crew:shaper", Replaces: []string{sharedRep.ID}},
			wantErr: []string{sharedRep.ID, `scope is "all", not "crew:shaper"`},
		},
		{
			name:    "duplicate target",
			mem:     store.NewMemory{Title: "x", Scope: "crew:shaper", Replaces: []string{rep.ID, rep.ID}},
			wantErr: []string{rep.ID, "named twice"},
		},
		{
			name:    "atomic rollback on second bad id",
			mem:     store.NewMemory{Title: "x", Scope: "crew:shaper", Replaces: []string{rep.ID, "mem-missing"}},
			wantErr: []string{"mem-missing", "not found"},
			isErr:   store.ErrNotFound,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			head, err := s.Head(ctx)
			if err != nil {
				t.Fatal(err)
			}
			_, err = s.Remember(ctx, tc.mem, "shaper")
			if err == nil {
				t.Fatalf("Remember succeeded, want error containing %v", tc.wantErr)
			}
			for _, sub := range tc.wantErr {
				if !strings.Contains(err.Error(), sub) {
					t.Errorf("error %q missing %q", err, sub)
				}
			}
			if tc.isErr != nil && !errors.Is(err, tc.isErr) {
				t.Errorf("error %v does not wrap %v", err, tc.isErr)
			}
			if now, err := s.Head(ctx); err != nil || now != head {
				t.Errorf("refused Remember logged %d events (err=%v)", now-head, err)
			}
		})
	}
	if got, err := s.GetBead(ctx, rep.ID); err != nil || got.Status != "open" {
		t.Fatalf("%s was closed by a refused Remember: %+v, %v", rep.ID, got, err)
	}

	// A bead agent's pane is refused by checkCloseOwn and writes nothing.
	if err := s.PutGroup(ctx, store.Group{Name: "builders", Runner: "herdr", Config: map[string]any{}}, "me"); err != nil {
		t.Fatal(err)
	}
	sess, err := s.Claim(ctx, task.ID, "builders", "new", "builder")
	if err != nil {
		t.Fatal(err)
	}
	me := os.Getpid()
	handle := map[string]any{"agent": task.ID + "-new", "shell_pid": me}
	if st, err := peer.Describe(me); err == nil {
		handle["shell_start"] = st.Start
	}
	if err := s.MarkRunning(ctx, sess.ID, handle); err != nil {
		t.Fatal(err)
	}
	pane := store.WithCaller(ctx, me)
	head, err := own.Head(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, err = own.Remember(pane, store.NewMemory{Title: "From bead agent", Scope: "crew:shaper", Replaces: []string{rep.ID}}, "builder")
	if err == nil || !strings.Contains(err.Error(), rep.ID) || !strings.Contains(err.Error(), "may close only its own bead") {
		t.Fatalf("bead agent Remember = %v, want checkCloseOwn refusal naming %s", err, rep.ID)
	}
	if now, err := own.Head(ctx); err != nil || now != head {
		t.Fatalf("refused bead agent Remember logged %d events (err=%v)", now-head, err)
	}
	if got, err := own.GetBead(ctx, rep.ID); err != nil || got.Status != "open" {
		t.Fatalf("%s was closed by bead agent: %+v, %v", rep.ID, got, err)
	}
}

// Sequential: uses store.SetClockForTest to age memories past MemoryDueAfter.
func TestPrimeDueMemories(t *testing.T) {
	s := storetest.New(t)
	ctx := context.Background()
	base := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	at := base
	store.SetClockForTest(func() time.Time { return at })
	t.Cleanup(func() { store.SetClockForTest(time.Now) })

	if _, err := s.AddUser(ctx, "jo", "jo"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSetting(ctx, store.OperatorSetting, "jo", "jo"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PutCrew(ctx, store.CrewMember{Name: "shaper", Runner: "herdr", Config: map[string]any{"for": "jo", "env_for_jo": "/tmp/jo.env"}}, "jo"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PutCrew(ctx, store.CrewMember{Name: "keeper", Runner: "herdr"}, "jo"); err != nil {
		t.Fatal(err)
	}

	rememberAt := func(age time.Duration, title, scope string) *store.Bead {
		t.Helper()
		at = base.Add(-age)
		b, err := s.Remember(ctx, store.NewMemory{Title: title, Scope: scope}, "me")
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	const day = 24 * time.Hour
	closedOld := rememberAt(95*day, "Closed ancient", "crew:shaper")
	if _, err := s.CloseBead(ctx, closedOld.ID, "done", store.Expect{}, "me"); err != nil {
		t.Fatal(err)
	}
	m90 := rememberAt(90*day, "Oldest own", "crew:shaper")
	m80All := rememberAt(80*day, "Old shared", "all")
	rememberAt(75*day, "Other crew old", "crew:keeper")
	m70 := rememberAt(70*day, "Third due", "crew:shaper")
	m65 := rememberAt(65*day, "Fourth due", "crew:shaper")
	rememberAt(store.MemoryDueAfter, "Exact boundary", "crew:shaper")
	m10 := rememberAt(10*day, "Fresh own", "crew:shaper")

	at = base
	p, err := s.CrewPrimeFor(ctx, "shaper", "")
	if err != nil {
		t.Fatal(err)
	}
	if p.DueMemoriesTotal != 4 || len(p.DueMemories) != store.PrimeDueMemories {
		t.Fatalf("due = %d of %d, want %d of 4: %+v", len(p.DueMemories), p.DueMemoriesTotal, store.PrimeDueMemories, p.DueMemories)
	}
	wantDue := []string{m90.ID, m80All.ID, m70.ID}
	for i, want := range wantDue {
		if p.DueMemories[i].ID != want {
			t.Fatalf("due[%d] = %s, want %s (all: %+v)", i, p.DueMemories[i].ID, want, p.DueMemories)
		}
	}
	// Titles are newest first by creation, never another member's scope.
	if len(p.Memories) != 6 || p.Memories[0].ID != m10.ID || p.Memories[len(p.Memories)-1].ID != m90.ID {
		t.Fatalf("memories = %+v, want 6 in creation order (%s first, %s last)", p.Memories, m10.ID, m90.ID)
	}

	// A note and a body rewrite neither keep a memory nor move it up in titles.
	if err := s.AddNote(ctx, m90.ID, "not a keep", "shaper"); err != nil {
		t.Fatal(err)
	}
	rewritten := "updated text"
	if _, err := s.UpdateBead(ctx, m90.ID, store.BeadPatch{Body: &rewritten}, store.Expect{}, "shaper"); err != nil {
		t.Fatal(err)
	}
	p, err = s.CrewPrimeFor(ctx, "shaper", "")
	if err != nil {
		t.Fatal(err)
	}
	if p.DueMemoriesTotal != 4 || p.DueMemories[0].ID != m90.ID {
		t.Fatalf("note/rewrite kept %s: due=%+v total=%d", m90.ID, p.DueMemories, p.DueMemoriesTotal)
	}
	if p.Memories[0].ID != m10.ID || p.Memories[len(p.Memories)-1].ID != m90.ID {
		t.Fatalf("rewrite moved %s in titles: %+v", m90.ID, p.Memories)
	}

	// Keeping m90 quiets it for MemoryDueAfter and leaves its title order intact.
	keptAt := at.UTC().Format(time.RFC3339)
	if _, err := s.UpdateBead(ctx, m90.ID, store.BeadPatch{Metadata: map[string]any{"kept_at": keptAt}}, store.Expect{}, "shaper"); err != nil {
		t.Fatal(err)
	}
	p, err = s.CrewPrimeFor(ctx, "shaper", "")
	if err != nil {
		t.Fatal(err)
	}
	wantAfterKeep := []string{m80All.ID, m70.ID, m65.ID}
	if p.DueMemoriesTotal != 3 || len(p.DueMemories) != 3 {
		t.Fatalf("after keep: due %d of %d, want 3 of 3", len(p.DueMemories), p.DueMemoriesTotal)
	}
	for i, want := range wantAfterKeep {
		if p.DueMemories[i].ID != want {
			t.Fatalf("after keep due[%d] = %s, want %s", i, p.DueMemories[i].ID, want)
		}
	}
	if p.Memories[0].ID != m10.ID || p.Memories[len(p.Memories)-1].ID != m90.ID {
		t.Fatalf("keep moved %s in titles: %+v", m90.ID, p.Memories)
	}
	if last := p.Memories[len(p.Memories)-1]; last.KeptAt == nil || !last.KeptAt.Equal(at) {
		t.Fatalf("KeptAt = %v, want %v", last.KeptAt, at)
	}

	// One member keeping an "all" memory settles it for every other member too.
	if _, err := s.UpdateBead(ctx, m80All.ID, store.BeadPatch{Metadata: map[string]any{"kept_at": keptAt}}, store.Expect{}, "shaper"); err != nil {
		t.Fatal(err)
	}
	kp, err := s.CrewPrimeFor(ctx, "keeper", "")
	if err != nil {
		t.Fatal(err)
	}
	if kp.DueMemoriesTotal != 1 || len(kp.DueMemories) != 1 || kp.DueMemories[0].Title != "Other crew old" {
		t.Fatalf("keeper due after shaper kept all memory = %+v (total %d)", kp.DueMemories, kp.DueMemoriesTotal)
	}

	// A conversation session carries no due memories.
	conv, err := s.CrewPrimeFor(ctx, "shaper", "jo")
	if err != nil {
		t.Fatal(err)
	}
	if len(conv.DueMemories) != 0 || conv.DueMemoriesTotal != 0 {
		t.Fatalf("conversation prime carried due memories: %+v (total %d)", conv.DueMemories, conv.DueMemoriesTotal)
	}

	// m90 stays quiet at exactly MemoryDueAfter and comes due again 1s past it.
	at = base.Add(store.MemoryDueAfter)
	p, err = s.CrewPrimeFor(ctx, "shaper", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range p.DueMemories {
		if m.ID == m90.ID {
			t.Fatalf("%s came due at exact MemoryDueAfter", m90.ID)
		}
	}
	at = base.Add(store.MemoryDueAfter + time.Second)
	p, err = s.CrewPrimeFor(ctx, "shaper", "")
	if err != nil {
		t.Fatal(err)
	}
	// m70, m65, boundary, m10, m90, m80All are all due now (6 total).
	if p.DueMemoriesTotal != 6 {
		t.Fatalf("due total after 60d+1s = %d, want 6", p.DueMemoriesTotal)
	}
	// Keeping the others surfaces m90 as due again.
	later := at.UTC().Format(time.RFC3339)
	for _, m := range p.Memories {
		if m.ID == m90.ID {
			continue
		}
		if _, err := s.UpdateBead(ctx, m.ID, store.BeadPatch{Metadata: map[string]any{"kept_at": later}}, store.Expect{}, "shaper"); err != nil {
			t.Fatal(err)
		}
	}
	p, err = s.CrewPrimeFor(ctx, "shaper", "")
	if err != nil {
		t.Fatal(err)
	}
	if p.DueMemoriesTotal != 1 || len(p.DueMemories) != 1 || p.DueMemories[0].ID != m90.ID {
		t.Fatalf("after 60d+1s due = %+v (total %d), want only %s", p.DueMemories, p.DueMemoriesTotal, m90.ID)
	}
}
