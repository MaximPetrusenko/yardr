package store

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	bolt "go.etcd.io/bbolt"
)

// SessionScreen is what a running session shows: its pane's visible screen,
// with the terminal's styling left in as SGR escapes, or the end of what an
// exec session's command has printed.
type SessionScreen struct {
	Screen string `json:"screen"`
}

// SessionAction is the latest thing a session's agent did, in a line, and when:
// both left out where there is nothing to say.
type SessionAction struct {
	Text string    `json:"text,omitempty"`
	At   time.Time `json:"at,omitzero"`
}

// ScreenReader reads what a session shows, from its runner's handle: the reads
// SessionScreen and SessionAction answer with. The process that owns the store
// registers it (SetScreenReader); a store no server owns has none.
type ScreenReader interface {
	Screen(ctx context.Context, handle map[string]any) (string, error)
	Action(ctx context.Context, handle map[string]any) (string, time.Time, error)
}

// SetScreenReader tells the store how its owning process reads a session's
// screen, as SetPackReader tells it how it reads the packs yardr embeds. A
// store no server owns has none, and refuses a screen read, naming the server.
func (s *Store) SetScreenReader(r ScreenReader) { s.screenReader = r }

// SessionScreen answers what the session session names shows: its pane's
// visible screen with the ANSI styling, read passively (docs/groups.md "How a
// pane is read"), or what an exec session's command has printed to its log.
// session is a session id, the herdr agent name of a live session (starting or
// running) or its runner as the board shows it ("exec pid 1234"), or a crew
// member's name, in that order; a crew member's name is its own session's
// screen. It is the operator's call (rpc.OperatorCalls): on the socket the
// operator's alone, and on the listener a device of an operator's. A screen
// can show what an agent or a script printed, a secret among it.
func (s *Store) SessionScreen(ctx context.Context, session string) (*SessionScreen, error) {
	h, what, live, err := s.sessionHandle(ctx, session)
	if err != nil {
		return nil, err
	}
	// A log is read only while its session is live: a group's sessions may
	// share one, and what follows a finished session's output is another's.
	pane, _ := h["pane"].(string)
	if log, _ := h["log"].(string); pane == "" && (log == "" || !live) {
		return nil, fmt.Errorf("%s has no pane", what)
	}
	if s.screenReader == nil {
		return nil, fmt.Errorf("%s: no server has registered a screen reader on this store", what)
	}
	screen, err := s.screenReader.Screen(ctx, h)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", what, err)
	}
	return &SessionScreen{Screen: screen}, nil
}

// SessionAction answers the latest thing the agent of a session did. It names a
// session as SessionScreen does, and is the operator's alone: the words are the
// agent's own. Nothing is stored. A session that is not live or has no pane, and
// a store with no reader, answer nothing rather than an error.
func (s *Store) SessionAction(ctx context.Context, session string) (*SessionAction, error) {
	h, what, live, err := s.sessionHandle(ctx, session)
	if err != nil {
		return nil, err
	}
	a := &SessionAction{}
	if pane, _ := h["pane"].(string); !live || pane == "" || s.screenReader == nil {
		return a, nil
	}
	if a.Text, a.At, err = s.screenReader.Action(ctx, h); err != nil {
		return nil, fmt.Errorf("%s: %w", what, err)
	}
	return a, nil
}

// SessionInterrupt is what InterruptSession answers: the interrupt key was
// sent to the session's agent.
type SessionInterrupt struct {
	Sent bool `json:"sent"`
}

// Interrupter soft-stops a working agent through its runner:
// it sends the harness's proven
// interrupt key (Escape) once, never ending the pane or process, and
// reports whether it sent it. The process that owns the store registers
// it (SetInterrupter); a store no server owns has none.
type Interrupter interface {
	InterruptAgent(ctx context.Context, handle map[string]any) (sent bool, err error)
}

// SetInterrupter tells the store how its owning process soft-interrupts an
// agent, as SetScreenReader does for a screen read.
func (s *Store) SetInterrupter(i Interrupter) { s.interrupter = i }

// InterruptSession soft-cancels the turn of the running session session
// names (a session id, a live session's herdr agent name, or a crew
// member's name, as SessionScreen takes it) by sending its harness's
// interrupt key once through the runner. It is refused for a session that
// is not running, has no pane, or whose runner or harness has no proven
// key, and where the agent reads idle, at a dialog or a login screen, or
// is not offering the key: nothing is sent then. It is the operator's call
// (rpc.OperatorCalls).
func (s *Store) InterruptSession(ctx context.Context, session string) (*SessionInterrupt, error) {
	h, what, live, err := s.sessionHandle(ctx, session)
	if err != nil {
		return nil, err
	}
	if !live {
		return nil, fmt.Errorf("%s is not running; only a running agent's turn is interrupted", what)
	}
	if pane, _ := h["pane"].(string); pane == "" {
		return nil, fmt.Errorf("%s has no pane to interrupt", what)
	}
	if s.interrupter == nil {
		return nil, fmt.Errorf("%s: no server has registered an interrupter on this store", what)
	}
	sent, err := s.interrupter.InterruptAgent(ctx, h)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", what, err)
	}
	if !sent {
		return nil, fmt.Errorf("%s was sent no interrupt: its agent is not working, is at a dialog or a login screen, or its runner or harness has no proven interrupt key", what)
	}
	return &SessionInterrupt{Sent: true}, nil
}

// NudgeStalled is a key of a session's handle: when a send of yardr's into
// the session stalled, which may have left a person's words in its input.
// While it stands yardr types nothing into the session. It holds the time,
// never the text, and ends with the session.
const NudgeStalled = "nudge_stalled_at"

const nudgeHoldLiftedEvent = "nudge_hold_lifted"

// ClearNudgeHold lifts the hold on the session session names, a bead
// session's id or a crew member's name (all of its sessions), and says
// whether there was one. The person who calls it has looked at the pane first,
// so it is the operator's call (rpc.Access).
func (s *Store) ClearNudgeHold(ctx context.Context, session string) (lifted bool, err error) {
	lift := func(h map[string]any) { lifted = lifted || h[NudgeStalled] != nil; delete(h, NudgeStalled) }
	if _, err = s.GetSession(ctx, session); err == nil {
		err = s.changeSession(session, func(w *wtx, st *Session) error {
			if st.Handle[NudgeStalled] == nil {
				lift(st.Handle)
				return nil
			}
			lift(st.Handle)
			operator, err := operatorIn(w.Tx)
			if err != nil {
				return err
			}
			actor, err := paneAuthor(w.Tx, callerOf(ctx), operator)
			if err != nil {
				return err
			}
			return w.event("", nudgeHoldLiftedEvent, actor, map[string]any{"session": session})
		})
		return lifted, err
	} else if !errors.Is(err, ErrNotFound) {
		return false, err
	}
	r, err := s.GetCrew(ctx, session)
	if err != nil {
		return false, err
	}
	logged := false
	for _, user := range append([]string{""}, slices.Sorted(maps.Keys(r.Conversations))...) {
		if r.Session(user).Handle[NudgeStalled] == nil {
			continue
		}
		if err = s.changeCrewSession(session, user, func(w *wtx, _ *CrewMember, st *CrewSession) error {
			if st.Handle[NudgeStalled] == nil {
				lift(st.Handle)
				return nil
			}
			lift(st.Handle)
			if logged {
				return nil
			}
			logged = true
			operator, err := operatorIn(w.Tx)
			if err != nil {
				return err
			}
			actor, err := paneAuthor(w.Tx, callerOf(ctx), operator)
			if err != nil {
				return err
			}
			return w.event("", nudgeHoldLiftedEvent, actor, map[string]any{"crew": session})
		}); err != nil {
			break
		}
	}
	return lifted, err
}

// sessionHandle is the runner handle of the session session names, with
// how a refusal names it and whether it is live: a session id first, else
// one live session by its herdr agent name or as the board shows its runner,
// else a crew member's name, whose own session's handle it is. The agent name
// and the runner are read through the live index, so a finished session
// answers to neither. A name shared by two live sessions is refused and names
// both; an unmatched name is not found.
func (s *Store) sessionHandle(ctx context.Context, session string) (handle map[string]any, what string, live bool, err error) {
	sess, err := s.GetSession(ctx, session)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return nil, "", false, err
	}
	if err == nil {
		return sess.Handle, "session " + session, sess.State == "running" && !sess.Manual(), nil
	}
	type match struct {
		id, agent string
		handle    map[string]any
		running   bool
	}
	var matches []match
	if err := s.read(func(tx *bolt.Tx) error {
		live, err := s.liveSessions(tx, "")
		if err != nil {
			return err
		}
		for _, l := range live {
			// A bare runner's name ("exec", "manual") names no session.
			agent, _ := l.Handle["agent"].(string)
			if shown := l.RunnerShown(); agent != "" && agent == session || shown == session && shown != l.RunnerName() {
				matches = append(matches, match{l.ID, session, l.Handle, l.State == "running" && !l.Manual()})
			}
		}
		return nil
	}); err != nil {
		return nil, "", false, err
	}
	crew, err := s.Crew(ctx)
	if err != nil {
		return nil, "", false, err
	}
	// A crew member's line session and each user's conversation session
	// are agents of their own: a bridge names the one it talks to.
	for _, r := range crew {
		for _, user := range append([]string{""}, slices.Sorted(maps.Keys(r.Conversations))...) {
			cs := r.Session(user)
			if agent, _ := cs.Handle["agent"].(string); agent != "" && agent == session && cs.Live() {
				matches = append(matches, match{"crew member " + r.Name, session, cs.Handle, true})
			}
		}
	}
	if len(matches) > 1 {
		ids := make([]string, len(matches))
		for i, m := range matches {
			ids[i] = m.id
		}
		return nil, "", false, fmt.Errorf("%s names live sessions %s", session, strings.Join(ids, ", "))
	}
	if len(matches) == 1 {
		return matches[0].handle, "session " + session, matches[0].running, nil
	}
	r, err := s.GetCrew(ctx, session)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil, "", false, fmt.Errorf("session %s: %w", session, ErrNotFound)
		}
		return nil, "", false, err
	}
	// The member's line session, else the one conversation session live;
	// several are refused naming their agents, never guessed at.
	cs := r.Session("")
	if !cs.Live() {
		var agents []string
		var only CrewSession
		for _, user := range slices.Sorted(maps.Keys(r.Conversations)) {
			if c := r.Conversations[user]; c.Live() {
				a, _ := c.Handle["agent"].(string)
				agents = append(agents, a)
				only = c
			}
		}
		switch {
		case len(agents) == 1:
			cs = only
		case len(agents) > 1:
			return nil, "", false, fmt.Errorf("crew member %s has no live line session and live conversation sessions %s; name one", session, strings.Join(agents, ", "))
		}
	}
	return cs.Handle, "crew member " + session, cs.Live(), nil
}

// sessionActor is the actor the session runs as: the agent its runner
// recorded on its handle (a herdr session runs as it, its YARDR_ACTOR),
// or its group for an exec session, whose scripts run as the group. ""
// when the handle names no agent and the runner is none of those.
func sessionActor(sess *Session) string {
	if agent, _ := sess.Handle["agent"].(string); agent != "" {
		return agent
	}
	if sess.RunnerName() == "exec" {
		return sess.Group
	}
	return ""
}
