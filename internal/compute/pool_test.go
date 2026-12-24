package compute

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"testing"
	"time"
)

func idle(context.Context, string) (Reading, error) { return Reading{}, nil }

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func list(t *testing.T, p *Pool) List {
	t.Helper()
	l, err := p.List(t.Context())
	check(t, err)
	return l
}

func logOf(t *testing.T, p *Pool) []record {
	t.Helper()
	f, err := os.Open(filepath.Join(p.dir, "log"))
	check(t, err)
	defer f.Close()
	rows, err := readLog(bufio.NewScanner(f), 0)
	check(t, err)
	return rows
}

func TestCount(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	var reading Reading
	calls := 0
	p := New(home, func(_ context.Context, dir string) (Reading, error) {
		if dir != filepath.Join(home, ".yardr", "compute") {
			t.Fatal(dir)
		}
		calls++
		return reading, nil
	})
	now := time.Now()
	p.now = func() time.Time { return now }
	s, err := p.Status(t.Context())
	check(t, err)
	if !s.Auto || s.Effective != max(1, s.Cores/3) {
		t.Fatal(s)
	}
	if _, err := os.Stat(p.dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("status created a pool", err)
	}
	set := func(s string) error { return p.Set(t.Context(), s, "ada", "session") }
	for _, s := range []string{"0", "-1", "word", ""} {
		if set(s) == nil {
			t.Errorf("accepted %q", s)
		}
	}
	check(t, set("4"))
	for _, row := range []struct{ load, pressure, want int }{
		{199, 49, 4}, {200, 0, 3}, {299, 0, 3}, {300, 0, 2}, {900, 0, 1}, {0, 50, 1}, {100, 49, 4},
	} {
		reading = Reading{row.load, row.pressure}
		before := calls
		if l := list(t, p); l.Auto || l.Tickets != 4 || l.Effective != row.want {
			t.Errorf("%+v: %+v", row, l)
		}
		now = now.Add(9 * time.Second)
		other := New(home, p.read)
		other.now = p.now
		if l := list(t, other); l.Effective != row.want || calls != before+1 {
			t.Fatal("reading was not shared", l, calls)
		}
		now = now.Add(time.Second)
	}
	check(t, set("off"))
	s, err = p.Status(t.Context())
	check(t, err)
	if s.String() != "tickets off, 0 held, 0 waiting" {
		t.Fatal(s)
	}
	if !list(t, p).Off {
		t.Fatal("still on")
	}
	check(t, set("auto"))
	if l := list(t, p); !l.Auto || l.Invalid || l.Tickets != max(1, l.Cores/3) {
		t.Fatal(l)
	}
	rows := logOf(t, p)
	if len(rows) != 3 {
		t.Fatal(rows)
	}
	for i, s := range []string{"4", "off", "auto"} {
		if r := rows[i]; r.Tickets != s || r.Actor != "ada" || r.Session != "session" || r.Ended == 0 {
			t.Fatal(r)
		}
	}
	check(t, os.WriteFile(filepath.Join(p.dir, "tickets"), []byte("no"), 0600))
	if l := list(t, p); !l.Auto || !l.Invalid {
		t.Fatal(l)
	}
}

func TestQueue(t *testing.T) {
	t.Parallel()
	p := New(t.TempDir(), idle)
	now := time.Now()
	p.now = func() time.Time { return now }
	check(t, p.Set(t.Context(), "3", "ada", "session"))
	ask := func(class string, urgent bool, weight int) *owner {
		now = now.Add(time.Second)
		return p.ask(Request{Class: class, Urgent: urgent, Weight: weight, Session: "session"})
	}
	turn := func(o *owner, want int) {
		t.Helper()
		_, place, err := o.try(t.Context(), p, "")
		check(t, err)
		if place != want {
			t.Fatalf("%+v: place %d, want %d", o, place, want)
		}
	}
	holder := ask("build", false, 2)
	turn(holder, 0)
	heavy := ask("build", false, 2)
	turn(heavy, 1)
	light := ask("build", false, 1)
	turn(light, 2)
	review := ask("review", false, 2)
	turn(review, 1)
	landing := ask("landing", false, 2)
	turn(landing, 1)
	urgent := ask("build", true, 4)
	urgent.Session = "other"
	turn(urgent, 1)
	queued := func(session string, want time.Duration) {
		t.Helper()
		got, err := p.Queued(t.Context(), session, now)
		check(t, err)
		if got != want {
			t.Fatalf("%s queued %s, want %s", session, got, want)
		}
	}
	// Four waits overlap from the heavy ticket's ask to now. The
	// count change in the log belongs to the same session.
	queued("session", 4*time.Second)
	now = now.Add(time.Minute)
	queued("other", time.Minute)
	order := []*owner{urgent, landing, review, heavy, light}
	s, err := p.Status(t.Context())
	check(t, err)
	if s.String() != "3 of 3 tickets in effect (load 0%), 1 held, 5 waiting" {
		t.Fatal(s)
	}
	l := list(t, p)
	if len(l.Held) != 1 || len(l.Waiting) != len(order) {
		t.Fatal(l)
	}
	for i, o := range order {
		if l.Waiting[i].ID != o.ID {
			t.Fatal(l.Waiting)
		}
	}
	check(t, holder.finish(p))
	for i, o := range order {
		if i == 0 {
			turn(light, 5)
		}
		now = now.Add(time.Minute)
		turn(o, 0)
		now = now.Add(2 * time.Minute)
		queued("other", 2*time.Minute)
		l = list(t, p)
		if len(l.Held) != 1 || l.At-l.Held[0].Granted != int64(2*time.Minute) || filepath.Base(o.path) != fmt.Sprintf("%020d-%s", l.Held[0].Granted, o.ID) {
			t.Fatal(l)
		}
		if i == 0 && l.Held[0].Weight != 3 {
			t.Fatal(l)
		}
		check(t, o.finish(p))
		queued("other", 2*time.Minute)
	}
	if rows := logOf(t, p); len(rows) != 7 {
		t.Fatal(rows)
	}

	id, release, err := p.TakeAll(t.Context(), "quiet run")
	check(t, err)
	l = list(t, p)
	if len(l.Held) != 1 || l.Held[0].ID != id || l.Held[0].Weight != 3 {
		t.Fatal(l)
	}
	light = ask("build", false, 1)
	turn(light, 1)
	check(t, release())
	turn(light, 0)
	check(t, light.finish(p))
	check(t, p.Set(t.Context(), "off", "ada", ""))
	id, release, err = p.TakeAll(t.Context(), "quiet run")
	check(t, err)
	if id != "" || len(list(t, p).Held) != 0 {
		t.Fatal(id)
	}
	check(t, release())
}

func TestScratch(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	p := New(home, idle)
	scanner := New(home, idle)
	created, resume := make(chan struct{}), make(chan struct{})
	p.beforeLock = func() { close(created); <-resume }
	o := p.ask(Request{Class: "build", Weight: 1})
	done := make(chan error, 1)
	go func() {
		_, _, err := o.try(t.Context(), p, "")
		done <- err
	}()
	select {
	case err := <-done:
		t.Fatalf("no creation: %v", err)
	case <-created:
	}
	// A cancelled scan attempts the lock once. It must find it busy
	// even though the scratch file is still unlocked.
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := scanner.List(ctx)
	close(resume)
	check(t, <-done)
	defer o.finish(p)
	if !errors.Is(err, context.Canceled) {
		t.Fatal("scan entered during creation", err)
	}
	check(t, os.WriteFile(filepath.Join(p.dir, "scratch", "abandoned"), nil, 0600))
	if l := list(t, scanner); len(l.Held) != 1 || l.Held[0].ID != o.ID {
		t.Fatal(l)
	}
	files, err := os.ReadDir(filepath.Join(p.dir, "scratch"))
	check(t, err)
	if len(files) != 0 {
		t.Fatal(files)
	}
	check(t, filepath.Walk(p.dir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		want := os.FileMode(0600)
		if info.IsDir() {
			want = 0700
		}
		if info.Mode().Perm() != want {
			t.Errorf("%s: %v", path, info.Mode())
		}
		return nil
	}))

	// A cancellation during creation must clean up even before the
	// next scan has had a chance to reap abandoned tickets.
	ctx, cancel = context.WithCancel(t.Context())
	defer cancel()
	p.beforeLock = cancel
	if _, _, err := p.TakeAll(ctx, "cancelled"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	for _, sub := range []string{"scratch", "waiting"} {
		files, err := os.ReadDir(filepath.Join(p.dir, sub))
		check(t, err)
		if len(files) != 0 {
			t.Fatalf("%s: %v", sub, files)
		}
	}
}

// A ticket that lost its content, as a power cut leaves one, stops no scan:
// it goes when nobody holds it, and stays, uncounted, while somebody does.
func TestUnreadableTicket(t *testing.T) {
	t.Parallel()
	p := New(t.TempDir(), idle)
	o := p.ask(Request{Class: "build", Weight: 1})
	_, _, err := o.try(t.Context(), p, "")
	check(t, err)
	defer o.finish(p)
	dead, held := filepath.Join(p.dir, "waiting", "dead"), filepath.Join(p.dir, "held", "torn")
	check(t, os.WriteFile(dead, nil, 0600))
	f, err := os.Create(held)
	check(t, err)
	defer f.Close()
	check(t, syscall.Flock(int(f.Fd()), syscall.LOCK_EX))

	s, err := p.Status(t.Context())
	check(t, err)
	if _, err := os.Stat(dead); err != nil || s.Held != 1 || s.Waiting != 0 {
		t.Fatal("status counted or removed an unreadable ticket", s, err)
	}
	if l := list(t, p); len(l.Held) != 1 || l.Held[0].ID != o.ID || len(l.Waiting) != 0 {
		t.Fatal(l)
	}
	if _, err := os.Stat(dead); !errors.Is(err, os.ErrNotExist) {
		t.Error("the ticket nobody holds is still there", err)
	}
	if _, err := os.Stat(held); err != nil {
		t.Error("the ticket somebody holds was removed", err)
	}
}

func TestLog(t *testing.T) {
	t.Parallel()
	p := New(t.TempDir(), idle)
	now := time.Now()
	p.now = func() time.Time { return now }
	check(t, p.Set(t.Context(), "1", "ada", "session"))
	now = now.Add(24 * time.Hour)
	holder := p.ask(Request{Class: "review", Weight: 1, Session: "one"})
	waiter := p.ask(Request{Class: "build", Weight: 1, Session: "two"})
	for _, o := range []*owner{holder, waiter} {
		_, _, err := o.try(t.Context(), p, "")
		check(t, err)
	}
	// Simulate death between append and unlink, and death in line.
	check(t, p.appendLog(record{Ticket: holder.Ticket}))
	check(t, holder.file.Close())
	check(t, waiter.file.Close())
	// A flock lives on the open file description. A parallel test's fork can keep
	// a copy until that child execs.
	var s Status
	deadline := time.Now().Add(5 * time.Second)
	for {
		var err error
		s, err = p.Status(t.Context())
		check(t, err)
		if s.Held == 0 && s.Waiting == 0 {
			break
		}
		if !time.Now().Before(deadline) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if s.Held != 0 || s.Waiting != 0 || len(logOf(t, p)) != 2 {
		t.Fatal("status counted or logged dead tickets", s)
	}
	first := now.UnixNano()
	now = now.Add(time.Minute)
	got, err := p.Queued(t.Context(), "two", now)
	check(t, err)
	if got != time.Minute {
		t.Fatalf("dead waiter queued %s, want 1m", got)
	}
	if l := list(t, p); len(l.Held)+len(l.Waiting) != 0 {
		t.Fatal(l)
	}
	for _, n := range []int{3, 2} {
		rows := logOf(t, p)
		if len(rows) != n {
			t.Fatal(rows)
		}
		for _, o := range []*owner{holder, waiter} {
			i := slices.IndexFunc(rows, func(r record) bool { return r.ID == o.ID })
			if i < 0 || rows[i].Ticket != o.Ticket || rows[i].Ended == 0 {
				t.Fatal(rows)
			}
			if o == holder && rows[i].Ended != first {
				t.Fatal(rows)
			}
		}
		now = now.Add(6 * 24 * time.Hour)
		list(t, p)
	}
	if rows := logOf(t, p); len(rows) != 0 {
		t.Fatal(rows)
	}
}
