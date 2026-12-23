package server

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// namedPanes is a herdr whose every pane shows its own id and acted in it, or
// whose read of an agent's session file fails with err.
type namedPanes struct{ err error }

func (namedPanes) PaneScreen(_ context.Context, pane string) (string, error) {
	return "screen of " + pane, nil
}

func (p namedPanes) Action(_ context.Context, handle map[string]any) (string, time.Time, error) {
	if p.err != nil {
		return "", time.Time{}, p.err
	}
	return "acted in " + handle["pane"].(string), time.Unix(1, 0), nil
}

// numbered is the lines first to last, each its own number filled out to width
// bytes with its break.
func numbered(first, last, width int) string {
	var b strings.Builder
	for i := first; i <= last; i++ {
		fmt.Fprintf(&b, "%0*d\n", width-1, i)
	}
	return b.String()
}

// The server's screenReader reads a pane through herdr, and a session with
// none from its log: what follows the session's start, at most the last
// 64 KiB of that and of those the last 200 lines, a line the cut falls inside
// left out. A file that is missing or no regular file is refused without its
// path, a pipe without being opened.
func TestScreenReader(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	r := screenReader{panes: namedPanes{}}
	if got, err := r.Screen(ctx, map[string]any{"pane": "w1:p1", "log": "unread"}); err != nil || got != "screen of w1:p1" {
		t.Errorf("a handle with a pane = %q, %v, want herdr's screen of it", got, err)
	}
	dir := t.TempDir()
	log := filepath.Join(dir, "gate.log")
	long := strings.Repeat("x", 70_000)
	for _, c := range []struct {
		name, holds string
		from        any // as the store hands a handle back, or nil for none
		want        string
	}{
		{"what follows the start", "before\nafter\n", float64(7), "after\n"},
		{"a start in a line another session left open", "beforeafter\n", float64(6), "after\n"},
		{"a handle with no start", "before\nafter", nil, "before\nafter"},
		{"a log cut back since the start", "short\n", float64(100), ""},
		{"colour, returns and bytes that are no text", "\x1b[32m1%\r2%\x1b[0m\r\n\xff\n", float64(0), "\x1b[32m1%\r2%\x1b[0m\r\n\uFFFD\n"},
		{"200 lines", numbered(1, 500, 8), float64(0), numbered(301, 500, 8)},
		{"64 KiB from a line's start", numbered(1, 100, 1024), float64(0), numbered(37, 100, 1024)},
		{"64 KiB from inside a line", numbered(1, 100, 1000), float64(0), numbered(36, 100, 1000)},
		{"64 KiB of a later session", "old\n" + numbered(1, 100, 1024), float64(4), numbered(37, 100, 1024)},
		{"one line longer than 64 KiB", long, float64(0), long[len(long)-64<<10:]},
		{"and one that has its break", long + "\n", float64(0), long[len(long)-64<<10+1:] + "\n"},
	} {
		if err := os.WriteFile(log, []byte(c.holds), 0o600); err != nil {
			t.Fatal(err)
		}
		handle := map[string]any{"pid": float64(4242), "log": log}
		if c.from != nil {
			handle["log_from"] = c.from
		}
		got, err := r.Screen(ctx, handle)
		if err != nil || got != c.want {
			t.Errorf("%s: %d bytes %.60q, %v, want %d bytes %.60q", c.name, len(got), got, err, len(c.want), c.want)
		}
	}

	pipe := filepath.Join(dir, "pipe.log")
	if err := syscall.Mkfifo(pipe, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ path, says string }{
		{filepath.Join(dir, "gone.log"), "no such file"},
		{dir, "not a regular file"},
		{pipe, "not a regular file"},
	} {
		_, err := r.Screen(ctx, map[string]any{"log": c.path})
		if err == nil || !strings.Contains(err.Error(), c.says) || strings.Contains(err.Error(), dir) {
			t.Errorf("the log %s = %v, want it refused as %q without the path", c.path, err, c.says)
		}
	}
	if _, err := r.Screen(ctx, map[string]any{"log": filepath.Join(dir, "gone.log")}); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a missing log = %v, want it to stay a missing file", err)
	}

	// The latest action is herdr's reading of an agent's session file: a handle
	// with no pane has none, and a failed read names no path of the harness's.
	if text, at, err := r.Action(ctx, map[string]any{"pane": "w1:p1"}); err != nil || text != "acted in w1:p1" || at.IsZero() {
		t.Errorf("Action of a handle with a pane = %q, %v, %v, want herdr's", text, at, err)
	}
	if text, at, err := r.Action(ctx, map[string]any{"pid": float64(4242), "log": log}); text != "" || !at.IsZero() || err != nil {
		t.Errorf("Action of a handle with no pane = %q, %v, %v, want nothing", text, at, err)
	}
	denied := screenReader{panes: namedPanes{err: &fs.PathError{Op: "open", Path: filepath.Join(dir, "s1.jsonl"), Err: fs.ErrPermission}}}
	if _, _, err := denied.Action(ctx, map[string]any{"pane": "w1:p1"}); err == nil || err.Error() != "cannot read its session file: permission denied" || !errors.Is(err, fs.ErrPermission) {
		t.Errorf("a session file that cannot be read = %v, want it refused without the path", err)
	}
}
