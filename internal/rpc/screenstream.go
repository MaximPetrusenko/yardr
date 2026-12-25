package rpc

import (
	"context"
	"errors"
	"net/http"
	"time"

	"yardr.dev/yardr/internal/store"
)

// ScreenBeat is how often a screen stream has a line though its pane stands
// still. Before each line the caller is judged again, so it is also the
// longest a stream outlives what let it open.
const ScreenBeat = 5 * time.Second

// screenLine is one line of a screen stream: a frame, the beat (At alone), or
// why the stream ended (Ended alone).
type screenLine struct {
	At    *int64 `json:"at,omitempty"` // milliseconds since the first line
	Cols  int    `json:"cols,omitempty"`
	Rows  int    `json:"rows,omitempty"`
	Full  bool   `json:"full,omitempty"`
	Frame string `json:"frame,omitempty"`
	Ended string `json:"ended,omitempty"`
}

// screen streams what the pane of the session ?session= names shows, from its
// first frame on, which it waits for before it answers 200. still, when given,
// is asked before every line, and the stream closes without a word when it
// says no: the listener judges its device again, where the socket judged the
// calling process as the stream opened (docs/api.md, "A session's pane, live").
//
// A frame is written here and kept nowhere: not in the log, an event or the
// store. An end the yard cannot account for (herdr died, the server stops) has
// no last line, since the session may live on.
func (a *api) screen(w http.ResponseWriter, r *http.Request, still func() bool) {
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	frames, stands, err := a.st.WatchSession(ctx, r.URL.Query().Get("session"))
	switch {
	case errors.Is(err, store.ErrNotFound):
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	case errors.Is(err, store.ErrWatchesFull):
		w.Header().Set("Retry-After", "5")
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
		return
	case err != nil:
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	beat := time.NewTicker(a.beat)
	defer beat.Stop()
	var opened time.Time
	ended := false
	stream(w, r, a.writeTimeout, func() (any, bool) {
		if ended {
			return nil, false
		}
		var line screenLine
		select {
		case f, ok := <-frames:
			if !ok {
				return nil, false
			}
			if f.Ended != "" {
				line.Ended = "the pane closed"
				break
			}
			line.Frame = f.Bytes
			if f.Full {
				line.Full, line.Cols, line.Rows = true, f.Cols, f.Rows
			}
		case <-beat.C:
			if !stands(ctx) {
				line.Ended = "the session ended or has another pane"
			}
		}
		if still != nil && !still() {
			return nil, false
		}
		if ended = line.Ended != ""; !ended {
			if opened.IsZero() {
				opened = time.Now()
			}
			at := time.Since(opened).Milliseconds()
			line.At = &at
		}
		return line, true
	})
}

// socketScreen is screen for a caller on the socket: whoever may make the call
// SessionScreen, asked once, since a process does not stop being an agent's.
func (a *api) socketScreen(w http.ResponseWriter, r *http.Request) {
	ctx, err := callerCtx(r)
	if err == nil {
		err = allowed(ctx, a.st, "SessionScreen")
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}
	a.screen(w, r, nil)
}

// screen is the screen stream for a device, held to all that SessionScreen is
// held to: there for a device of an operator alone, and taken only as that
// call's row of transports has it. A user made a member keeps their paired
// device, so the role is asked again before every line, beside the device.
func (u *UserServer) screen(w http.ResponseWriter, r *http.Request) {
	c := callerOf(r)
	operator := func() bool { return u.operatorCall(r.Context(), c, "SessionScreen") }
	if !operator() {
		http.NotFound(w, r)
		return
	}
	if why := u.operatorInTheClear(r, "SessionScreen"); why != "" {
		http.Error(w, why, http.StatusForbidden)
		return
	}
	release, ok := u.holdStream(w, c)
	if !ok {
		return
	}
	defer release()
	credential, _ := bearer(r.Header.Values("Authorization"))
	u.api.screen(w, r, func() bool { return u.streamStill(r, c, credential) && operator() })
}

// holdStream counts one more stream of the device c, the events and a screen
// alike, until release. Past StreamsPerCredential it answers w and is not ok.
func (u *UserServer) holdStream(w http.ResponseWriter, c *Caller) (release func(), ok bool) {
	key := c.User + "\x00" + c.SaidBy
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.streams[key] >= StreamsPerCredential {
		w.Header().Set("Retry-After", "5")
		http.Error(w, "too many streams are open for this device: close one, or try again shortly", http.StatusServiceUnavailable)
		return nil, false
	}
	u.streams[key]++
	return func() {
		u.mu.Lock()
		defer u.mu.Unlock()
		// A device with no stream left is forgotten.
		if u.streams[key]--; u.streams[key] <= 0 {
			delete(u.streams, key)
		}
	}, true
}
