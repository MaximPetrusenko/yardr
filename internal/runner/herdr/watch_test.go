package herdr

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"yardr.dev/yardr/internal/scripttest"
	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/testload"
)

// watchedHerdr is a stand-in herdr in dir whose `terminal session observe
// <pane>` prints the lines of the file named after the pane, and what is
// added to it, until it is killed. It leaves its pid in dir/pids. A pane with
// no file is one it cannot reach a server for, and hangs is one it never
// answers about.
func watchedHerdr(t *testing.T) (*Herdr, string) {
	t.Helper()
	dir := t.TempDir()
	scripttest.Write(t, filepath.Join(dir, "herdr"), `[ "$1 $2 $3 $5 $6 $7 $8" = "terminal session observe --cols 400 --rows 120" ] || exit 64
echo $$ >> "`+dir+`/pids"
[ -f "`+dir+`/$4" ] || { echo "herdr: failed to connect to server" >&2; exit 1; }
exec tail -n +1 -f "`+dir+`/$4"
`)
	return &Herdr{Bin: filepath.Join(dir, "herdr")}, dir
}

func frameLine(seq int, full bool, bytes string) string {
	return fmt.Sprintf(`{"type":"terminal.frame","seq":%d,"full":%v,"width":400,"height":120,"encoding":"ansi","bytes":%q}`+"\n", seq, full, bytes)
}

// draw adds lines to what the stand-in shows of pane.
func draw(t *testing.T, dir, pane, lines string) {
	t.Helper()
	f, err := os.OpenFile(filepath.Join(dir, pane), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	mustT(t, err)
	_, err = f.WriteString(lines)
	mustT(t, err)
	mustT(t, f.Close())
}

// observing counts the stand-ins of dir that still run.
func observing(t *testing.T, dir string) (n int) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, "pids"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	for _, f := range strings.Fields(string(b)) {
		pid, err := strconv.Atoi(f)
		mustT(t, err)
		if testload.Running(pid) {
			n++
		}
	}
	return n
}

func nextFrame(t *testing.T, frames <-chan store.ScreenFrame) (store.ScreenFrame, bool) {
	t.Helper()
	select {
	case f, ok := <-frames:
		return f, ok
	case <-time.After(testload.Scale(10 * time.Second)):
		t.Fatal("the watch neither handed over a frame nor closed")
		return store.ScreenFrame{}, false
	}
}

// A watch hands over herdr's frames unchanged, however long the line, and
// ends with the pane, with its reader or with the server, its process gone
// each time.
func TestWatchPane(t *testing.T) {
	h, dir := watchedHerdr(t)
	ctx := context.Background()
	long := strings.Repeat("QUJD", 30_000)
	draw(t, dir, "p1", frameLine(1, true, long)+`{"type":"terminal.later","bytes":"unknown"}`+"\n")
	frames, err := h.WatchPane(ctx, "p1")
	mustT(t, err)
	if f, _ := nextFrame(t, frames); f != (store.ScreenFrame{Bytes: long, Cols: 400, Rows: 120, Full: true}) {
		t.Errorf("the first frame is %d bytes, %dx%d, full %v, want the %d of the line as they stand", len(f.Bytes), f.Cols, f.Rows, f.Full, len(long))
	}
	draw(t, dir, "p1", frameLine(2, false, "G1s/MjU+aA=="))
	if f, _ := nextFrame(t, frames); f.Bytes != "G1s/MjU+aA==" || f.Full || f.Ended != "" {
		t.Errorf("the next frame = %+v, want the change", f)
	}
	draw(t, dir, "p1", `{"type":"terminal.closed","reason":"terminal t1 exited"}`+"\n")
	if f, _ := nextFrame(t, frames); f != (store.ScreenFrame{Ended: "terminal t1 exited"}) {
		t.Errorf("the closed pane = %+v, want its end", f)
	}
	if f, ok := nextFrame(t, frames); ok || observing(t, dir) != 0 {
		t.Errorf("after the end = %+v (open %v) with %d observers, want it closed and none left", f, ok, observing(t, dir))
	}

	draw(t, dir, "gone", `{"type":"terminal.closed","reason":"terminal target gone not found"}`+"\n")
	draw(t, dir, "hangs", "")
	start := watchStart
	for _, c := range []struct{ pane, says string }{
		{"gone", "terminal target gone not found"},
		{"down", "exit status 1: herdr: failed to connect to server"},
		{"hangs", "showed nothing of the pane"},
	} {
		if watchStart = start; c.pane == "hangs" {
			watchStart = 100 * time.Millisecond
		}
		if _, err := h.WatchPane(ctx, c.pane); err == nil || !strings.Contains(err.Error(), c.says) {
			t.Errorf("a watch of the pane %s = %v, want it refused, saying %q", c.pane, err, c.says)
		}
	}
	watchStart = start
	if n := observing(t, dir); n != 0 {
		t.Errorf("%d observers are left of refused watches", n)
	}

	// Eight at a time, and one that ends makes room.
	draw(t, dir, "p2", frameLine(1, true, "QQ=="))
	one, leave := context.WithCancel(ctx)
	first, err := h.WatchPane(one, "p2")
	mustT(t, err)
	var rest []<-chan store.ScreenFrame
	for range maxWatches - 1 {
		f, err := h.WatchPane(ctx, "p2")
		mustT(t, err)
		rest = append(rest, f)
	}
	if _, err := h.WatchPane(ctx, "p2"); !errors.Is(err, store.ErrWatchesFull) {
		t.Errorf("a watch past the %d = %v, want ErrWatchesFull", maxWatches, err)
	}
	// Its reader goes with a frame untaken.
	leave()
	for ok := true; ok; {
		_, ok = nextFrame(t, first)
	}
	if n := observing(t, dir); n != maxWatches-1 {
		t.Errorf("%d observers after one reader went, want %d", n, maxWatches-1)
	}
	again, err := h.WatchPane(ctx, "p2")
	mustT(t, err)

	h.EndWatches()
	if n := observing(t, dir); n != 0 {
		t.Errorf("%d observers are left when EndWatches returns", n)
	}
	for _, f := range append(rest, again) {
		for ok := true; ok; {
			var got store.ScreenFrame
			if got, ok = nextFrame(t, f); got.Ended != "" {
				t.Errorf("a watch the server ended says the pane did: %+v", got)
			}
		}
	}
	if _, err := h.WatchPane(ctx, "p2"); err == nil || !strings.Contains(err.Error(), "stopping") {
		t.Errorf("a watch after EndWatches = %v, want it refused", err)
	}
}
