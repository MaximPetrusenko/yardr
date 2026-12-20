package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"yardr.dev/yardr/docs"
	"yardr.dev/yardr/internal/store"
)

// The prime tells a crew member how to use the yard's memory and
// journal: what goes where, when to read, whose memory is home, and how a
// memory ends besides expiry. The crew page says the same of the ending.
func TestPrimeTeachesMemoryAndJournal(t *testing.T) {
	t.Parallel()
	st := userYard(t)
	out := mustAs(t, st, "yardmaster", "prime", "--crew", "yardmaster")
	for _, want := range []string{
		"yardr remember - -b - with the words on stdin, the title its first line and the body",
		"the title is what a later session",
		"so let it say the rule",
		"yardr crew journal yardmaster",
		"what happened and why, to look up later",
		"What the next session must do or watch goes in the handoff",
		"what concerns one bead",
		`yardr recall <words>`,
		"yardr bead show <mem-id> reads one memory",
		"This session has no memory of its own",
		`When a memory changes, write the new one with yardr remember - -b - --replaces <mem>; close a memory`,
		`that is spent or wrong with yardr bead close <mem> --reason - (with why on stdin).`,
		"yardmaster-journal - with Q:, C: and R: crew set yardmaster prompt=<file> lines on stdin",
		"close the memory once the card is carried out",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("prime has no %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "lasting knowledge") {
		t.Errorf("the old remember line is still there:\n%s", out)
	}
	page, ok := docs.Read("crew")
	if !ok {
		t.Fatal("no crew page")
	}
	// The page is read as words, so that the wrapping of its lines is no part
	// of what is held.
	page = strings.Join(strings.Fields(page), " ")
	for _, want := range []string{
		"`yardr remember - -b - --replaces <mem>`",
		"`yardr bead close <mem> --reason -`",
		"`yardr bead keep <mem>`",
		"`yardr bead update <mem> -b -`",
		"`R: crew set <name> prompt=<file>` lines on stdin",
		"close the memory once the card is carried out",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the crew page has no %q", want)
		}
	}
}

// With more memories than the cap, the prime prints the cap, newest first,
// and the line about the rest. The same prime prints due memories only for a
// line session, and gives their commands with their age.
func TestPrimePrintsCappedMemories(t *testing.T) {
	t.Parallel()
	st := sessionYard(t)
	ctx := context.Background()
	for i := 0; i < store.PrimeMemories+2; i++ {
		if _, err := st.Remember(ctx, store.NewMemory{Title: fmt.Sprintf("standing order %02d", i)}, "yardmaster"); err != nil {
			t.Fatal(err)
		}
	}
	out := mustAs(t, st, "yardmaster", "prime", "--crew", "yardmaster")
	if got := strings.Count(out, "standing order "); got != store.PrimeMemories {
		t.Fatalf("prime prints %d titles, want %d:\n%s", got, store.PrimeMemories, out)
	}
	if !strings.Contains(out, "... and 2 earlier not shown: yardr recall finds them") {
		t.Fatalf("prime names no rest:\n%s", out)
	}
	if first, last := strings.Index(out, "standing order 21"), strings.Index(out, "standing order 02"); first < 0 || last < 0 || first > last {
		t.Fatalf("titles are not newest first:\n%s", out)
	}
	if strings.Contains(out, "## Memories to confirm or close") {
		t.Fatalf("prime printed due block when nothing is due:\n%s", out)
	}

	now := time.Now().UTC()
	kept66 := now.Add(-66*24*time.Hour - time.Hour)
	wrapped := duePrimeStore{
		API: st,
		due: []store.MemoryInfo{
			{ID: "mem-3kq9", Title: "Backups run at midnight", CreatedAt: now.Add(-71*24*time.Hour - time.Hour)},
			{ID: "mem-a7wz", Title: "Rebuild staging after schema change", CreatedAt: now.Add(-68*24*time.Hour - time.Hour)},
			{ID: "mem-pf2d", Title: "Write release notes before tag", CreatedAt: now.Add(-150 * 24 * time.Hour), KeptAt: &kept66},
		},
		total: 5,
	}
	out = mustAs(t, wrapped, "yardmaster", "prime", "--crew", "yardmaster")
	for _, want := range []string{
		"## Memories to confirm or close (3 of 5 due)\n\n",
		"- mem-3kq9  Backups run at midnight  (71 days)\n",
		"- mem-a7wz  Rebuild staging after schema change  (68 days)\n",
		"- mem-pf2d  Write release notes before tag  (66 days)\n",
		"Read one first: yardr bead show <mem>. Still true: yardr bead keep <mem>. Spent or wrong:\n" +
			"yardr bead close <mem> --reason - with why on stdin. Changed: write the new one with\n" +
			"yardr remember - -b - --replaces <mem>.\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("prime missing %q:\n%s", want, out)
		}
	}

	conv := mustAs(t, wrapped, "yardmaster", "prime", "--crew", "yardmaster", "--for", "hal")
	if strings.Contains(conv, "## Memories to confirm or close") {
		t.Fatalf("conversation prime printed due block:\n%s", conv)
	}
}

// The prime's omitted-entries line points at a command that reads them:
// prime --bead, whose notes are the journal whole.
func TestPrimeOmittedJournalPointsAtPrimeBead(t *testing.T) {
	t.Parallel()
	st := userYard(t)
	ctx := context.Background()
	if _, err := st.Journal(ctx, "yardmaster", store.NoteHandoff, "handoff", "yardmaster"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < store.PrimeEntries+1; i++ {
		if _, err := st.Journal(ctx, "yardmaster", store.NoteJournal, fmt.Sprintf("entry %d", i), "yardmaster"); err != nil {
			t.Fatal(err)
		}
	}
	out := mustAs(t, st, "yardmaster", "prime", "--crew", "yardmaster")
	if !strings.Contains(out, "1 earlier not shown: yardr prime --bead yardmaster-journal reads them") {
		t.Fatalf("omitted line:\n%s", out)
	}
}

// yardr recall <words> finds journal entries too: the journal read
// back. Without a query it lists memories alone, as before.
func TestRecallFindsJournalEntries(t *testing.T) {
	t.Parallel()
	st := userYard(t)
	ctx := context.Background()
	yardEnv(t, st)["YARDR_CREW"] = "yardmaster"
	if _, err := st.Journal(ctx, "yardmaster", store.NoteJournal, "deploys are frozen until Friday", "yardmaster"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Remember(ctx, store.NewMemory{Title: "Deploy freeze", Body: "frozen until Friday", Scope: "crew:yardmaster"}, "yardmaster"); err != nil {
		t.Fatal(err)
	}
	out := mustAs(t, st, "yardmaster", "recall", "frozen")
	if !strings.Contains(out, "Deploy freeze") {
		t.Fatalf("recall lost the memory:\n%s", out)
	}
	if !strings.Contains(out, `Journal entries matching "frozen":`) || !strings.Contains(out, "deploys are frozen until Friday") {
		t.Fatalf("recall found no journal entry:\n%s", out)
	}
	if out := mustAs(t, st, "yardmaster", "recall"); strings.Contains(out, "Journal entries matching") {
		t.Fatalf("recall without a query lists the journal:\n%s", out)
	}
	var got struct {
		Memories []store.MemoryInfo `json:"memories"`
		Journal  []store.JournalHit `json:"journal"`
		Omitted  int                `json:"journal_omitted"`
		Cut      int                `json:"journal_cut"`
		Left     int                `json:"memories_omitted"`
	}
	if err := json.Unmarshal([]byte(mustAs(t, st, "yardmaster", "recall", "frozen", "--json")), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Memories) != 1 || len(got.Journal) != 1 || got.Journal[0].Crew != "yardmaster" ||
		got.Journal[0].Note.Text != "deploys are frozen until Friday" || got.Omitted != 0 {
		t.Fatalf("recall --json = %+v", got)
	}

	// The words need no quotes: each argument is a word of one query, and
	// an entry that holds any of them is found.
	if _, err := st.Remember(ctx, store.NewMemory{Title: "Worktree cleanup kept a half-removed tree", Scope: "crew:yardmaster"}, "yardmaster"); err != nil {
		t.Fatal(err)
	}
	out = mustAs(t, st, "yardmaster", "recall", "worktree", "cleanup")
	if !strings.Contains(out, "Worktree cleanup kept a half-removed tree") || strings.Contains(out, "Deploy freeze") {
		t.Fatalf("recall worktree cleanup:\n%s", out)
	}
	out = mustAs(t, st, "yardmaster", "recall", "frozen", "friday")
	if !strings.Contains(out, "Deploy freeze") || !strings.Contains(out, `Journal entries matching "frozen friday":`) ||
		!strings.Contains(out, "deploys are frozen until Friday") {
		t.Fatalf("recall frozen friday:\n%s", out)
	}

	// More entries answer than a recall prints: the best are printed, and a
	// line counts the rest. The older entry that only says the common word
	// is left out, and a last line says so.
	for i := 0; i <= store.RecallHits; i++ {
		if _, err := st.Journal(ctx, "yardmaster", store.NoteJournal, fmt.Sprintf("deploy window %02d", i), "yardmaster"); err != nil {
			t.Fatal(err)
		}
	}
	out = mustAs(t, st, "yardmaster", "recall", "deploy", "window")
	if n := strings.Count(out, "- [yardmaster "); n != store.RecallHits {
		t.Fatalf("recall deploy window prints %d journal entries, want %d:\n%s", n, store.RecallHits, out)
	}
	if !strings.Contains(out, "deploy window 20") || strings.Contains(out, "deploy window 00") || strings.Contains(out, "deploys are frozen") {
		t.Fatalf("recall deploy window does not keep the best, newest first:\n%s", out)
	}
	if !strings.HasSuffix(out, "... and 1 more: narrow the query\n"+
		"... 1 more left out, holding only common words: fewer words widen the search\n") {
		t.Fatalf("recall deploy window counts no rest:\n%s", out)
	}
	got.Journal, got.Omitted = nil, 0
	if err := json.Unmarshal([]byte(mustAs(t, st, "yardmaster", "recall", "deploy", "window", "--json")), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Journal) != store.RecallHits || got.Omitted != 1 || got.Cut != 1 {
		t.Fatalf("recall --json = %d entries, %d omitted, %d cut; want %d, 1, 1", len(got.Journal), got.Omitted, got.Cut, store.RecallHits)
	}

	// The entry that holds both words leads, the one with the rare word
	// follows, and the ones that only say "mail" are left out, counted.
	for _, title := range []string{"Mail: reply in the thread", "Mail: quote the seq", "Check the mail twice",
		"Morning standup is at nine", "Morning mail goes first", "Unrelated one", "Unrelated two"} {
		if _, err := st.Remember(ctx, store.NewMemory{Title: title, Scope: "crew:yardmaster"}, "yardmaster"); err != nil {
			t.Fatal(err)
		}
	}
	out = mustAs(t, st, "yardmaster", "recall", "morning", "mail")
	first, second := strings.Index(out, "Morning mail goes first"), strings.Index(out, "Morning standup is at nine")
	if first < 0 || second < first || strings.Contains(out, "reply in the thread") ||
		!strings.HasSuffix(out, "... 3 more left out, holding only common words: fewer words widen the search\n") {
		t.Fatalf("recall morning mail:\n%s", out)
	}
	if err := json.Unmarshal([]byte(mustAs(t, st, "yardmaster", "recall", "morning", "mail", "--json")), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Memories) != 2 || got.Left != 3 {
		t.Fatalf("recall morning mail --json = %d memories, %d omitted; want 2, 3", len(got.Memories), got.Left)
	}
}

// remember - and -b - take the title and the memory from the command's
// stdin, trailing newlines trimmed as before. Stdin can be read once, so
// with both the first line is the title and the lines after it the body, and
// a title alone is one line. A title with no words is refused and remembers
// nothing.
func TestRememberStdin(t *testing.T) {
	t.Parallel()
	st := userYard(t)
	ctx := context.Background()
	a := appOn(st)
	a.actor = "jo"
	remember := func(stdin string, args ...string) (*store.Bead, error) {
		c := a.rememberCmd()
		c.SetIn(strings.NewReader(stdin))
		out, err := run(t, c, args...)
		if err != nil {
			return nil, err
		}
		return st.GetBead(ctx, strings.TrimSpace(out))
	}
	got, err := remember("no webapp deploys until Friday\n\n", "Deploy freeze", "-b", "-")
	if err != nil {
		t.Fatalf("remember -b -: %v", err)
	}
	if got.Title != "Deploy freeze" || got.Body != "no webapp deploys until Friday" {
		t.Fatalf("remember -b - wrote %+v", got)
	}
	// The title from stdin, as typed: a code span and $( ) stay text.
	got, err = remember("the `title`, $(not run)\n\n", "-")
	if err != nil {
		t.Fatalf("remember -: %v", err)
	}
	if got.Title != "the `title`, $(not run)" || got.Body != "" {
		t.Fatalf("remember - wrote %+v", got)
	}
	got, err = remember("  the title \t\n\nthe body\nwith two lines\n\n", "-", "-b", "-")
	if err != nil {
		t.Fatalf("remember - -b -: %v", err)
	}
	if got.Title != "  the title \t" || got.Body != "the body\nwith two lines" {
		t.Fatalf("remember - -b - wrote %+v", got)
	}
	head, err := st.Head(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range []struct {
		stdin string
		flags []string
		want  string
	}{
		{"", []string{"-"}, "nothing to remember: stdin gave no title"},
		{" \n\n", []string{"-"}, "nothing to remember: stdin gave no title"},
		{"\n\nthe body\n", []string{"-", "-b", "-"}, "nothing to remember: stdin gave no title"},
		{"one\ntwo\n", []string{"-"}, "a title is one line, and stdin gave 2"},
	} {
		if _, err := remember(row.stdin, row.flags...); err == nil || !strings.Contains(err.Error(), row.want) {
			t.Fatalf("remember %v with %q stdin: %v", row.flags, row.stdin, err)
		}
	}
	if now, err := st.Head(ctx); err != nil || now != head {
		t.Fatalf("refused remembers logged %d events, %v", now-head, err)
	}
}

// oldRememberServer simulates a server from before NewMemory.Replaces, which
// ignores the unknown field on JSON decode and creates the new memory alone.
type oldRememberServer struct{ store.API }

func (o oldRememberServer) Remember(ctx context.Context, m store.NewMemory, actor string) (*store.Bead, error) {
	m.Replaces = nil
	return o.API.Remember(ctx, m, actor)
}

func TestRememberReplaces(t *testing.T) {
	t.Parallel()
	st := userYard(t)
	ctx := context.Background()
	yardEnv(t, st)["YARDR_CREW"] = "yardmaster"
	a := appOn(st)
	a.actor = "yardmaster"

	old1, err := st.Remember(ctx, store.NewMemory{Title: "Backups run at midnight", Scope: "crew:yardmaster"}, "yardmaster")
	if err != nil {
		t.Fatal(err)
	}
	old2, err := st.Remember(ctx, store.NewMemory{Title: "Backups run hourly", Scope: "crew:yardmaster"}, "yardmaster")
	if err != nil {
		t.Fatal(err)
	}
	already, err := st.Remember(ctx, store.NewMemory{Title: "Retired rule", Scope: "crew:yardmaster"}, "yardmaster")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CloseBead(ctx, already.ID, "already retired", store.Expect{}, "yardmaster"); err != nil {
		t.Fatal(err)
	}

	runRemember := func(app *app, stdin string, args ...string) (string, string, error) {
		t.Helper()
		c := app.rememberCmd()
		var errBuf bytes.Buffer
		c.SetErr(&errBuf)
		if stdin != "" {
			c.SetIn(strings.NewReader(stdin))
		}
		out, err := run(t, c, args...)
		return out, errBuf.String(), err
	}

	// Repeatable --replaces keeps stdout to the new id alone, reports each
	// close on stderr, and records replaces edges that `dep list` prints.
	out, stderr, err := runRemember(a, "Backups run at 03:00\n\nAfter the nightly rebuild.\n",
		"-", "-b", "-", "--replaces", old1.ID, "--replaces", old2.ID)
	if err != nil {
		t.Fatalf("remember --replaces: %v", err)
	}
	newID := strings.TrimSpace(out)
	if out != newID+"\n" {
		t.Fatalf("stdout = %q, want only the new id line", out)
	}
	wantErr := fmt.Sprintf("closed %s: replaced by %s\nclosed %s: replaced by %s\n", old1.ID, newID, old2.ID, newID)
	if stderr != wantErr {
		t.Fatalf("stderr = %q, want %q", stderr, wantErr)
	}
	depsOut := mustAs(t, st, "yardmaster", "dep", "list", newID)
	for _, oldID := range []string{old1.ID, old2.ID} {
		wantEdge := fmt.Sprintf("%s -replaces-> %s", newID, oldID)
		if !strings.Contains(depsOut, wantEdge) {
			t.Errorf("dep list %s missing %q:\n%s", newID, wantEdge, depsOut)
		}
	}

	// An already-closed memory stays closed with its old reason and is reported
	// as already closed on stderr.
	out, stderr, err = runRemember(a, "", "Replacement for retired rule", "--replaces", already.ID)
	if err != nil {
		t.Fatalf("remember replacing already closed: %v", err)
	}
	if id := strings.TrimSpace(out); out != id+"\n" {
		t.Fatalf("stdout = %q, want only the new id line", out)
	}
	if want := already.ID + " was already closed\n"; stderr != want {
		t.Fatalf("stderr = %q, want %q", stderr, want)
	}
	if got, err := st.GetBead(ctx, already.ID); err != nil || got.CloseReason == nil || *got.CloseReason != "already retired" {
		t.Fatalf("already-closed memory = %+v, %v; want old reason preserved", got, err)
	}

	// A different scope is refused and writes nothing.
	head, err := st.Head(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := runRemember(a, "", "Wrong scope", "--scope", "all", "--replaces", newID); err == nil || !strings.Contains(err.Error(), newID) || !strings.Contains(err.Error(), "scope") {
		t.Fatalf("remember with wrong scope = %v, want scope error naming %s", err, newID)
	}
	if now, err := st.Head(ctx); err != nil || now != head {
		t.Fatalf("refused remember logged %d events (err=%v)", now-head, err)
	}

	// An older server that drops NewMemory.Replaces leaves the target open:
	// reading it back catches it and fails non-zero.
	oldApp := appOn(oldRememberServer{st})
	oldApp.actor = "yardmaster"
	oldApp.env = map[string]string{"YARDR_CREW": "yardmaster"}
	out, _, err = runRemember(oldApp, "", "Dropped replaces", "--replaces", newID)
	if err == nil || !strings.Contains(err.Error(), newID) || !strings.Contains(err.Error(), "stayed open") {
		t.Fatalf("older server remember = %v, want stayed-open error naming %s", err, newID)
	}
	if strings.TrimSpace(out) == "" {
		t.Fatalf("stdout = %q, want created memory id", out)
	}
}

func TestBeadKeep(t *testing.T) {
	t.Parallel()
	st := userYard(t)
	ctx := context.Background()

	mem, err := st.Remember(ctx, store.NewMemory{Title: "Backups run at 03:00", Scope: "crew:yardmaster"}, "yardmaster")
	if err != nil {
		t.Fatal(err)
	}
	closedMem, err := st.Remember(ctx, store.NewMemory{Title: "Retired rule", Scope: "crew:yardmaster"}, "yardmaster")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CloseBead(ctx, closedMem.ID, "retired", store.Expect{}, "yardmaster"); err != nil {
		t.Fatal(err)
	}
	task, err := st.CreateBead(ctx, store.NewBead{Title: "Not a memory", Type: "task"}, "jo")
	if err != nil {
		t.Fatal(err)
	}

	// Keeping an open memory writes kept_at and prints "<id> kept".
	before := time.Now().UTC().Truncate(time.Second)
	out := mustAs(t, st, "yardmaster", "bead", "keep", mem.ID)
	if out != mem.ID+" kept\n" {
		t.Fatalf("bead keep = %q, want %q", out, mem.ID+" kept\n")
	}
	rec, err := st.Recall(ctx, "crew:yardmaster", "Backups")
	if err != nil || len(rec.Memories) != 1 || rec.Memories[0].KeptAt == nil {
		t.Fatalf("Recall after keep = %+v, %v; want KeptAt set", rec, err)
	}
	if rec.Memories[0].KeptAt.Before(before) || rec.Memories[0].KeptAt.After(time.Now().UTC().Add(time.Minute)) {
		t.Fatalf("KeptAt = %v, want near %v", rec.Memories[0].KeptAt, before)
	}
	var got store.Bead
	if err := json.Unmarshal([]byte(mustAs(t, st, "yardmaster", "bead", "keep", mem.ID, "--json")), &got); err != nil {
		t.Fatal(err)
	}
	if got.ID != mem.ID || got.Metadata["kept_at"] == "" {
		t.Fatalf("bead keep --json = %+v", got)
	}

	// Non-memory, closed memory, and missing id are each refused with nothing written.
	for _, tc := range []struct {
		id   string
		want string
	}{
		{task.ID, "not a memory"},
		{closedMem.ID, "not open"},
		{"mem-missing", "not found"},
	} {
		head, err := st.Head(ctx)
		if err != nil {
			t.Fatal(err)
		}
		a := appOn(st)
		a.actor = "yardmaster"
		_, err = run(t, a.beadCmd(), "keep", tc.id)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("bead keep %s = %v, want error containing %q", tc.id, err, tc.want)
		}
		if now, err := st.Head(ctx); err != nil || now != head {
			t.Fatalf("refused bead keep %s logged %d events (err=%v)", tc.id, now-head, err)
		}
	}
}

// duePrimeStore wraps store.API so a parallel CLI test can inject due memories
// without touching the package-wide store clock.
type duePrimeStore struct {
	store.API
	due   []store.MemoryInfo
	total int
}

func (d duePrimeStore) CrewPrimeFor(ctx context.Context, name, user string) (*store.Prime, error) {
	p, err := d.API.CrewPrimeFor(ctx, name, user)
	if err != nil {
		return nil, err
	}
	p.DueMemories, p.DueMemoriesTotal = d.due, d.total
	return p, nil
}
