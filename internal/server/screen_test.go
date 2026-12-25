package server

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"yardr.dev/yardr/internal/agents"
	"yardr.dev/yardr/internal/scripttest"
	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/testload"
)

// namedPanes is a herdr whose every pane shows its own id and acted in it, or
// whose read of an agent's session file fails with err.
type namedPanes struct{ err error }

func (namedPanes) PaneScreen(_ context.Context, pane string) (string, error) {
	return "screen of " + pane, nil
}

func (namedPanes) WatchPane(_ context.Context, pane string) (<-chan store.ScreenFrame, error) {
	return nil, errors.New("watched " + pane)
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
	if _, err := r.Watch(ctx, map[string]any{"pane": "w1:p1"}); err == nil || err.Error() != "watched w1:p1" {
		t.Errorf("a watch of a handle with a pane = %v, want herdr's of it", err)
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

// A server that stops, or execs a newer build in its place, has ended every
// herdr that watched a pane for a device or on the socket: the new build is
// the same process and would know nothing of them. And what the pane showed is
// in neither the server's log nor its store, where the events are too.
func TestNoWatchOutlivesTheServer(t *testing.T) {
	const shown = "c2VjcmV0LW9mLXRoZS1wYW5l" // secret-of-the-pane
	for _, replaced := range []bool{false, true} {
		t.Run(fmt.Sprintf("replaced %v", replaced), func(t *testing.T) {
			bin := t.TempDir()
			scripttest.Write(t, filepath.Join(bin, "herdr"), `[ "$1 $2 $3 $4" = "terminal session observe w1:p1" ] || exit 1
echo $$ >> "`+bin+`/pids"
exec tail -n +1 -f "`+bin+`/pane"
`)
			frame := `{"type":"terminal.frame","seq":1,"full":true,"width":400,"height":120,"encoding":"ansi","bytes":"` + shown + `"}` + "\n"
			if err := os.WriteFile(filepath.Join(bin, "pane"), []byte(frame), 0o600); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			observing := func() (running, started int) {
				b, _ := os.ReadFile(filepath.Join(bin, "pids"))
				for _, f := range strings.Fields(string(b)) {
					started++
					if pid, _ := strconv.Atoi(f); testload.Running(pid) {
						running++
					}
				}
				return running, started
			}

			c := home(t)
			token := operatorsDevice(t, c)
			st, err := store.Open(c.DBPath(), agents.Catalogue())
			if err != nil {
				t.Fatal(err)
			}
			ctx := context.Background()
			if _, err := st.PutCrew(ctx, store.CrewMember{Name: "yardmaster", Runner: "herdr"}, "jo"); err != nil {
				t.Fatal(err)
			}
			if err := st.CrewStartedFor(ctx, "yardmaster", "", map[string]any{"pane": "w1:p1"}); err != nil {
				t.Fatal(err)
			}
			st.Close(ctx)

			logged := &lockedBuffer{}
			r := &runner{c: c, hookGrace: time.Hour, log: slog.New(slog.NewTextHandler(logged, &slog.HandlerOptions{Level: slog.LevelDebug}))}
			left := make(chan int, 1)
			var path string
			if replaced {
				r.rev, r.check = "old", 20*time.Millisecond
				r.bin, path = binary(t, "old", func([]string) error {
					n, _ := observing()
					left <- n
					return nil
				})
			}
			addr, done, stop := startStoppableOnFreeAddr(t, r, func(addr string) { c.HookAddr = addr })

			device, answers := dialHooks(t, addr)
			fmt.Fprintf(device, "GET /user/screen?session=yardmaster HTTP/1.1\r\nHost: %s\r\nAuthorization: Bearer %s\r\n\r\n", addr, token)
			local, err := net.Dial("unix", c.Socket())
			if err != nil {
				t.Fatal(err)
			}
			defer local.Close()
			fmt.Fprint(local, "GET /screen?session=yardmaster HTTP/1.1\r\nHost: yard\r\n\r\n")
			for from, answer := range map[string]*bufio.Reader{"the device": answers, "the socket": bufio.NewReader(local)} {
				resp, err := http.ReadResponse(answer, nil)
				if err != nil {
					t.Fatal(err)
				}
				defer resp.Body.Close()
				line, _ := bufio.NewReader(resp.Body).ReadString('\n')
				if resp.StatusCode != http.StatusOK || !strings.Contains(line, `"frame":"`+shown+`"`) {
					t.Fatalf("%s: %s %q, want the pane's frame", from, resp.Status, line)
				}
			}
			if running, started := observing(); running != 2 || started != 2 {
				t.Fatalf("%d of %d observers run beside two open streams", running, started)
			}
			// Once a next request has begun to arrive, net/http no longer sees the
			// connection cut while this one is served: the request's end does not
			// end the observer, so the server must.
			fmt.Fprint(device, "GET /user/me HTTP/1.1\r\n")

			if replaced {
				install(t, path, "new")
				select {
				case n := <-left:
					if n != 0 {
						t.Errorf("%d observers are left as the new build is started", n)
					}
				case <-time.After(testload.Scale(10 * time.Second)):
					t.Fatal("the server was never replaced")
				}
			} else {
				stop()
			}
			waitStopped(t, done)
			if n, _ := observing(); n != 0 {
				t.Errorf("%d observers are left of the stopped server", n)
			}
			kept, err := os.ReadFile(c.DBPath())
			if err != nil {
				t.Fatal(err)
			}
			for where, b := range map[string]string{"log": logged.String(), "store": string(kept)} {
				if strings.Contains(b, shown) || strings.Contains(b, "secret-of-the-pane") {
					t.Errorf("the server's %s holds what the pane showed", where)
				}
			}
		})
	}
}
