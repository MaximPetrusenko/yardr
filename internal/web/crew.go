package web

import (
	"context"
	"net/http"
	"strings"
	"time"

	"yardr.dev/yardr/internal/limits"
	"yardr.dev/yardr/internal/rpc"
	"yardr.dev/yardr/internal/store"
)

// Crew is /crew's JSON: every crew member of the yard, by name. The page draws
// the conversation /talk opens and the crew in Crew's list. Their journals and
// handoffs are their own and are not shown.
type Crew struct {
	Crew []CrewRow `json:"crew"`
	// Head is the yard's newest seq when the page was read, before its crew.
	Head uint64 `json:"head"`
}

// CrewRow is one crew member: whether it runs, since when, and how much
// of its inbox it has not read.
type CrewRow struct {
	store.CrewMember
	Name string `json:"name"`
	// State is stopped, running or failed, or unknown since the
	// daemon's last pass while the daemon is lost (Lost).
	State string `json:"state"`
	// Status is what the running session is doing, as the daemon last saw
	// it: working, idle, blocked or unknown; absent when none runs.
	Status  string `json:"status,omitempty"`
	Running bool   `json:"running"`
	// Enabled is false for a crew member the daemon was told not to keep up.
	Enabled bool `json:"enabled"`
	// Since is when the running session started; absent when none runs.
	Since *time.Time `json:"since,omitempty"`
	// Up is how long that is, as the page shows it: "3h 4m".
	Up string `json:"up,omitempty"`
	// Agent is what it runs: its runner, kind and model.
	Agent string `json:"agent"`
	// Provider is the subscription it burns (providerOf); absent where
	// none is known and for a crew member of another runner.
	Provider string `json:"provider,omitempty"`
	// Unread counts the events in its inbox it has not acknowledged.
	Unread int `json:"unread"`
	// Restart is why a restart was asked for and has not happened yet.
	Restart string `json:"restart,omitempty"`
	// Lost is whether the daemon is lost (a daemon_lost event stands with
	// no start after it) while the member reads running: its state is
	// then unknown since the daemon's last pass, and Running false.
	Lost bool `json:"lost,omitempty"`
}

// agentOf is the crew member's runner with the kind and model it runs, as
// `yardr crew list` shows it.
func agentOf(r store.CrewMember) string {
	parts := []string{r.Runner}
	for _, k := range []string{"kind", "model"} {
		if v, _ := r.Config[k].(string); v != "" {
			parts = append(parts, v)
		}
	}
	return strings.Join(parts, " · ")
}

// crewRows reads the crew as the crew's page and Crew's list show it.
func (s *Server) crewRows(ctx context.Context) ([]CrewRow, error) {
	rs, err := s.st.Crew(ctx)
	if err != nil {
		return nil, err
	}
	lostAt, lost, err := store.DaemonLostEpisode(ctx, s.st)
	if err != nil {
		return nil, err
	}
	as, err := limits.Answerers(ctx, s.st, s.home)
	if err != nil {
		return nil, err
	}
	out := []CrewRow{}
	member := s.member(ctx)
	for _, res := range rs {
		// Both /crew and /talk embed this record in their JSON.
		if member {
			res = rpc.WithoutCrewConfig(res)
		}
		row := CrewRow{CrewMember: res, Name: res.Name, State: res.State, Status: res.Status, Running: res.Live(), Enabled: res.Enabled,
			Agent: agentOf(res), Restart: res.RestartRequested}
		row.Provider = providerOf(res.Runner, res.Config, as)
		if res.Live() && res.StartedAt != nil {
			row.Since, row.Up = res.StartedAt, age(time.Since(*res.StartedAt))
		}
		// The stored state is only as fresh as the daemon's last pass:
		// while it is lost, a crew member that reads running is unknown,
		// with no live dot and no running-since.
		if lost && res.Live() {
			row.State, row.Status = store.UnknownSince(lostAt), ""
			row.Running, row.Lost = false, true
			row.Since, row.Up = nil, ""
		}
		// The count alone: the events are the crew member's to read.
		inbox, err := s.st.InboxFor(ctx, res.Name, "", 1)
		if err != nil {
			return nil, err
		}
		row.Unread = inbox.Total
		out = append(out, row)
	}
	return out, nil
}

// handleCrew is Crew's root page: the conversation /talk opens without
// ?with=, with the crew's rows as its JSON.
func (s *Server) handleCrew(w http.ResponseWriter, r *http.Request) { s.conversation(w, r, true) }
