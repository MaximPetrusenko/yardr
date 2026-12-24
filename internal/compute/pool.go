// Package compute shares a count of heavy commands among one user's yards.
// The only process that can grant a ticket is the caller at the head of the line.
package compute

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type Pool struct {
	dir        string
	read       func(context.Context, string) (Reading, error)
	now        func() time.Time
	beforeLock func() // Tests can stop a creator in the gap before flock.
}

// New takes the process's HOME. A yard's own home would give two yards
// on the same machine two independent counts.
func New(home string, read func(context.Context, string) (Reading, error)) *Pool {
	p := &Pool{read: read, now: time.Now}
	if home != "" {
		p.dir = filepath.Join(home, ".yardr", "compute")
	}
	return p
}

type Request struct {
	Start   uint64 `json:"start"`
	Bead    string `json:"bead"`
	Session string `json:"session"`
	Class   string `json:"class"`
	Urgent  bool   `json:"urgent"`
	Weight  int    `json:"weight"`
	Command string `json:"command"`
}

// Ticket times are Unix nanoseconds, as in the names on disk.
type Ticket struct {
	Request
	ID      string `json:"id"`
	PID     int    `json:"pid"`
	Asked   int64  `json:"asked"`
	Granted int64  `json:"granted,omitempty"`
}

var classes = []string{"landing", "review", "build"}

func (t Ticket) key() string {
	urgency := 1
	if t.Urgent {
		urgency = 0
	}
	return fmt.Sprintf("%d-%d-%020d-%s", urgency, slices.Index(classes, t.Class), t.Asked, t.ID)
}

type List struct {
	Count
	At      int64    `json:"at"`
	Held    []Ticket `json:"held"`
	Waiting []Ticket `json:"waiting"`
}

// grantLock serializes even the first create in scratch. Age cannot tell a
// dead creator from one suspended before it could lock the new file.
func (p *Pool) grantLock(ctx context.Context) (*os.File, error) {
	if p.dir == "" {
		return nil, errors.New("HOME is unset")
	}
	for _, sub := range []string{"scratch", "waiting", "held"} {
		if err := os.MkdirAll(filepath.Join(p.dir, sub), 0700); err != nil {
			return nil, err
		}
	}
	return p.lock(ctx, "grant.lock")
}

// A caller giving up its place must not wait for someone else's machine
// reading or a paused creator. Only the scan and the log need to exclude
// releases. Where both locks are needed, grant.lock always comes first.
func (p *Pool) lock(ctx context.Context, name string) (*os.File, error) {
	return p.openLock(ctx, name, os.O_CREATE|os.O_RDWR)
}

func (p *Pool) openLock(ctx context.Context, name string, flags int) (*os.File, error) {
	f, err := os.OpenFile(filepath.Join(p.dir, name), flags, 0600)
	if err != nil {
		return nil, err
	}
	for {
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return f, nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			f.Close()
			return nil, err
		}
		select {
		case <-ctx.Done():
			f.Close()
			return nil, ctx.Err()
		case <-time.After(20 * time.Millisecond):
		}
	}
}

// owner keeps the original open file description through both renames.
// Go opens it close-on-exec, so even an orphan cannot keep the lock.
type owner struct {
	Ticket
	file *os.File
	path string
}

func (o *owner) publish(p *Pool) error {
	f, err := os.CreateTemp(filepath.Join(p.dir, "scratch"), "ticket-")
	if err != nil {
		return err
	}
	if p.beforeLock != nil {
		p.beforeLock()
	}
	err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX)
	if err == nil {
		err = json.NewEncoder(f).Encode(o.Ticket)
	}
	if err == nil {
		err = os.Rename(f.Name(), o.path)
	}
	if err != nil {
		os.Remove(f.Name())
		f.Close()
		return err
	}
	if o.file != nil {
		o.file.Close()
	}
	o.file = f
	return nil
}

func (o *owner) finish(p *Pool) error {
	if o.file == nil {
		return nil
	}
	defer o.file.Close()
	lock, err := p.lock(context.Background(), "log.lock")
	if err != nil {
		return err
	}
	defer lock.Close()
	return p.end(o.path, o.Ticket)
}

func (p *Pool) List(ctx context.Context) (List, error) {
	lock, err := p.grantLock(ctx)
	if err != nil {
		return List{}, err
	}
	defer lock.Close()
	return p.scan(ctx)
}

type Status struct {
	Count
	Held    int `json:"held"`
	Waiting int `json:"waiting"`
}

// Status leaves an unused pool uncreated and dead tickets for the next
// grant or list to log. A ticket can only appear after both locks exist.
func (p *Pool) Status(ctx context.Context) (Status, error) {
	if p.dir == "" {
		return Status{}, errors.New("HOME is unset")
	}
	count, err := p.count(ctx, false)
	s := Status{Count: count}
	if err != nil {
		return s, err
	}
	for _, name := range []string{"grant.lock", "log.lock"} {
		lock, err := p.openLock(ctx, name, os.O_RDONLY)
		if errors.Is(err, os.ErrNotExist) {
			return s, nil
		}
		if err != nil {
			return s, err
		}
		defer lock.Close()
	}
	held, err := p.live("held", false)
	if err != nil {
		return s, err
	}
	waiting, err := p.live("waiting", false)
	s.Held, s.Waiting = len(held), len(waiting)
	return s, err
}

func (p *Pool) scan(ctx context.Context) (List, error) {
	count, err := p.count(ctx, true)
	if err != nil {
		return List{}, err
	}
	lock, err := p.lock(ctx, "log.lock")
	if err != nil {
		return List{}, err
	}
	defer lock.Close()
	l, err := p.tickets()
	l.Count = count
	return l, err
}

// Both locks are held so a ticket can neither move nor end during the scan.
// A reader of waits alone needs no machine reading.
func (p *Pool) tickets() (List, error) {
	scratch, err := os.ReadDir(filepath.Join(p.dir, "scratch"))
	if err != nil {
		return List{}, err
	}
	for _, e := range scratch {
		if err := os.Remove(filepath.Join(p.dir, "scratch", e.Name())); err != nil {
			return List{}, err
		}
	}
	if err := p.trimLog(); err != nil {
		return List{}, err
	}
	l := List{At: p.now().UnixNano()}
	if l.Held, err = p.live("held", true); err != nil {
		return List{}, err
	}
	l.Waiting, err = p.live("waiting", true)
	return l, err
}

// ReadDir gives both the grant order and the queue order by name.
func (p *Pool) live(sub string, reap bool) ([]Ticket, error) {
	dir := filepath.Join(p.dir, sub)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	live := make([]Ticket, 0, len(entries))
	for _, e := range entries {
		path := filepath.Join(dir, e.Name())
		f, err := os.Open(path)
		if err != nil {
			return nil, err
		}
		var t Ticket
		unread := json.NewDecoder(f).Decode(&t)
		if unread == nil && sub == "held" {
			stamp, _, _ := strings.Cut(e.Name(), "-")
			t.Granted, unread = strconv.ParseInt(stamp, 10, 64)
		}
		// The lock, not the content, says whether a ticket is alive. A power
		// cut can empty a file, and one such ticket must not stop the queue.
		// No publish is under way here: it renames a whole, locked ticket
		// into place under grant.lock, which the scan holds.
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		switch {
		case errors.Is(err, syscall.EWOULDBLOCK):
			err = nil
			if unread == nil {
				live = append(live, t)
			}
		case err == nil && reap && unread != nil:
			err = os.Remove(path)
		case err == nil && reap:
			err = p.end(path, t)
		}
		f.Close()
		if err != nil {
			return nil, fmt.Errorf("read ticket %s: %w", path, err)
		}
	}
	return live, nil
}

// try takes one turn in the queue. A positive place means try again.
// A nested caller borrows only a live hold, never a wait or an old id.
func (o *owner) try(ctx context.Context, p *Pool, inherited string) (List, int, error) {
	lock, err := p.grantLock(ctx)
	if err != nil {
		return List{}, 0, err
	}
	defer lock.Close()
	l, err := p.scan(ctx)
	if err != nil || l.Off {
		return l, 0, err
	}
	free := l.Effective
	for _, t := range l.Held {
		if t.ID == inherited {
			o.ID = t.ID
			return l, 0, nil
		}
		free -= t.Weight
	}
	key := o.key()
	if o.file == nil {
		o.path = filepath.Join(p.dir, "waiting", key)
		if err := o.publish(p); err != nil {
			return l, 0, err
		}
	}
	place := 1
	for _, t := range l.Waiting {
		if t.key() >= key {
			break
		}
		place++
	}
	weight := min(o.Weight, l.Effective)
	if place != 1 || (len(l.Held) > 0 && weight > free) {
		return l, place, nil
	}
	if weight != o.Weight {
		// Replace under lock, never truncate a visible ticket. Even a crash
		// during the cut must leave the next scanner a complete record.
		o.Weight = weight
		if err := o.publish(p); err != nil {
			return l, 0, err
		}
	}
	grant := p.now().UnixNano()
	path := filepath.Join(p.dir, "held", fmt.Sprintf("%020d-%s", grant, o.ID))
	if err := os.Rename(o.path, path); err != nil {
		return l, 0, err
	}
	o.path, o.Granted = path, grant
	return l, 0, nil
}

func (p *Pool) ask(r Request) *owner {
	pid := os.Getpid()
	return &owner{Ticket: Ticket{Request: r, PID: pid, ID: fmt.Sprintf("%d.%s", pid, rand.Text()), Asked: p.now().UnixNano()}}
}
