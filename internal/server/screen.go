package server

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"
	"time"

	runnerpkg "yardr.dev/yardr/internal/runner"
	"yardr.dev/yardr/internal/store"
)

// What SessionScreen reads of an exec session's log at most: the end of what
// the command printed, as a pane's screen is the end of what an agent did.
const (
	screenLogBytes = 64 << 10
	screenLogLines = 200
)

// screenReader is the store's ScreenReader: a session with a pane is read as
// herdr shows it, one without, an exec session's, from the log its command's
// output goes to. The latest action is read from an agent's session file, so
// only a session with a pane has one.
type screenReader struct {
	panes interface {
		PaneScreen(ctx context.Context, pane string) (string, error)
		Action(ctx context.Context, handle map[string]any) (string, time.Time, error)
		WatchPane(ctx context.Context, pane string) (<-chan store.ScreenFrame, error)
	}
}

func (r screenReader) Watch(ctx context.Context, handle map[string]any) (<-chan store.ScreenFrame, error) {
	pane, _ := handle["pane"].(string)
	return r.panes.WatchPane(ctx, pane)
}

func (r screenReader) Screen(ctx context.Context, handle map[string]any) (string, error) {
	if pane, _ := handle["pane"].(string); pane != "" {
		return r.panes.PaneScreen(ctx, pane)
	}
	path, _ := handle["log"].(string)
	// A handle comes back from the store with its numbers as float64. One
	// without a start, from a build before it was kept, reads from 0.
	from, _ := runnerpkg.UintOf(handle["log_from"])
	screen, err := logScreen(path, int64(from))
	if err != nil {
		// The caller knows the session, and not where the yard keeps its log.
		var named *fs.PathError
		if errors.As(err, &named) {
			err = named.Err
		}
		return "", fmt.Errorf("cannot read its log: %w", err)
	}
	return screen, nil
}

func (r screenReader) Action(ctx context.Context, handle map[string]any) (string, time.Time, error) {
	if pane, _ := handle["pane"].(string); pane == "" {
		return "", time.Time{}, nil
	}
	text, at, err := r.panes.Action(ctx, handle)
	// The caller knows the session, and not where the harness keeps its file.
	var named *fs.PathError
	if errors.As(err, &named) {
		err = fmt.Errorf("cannot read its session file: %w", named.Err)
	}
	return text, at, err
}

// logScreen is what the file at path holds after its first from bytes, at
// most the last screenLogBytes of that and of those the last screenLogLines,
// as valid UTF-8. Colours and carriage returns stay, for the client to draw.
func logScreen(path string, from int64) (string, error) {
	// A group's log may name a pipe, and opening one blocks.
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", errors.New("it is not a regular file")
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	size := info.Size()
	// A log cut back since the session started holds nothing to answer: what
	// stands before from may be another session's.
	start := min(from, size)
	cut := size-screenLogBytes > start
	if cut {
		// One byte early, which tells whether the cut falls inside a line.
		start = size - screenLogBytes - 1
	}
	b, err := io.ReadAll(io.NewSectionReader(f, start, size-start))
	if err != nil {
		return "", err
	}
	if cut {
		// Up to the first line break is what the cut left of a line, or that
		// break alone. Where nothing follows it, the read is the end of one long
		// line, which is all there is to show.
		if _, rest, _ := bytes.Cut(b, []byte{'\n'}); len(rest) > 0 {
			b = rest
		} else if len(b) > screenLogBytes {
			b = b[1:]
		}
	}
	return strings.ToValidUTF8(string(lastLines(b, screenLogLines)), "\uFFFD"), nil
}

// lastLines is the last n lines of b. A line break that ends b ends its last
// line and starts no other.
func lastLines(b []byte, n int) []byte {
	i := len(bytes.TrimSuffix(b, []byte{'\n'}))
	for ; n > 0; n-- {
		if i = bytes.LastIndexByte(b[:i], '\n'); i < 0 {
			return b
		}
	}
	return b[i+1:]
}
