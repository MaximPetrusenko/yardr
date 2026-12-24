package dispatch

import (
	"context"
	"maps"

	"yardr.dev/yardr/internal/store"
)

// supervised is a running session as the passes that look after its harness
// see it, a bead's or a crew member's: what is said of it goes on its
// journal, and what must outlive the daemon is marked on its handle.
type supervised interface {
	key() string                                          // names it in the daemon's memory
	journal() string                                      // the bead its events are logged on
	who(data map[string]any) map[string]any               // names it in an event's data
	logged(attrs ...any) []any                            // names it in the log, before attrs
	handle() map[string]any                               // as the pass has it
	keep(h map[string]any)                                // makes h the pass's
	put(context.Context, store.API, map[string]any) error // stores a handle as the session's
	stored(context.Context, store.API) (map[string]any, error)
}

// beadSession is a bead's session, supervised.
type beadSession struct{ *store.Session }

func (s beadSession) key() string     { return s.ID }
func (s beadSession) journal() string { return s.Bead }
func (s beadSession) who(data map[string]any) map[string]any {
	data["session"] = s.ID
	return data
}
func (s beadSession) logged(attrs ...any) []any {
	return append([]any{"session", s.ID, "bead", s.Bead}, attrs...)
}
func (s beadSession) handle() map[string]any { return s.Handle }
func (s beadSession) keep(h map[string]any)  { s.Handle = h }
func (s beadSession) put(ctx context.Context, api store.API, h map[string]any) error {
	return api.SetHandle(ctx, s.ID, h)
}
func (s beadSession) stored(ctx context.Context, api store.API) (map[string]any, error) {
	cur, err := api.GetSession(ctx, s.ID)
	if err != nil {
		return nil, err
	}
	return cur.Handle, nil
}

func (s *memberSession) journal() string { return s.member.Journal }
func (s *memberSession) logged(attrs ...any) []any {
	return append([]any{"crew", s.member.Name, "session", s.label()}, attrs...)
}
func (s *memberSession) handle() map[string]any { return s.st.Handle }
func (s *memberSession) keep(h map[string]any)  { s.st.Handle = h }
func (s *memberSession) put(ctx context.Context, api store.API, h map[string]any) error {
	return api.SetCrewHandleFor(ctx, s.member.Name, s.user, h)
}
func (s *memberSession) stored(ctx context.Context, api store.API) (map[string]any, error) {
	r, err := api.GetCrew(ctx, s.member.Name)
	if err != nil {
		return nil, err
	}
	return r.Session(s.user).Handle, nil
}

// setHandle stores h as the handle of s, and makes it the pass's once it is
// stored. It reports whether it was.
func (d *Dispatcher) setHandle(ctx context.Context, s supervised, h map[string]any) bool {
	if err := s.put(ctx, d.Store, h); err != nil {
		d.Log.Warn("mark a session's handle", s.logged("err", err)...)
		return false
	}
	s.keep(h)
	return true
}

// raise logs the event kind of s, with data and its name, on its journal.
func (d *Dispatcher) raise(ctx context.Context, s supervised, kind string, data map[string]any) {
	if err := d.Store.LogDispatch(ctx, s.journal(), kind, actor, s.who(data)); err != nil {
		d.Log.Warn(kind+" event", s.logged("err", err)...)
	}
}

// withoutHandle is h without keys.
func withoutHandle(h map[string]any, keys ...string) map[string]any {
	out := make(map[string]any, len(h))
	maps.Copy(out, h)
	for _, key := range keys {
		delete(out, key)
	}
	return out
}
