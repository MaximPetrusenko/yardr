package cli

import (
	"context"
	"testing"

	"yardr.dev/yardr/internal/store"
)

// journal answers EventsOfKind with its events of that kind, whatever kind
// they were logged under: LogDispatch takes only today's kinds, and a journal
// an earlier release wrote keeps its old ones.
type journal struct {
	store.API
	evs []store.Event
}

func (j journal) EventsOfKind(_ context.Context, kind string, limit int) ([]store.Event, error) {
	var out []store.Event
	for _, e := range j.evs {
		if e.Kind == kind {
			out = append(out, e)
		}
	}
	return out[max(0, len(out)-limit):], nil
}

// A block logged under the crew's old name (resident_blocked) keeps its
// reason, as a start under its old name still ends it; and neither is lost
// under a hundred other sessions' events of the same kind.
func TestStartBlockedOldKinds(t *testing.T) {
	t.Parallel()
	ev := func(seq uint64, kind, reason string) store.Event {
		j := "j"
		return store.Event{Seq: seq, Kind: kind, Bead: &j, Data: map[string]any{"user": "", "reason": reason}}
	}
	others := func(from uint64, kind string) []store.Event {
		var out []store.Event
		for i := range uint64(100) {
			e := ev(from+i, kind, "")
			if i%2 == 0 {
				e.Data["user"] = "u"
			} else {
				other := "k"
				e.Bead = &other
			}
			out = append(out, e)
		}
		return out
	}
	r := store.CrewMember{Enabled: true, Journal: "j"}
	for _, c := range []struct {
		evs  []store.Event
		want string
	}{
		{[]store.Event{ev(1, "resident_blocked", "pane w1:p1")}, "pane w1:p1"},
		{[]store.Event{ev(1, "resident_started", ""), ev(2, "resident_blocked", "pane w1:p1")}, "pane w1:p1"},
		{[]store.Event{ev(1, "resident_blocked", "pane w1:p1"), ev(2, "resident_started", "")}, ""},
		{append(append([]store.Event{ev(1, "crew_blocked", "pane w1:p1")}, others(2, "crew_blocked")...), others(200, "crew_started")...), "pane w1:p1"},
		{append([]store.Event{ev(1, "crew_blocked", "pane w1:p1"), ev(2, "crew_stopped", "")}, others(3, "crew_stopped")...), ""},
	} {
		if got := startBlocked(context.Background(), journal{evs: c.evs}, r, ""); got != c.want {
			t.Errorf("%d events from %s: startBlocked = %q, want %q", len(c.evs), c.evs[0].Kind, got, c.want)
		}
	}
}
