package herdr

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strconv"
	"sync"
	"time"

	"yardr.dev/yardr/internal/dispatch"
	"yardr.dev/yardr/internal/store"
)

const (
	// maxWatches is how many panes are watched at a time. Each is a herdr
	// process of its own, of about 9 MB.
	maxWatches = 8
	// The size a pane is watched at: more than one is likely to have. herdr
	// draws the whole pane at the top left of it and blank beyond, through
	// every resize, where a smaller size cuts the pane.
	watchCols, watchRows = 400, 120
)

// watchStart bounds the wait for a watch's first frame, which takes herdr
// under half a second: a herdr that hangs is an answer too. A variable so
// tests can shorten it.
var watchStart = 10 * time.Second

// watches are the panes being watched, by the process that watches each.
type watches struct {
	mu    sync.Mutex
	open  map[*exec.Cmd]context.CancelFunc
	ended bool           // EndWatches was called
	gone  sync.WaitGroup // of the processes in open
}

// WatchPane hands over what pane shows as it changes: the whole screen first,
// then each change, as herdr's own frames, for as long as ctx lives. It reads
// the pane and nothing else: herdr takes no key from an observer. It answers
// once the first frame is there, so a pane herdr does not have is an error.
//
// The channel holds no queue. The next line is read when the last was taken,
// and what a slow reader leaves standing fills the pipe, whereupon herdr
// skips to the screen as it then is. It closes when the process is gone, after
// a frame with Ended where herdr said that the pane closed.
func (h *Herdr) WatchPane(ctx context.Context, pane string) (<-chan store.ScreenFrame, error) {
	if err := h.followSetting(ctx); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	cmd := herdrCommand(ctx, h.Bin, "terminal", "session", "observe", pane,
		"--cols", strconv.Itoa(watchCols), "--rows", strconv.Itoa(watchRows))
	// Of a program that wrapped herdr and left a child on its output, Wait
	// would wait for the child.
	cmd.WaitDelay = time.Second
	stderr := &headWriter{room: 1 << 10}
	cmd.Stderr = stderr
	out, err := h.startWatch(cmd, cancel)
	if err != nil {
		cancel()
		return nil, err
	}
	end := func() error {
		cancel()
		err := cmd.Wait()
		h.watches.mu.Lock()
		delete(h.watches.open, cmd)
		h.watches.mu.Unlock()
		h.watches.gone.Done()
		return err
	}
	// The read ends with ctx whoever else still holds the pipe.
	context.AfterFunc(ctx, func() { out.Close() })
	lines := bufio.NewReader(out)
	late := time.AfterFunc(watchStart, cancel)
	frame, err := readFrame(lines)
	inTime := late.Stop()
	if err == nil && frame.Ended == "" && inTime {
		frames := make(chan store.ScreenFrame)
		go func() {
			defer close(frames)
			defer end()
			for err == nil {
				select {
				case frames <- frame:
				case <-ctx.Done():
					return
				}
				if frame.Ended != "" {
					return
				}
				frame, err = readFrame(lines)
			}
		}()
		return frames, nil
	}
	exit := end()
	switch {
	case !inTime:
		return nil, dispatch.Runtime(fmt.Errorf("herdr showed nothing of the pane within %v", watchStart))
	case frame.Ended != "":
		return nil, fmt.Errorf("herdr does not show its pane: %s", frame.Ended)
	}
	return nil, dispatch.Runtime(fmt.Errorf("herdr terminal session observe ended before its first frame: %w: %s",
		cmp.Or(exit, err), bytes.TrimSpace(stderr.head)))
}

// startWatch starts cmd as one of the open watches, ended by cancel, and
// answers its output. The count is taken and the process started under one
// lock, so EndWatches misses none.
func (h *Herdr) startWatch(cmd *exec.Cmd, cancel context.CancelFunc) (io.ReadCloser, error) {
	w := &h.watches
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.ended {
		return nil, errors.New("the yard's server is stopping")
	}
	if len(w.open) >= maxWatches {
		return nil, store.ErrWatchesFull
	}
	out, err := cmd.StdoutPipe()
	if err == nil {
		err = cmd.Start()
	}
	if err != nil {
		return nil, dispatch.Runtime(fmt.Errorf("herdr terminal session observe: %w", err))
	}
	if w.open == nil {
		w.open = map[*exec.Cmd]context.CancelFunc{}
	}
	w.open[cmd] = cancel
	w.gone.Add(1)
	return out, nil
}

// EndWatches ends every watch, refuses new ones from then on and returns when
// their processes are gone. A server calls it as it stops: its readers'
// handlers may outlive their connections, and a replace puts the new program
// in this process, which would know nothing of the children it has.
func (h *Herdr) EndWatches() {
	h.watches.mu.Lock()
	h.watches.ended = true
	for _, cancel := range h.watches.open {
		cancel()
	}
	h.watches.mu.Unlock()
	h.watches.gone.Wait()
}

// readFrame is the next frame of what `observe` prints, a JSON line each, or
// the end of them. A full frame of a coloured screen is a line past 64 KiB,
// so no bound is put on one. A line of a kind this build does not know is
// passed over. No error carries the line, which is what the pane shows.
func readFrame(r *bufio.Reader) (store.ScreenFrame, error) {
	for {
		b, err := r.ReadBytes('\n')
		if err != nil {
			return store.ScreenFrame{}, err
		}
		var line struct {
			Type          string
			Full          bool
			Width, Height int
			Bytes, Reason string
		}
		if json.Unmarshal(b, &line) != nil {
			return store.ScreenFrame{}, errors.New("a line that is no JSON")
		}
		switch line.Type {
		case "terminal.frame":
			return store.ScreenFrame{Cols: line.Width, Rows: line.Height, Full: line.Full, Bytes: line.Bytes}, nil
		case "terminal.closed":
			return store.ScreenFrame{Ended: line.Reason}, nil
		}
	}
}

// headWriter keeps the first room bytes written to it and drops the rest: a
// watch may run for hours.
type headWriter struct {
	head []byte
	room int
}

func (w *headWriter) Write(b []byte) (int, error) {
	keep := min(len(b), w.room)
	w.head = append(w.head, b[:keep]...)
	w.room -= keep
	return len(b), nil
}
