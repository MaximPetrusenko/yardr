package cli

import (
	"context"
	"fmt"

	"github.com/spf13/cobra"

	"yardr.dev/yardr/internal/store"
)

// startBlocked is the reason the daemon does not start the session for user
// ("" for the line session), "" when nothing blocks it: a crew_blocked that
// no start, failed start, giving up or stop has followed, on an enabled
// member whose session is not live. The daemon logs a block once, when it
// first finds it, so the journal is the only place it stands after that, and
// a prune keeps it there. A stop counts because the daemon also logs a block
// of a running session (one waiting in its pane), which says nothing once
// that session has ended.
func startBlocked(ctx context.Context, st store.API, r store.CrewMember, user string) string {
	if !r.Enabled || r.Session(user).Live() {
		return ""
	}
	block, err := latestOn(ctx, st, r.Journal, user, "crew_blocked", 0)
	if err != nil || block == nil {
		return ""
	}
	for _, kind := range store.CrewBlockEnds {
		if e, err := latestOn(ctx, st, r.Journal, user, kind, block.Seq); err != nil || e != nil {
			return ""
		}
	}
	reason, _ := block.Data["reason"].(string)
	return reason
}

// latestOn is the latest event of kind, under any of its spellings, on
// journal for user's session, nil when none is newer than after. It reads the
// kind's index newest first, a page that doubles until it reaches one, so the
// journal's other traffic and the other sessions' events cannot hide it, and
// what it costs is the kind's events since after, not the length of the log.
func latestOn(ctx context.Context, st store.API, journal, user, kind string, after uint64) (*store.Event, error) {
	var latest *store.Event
	for _, k := range store.KindSpellings(kind) {
	pages:
		for n := 64; ; n *= 2 {
			evs, err := st.EventsOfKind(ctx, k, n)
			if err != nil {
				return nil, err
			}
			for i := len(evs) - 1; i >= 0; i-- {
				e := evs[i]
				if e.Seq <= after || latest != nil && e.Seq <= latest.Seq {
					break pages
				}
				if who, _ := e.Data["user"].(string); e.Bead != nil && *e.Bead == journal && who == user {
					latest = &e
					break pages
				}
			}
			if len(evs) < n {
				break
			}
		}
	}
	return latest, nil
}

// blockedNote is startBlocked as crew list adds it to a state.
func blockedNote(ctx context.Context, st store.API, r store.CrewMember, user string) string {
	if why := startBlocked(ctx, st, r, user); why != "" {
		return " (blocked: " + why + ")"
	}
	return ""
}

// yardmasterWaits ends doctor's line for a yardmaster that is not running
// and has no failed start: what blocks its start, or that none is known.
func yardmasterWaits(blocked, yardr string) string {
	if blocked != "" {
		return ": the daemon does not start it: " + blocked
	}
	return fmt.Sprintf(", and no start has failed: the daemon may still be at it (%s crew list)", yardr)
}

// notStarting is r's session for user ("" for the line session) as doctor
// names it when it does not start, and whether it is one: its starts fail,
// else something blocks them.
func notStarting(ctx context.Context, st store.API, r store.CrewMember, user string) (failingCrew, bool) {
	cs := r.Session(user)
	f := failingCrew{Name: r.Name, For: user, State: or(cs.State, "stopped"), Failures: cs.Failures}
	if cs.State == "failed" || (r.Enabled && !cs.Live() && cs.Failures > 0) {
		f.Reason = lastSessionFailure(ctx, st, r, user)
		return f, true
	}
	f.Reason = startBlocked(ctx, st, r, user)
	return f, f.Reason != ""
}

// waits ends doctor's line for f. Only a failed start names crew start,
// which clears every session's streak, a conversation's with the line's: a
// block ends with what blocks it, and the next pass starts the session.
func (f failingCrew) waits(yardr string) string {
	if f.State != "failed" && f.Failures == 0 {
		return yardmasterWaits(f.Reason, yardr)
	}
	return fmt.Sprintf(": %s. Once that is fixed: %s crew start %s", failed(f.State, f.Failures, f.Reason), yardr, f.Name)
}

// sayBlocked has crew start say, after its write, what still blocks the
// line session's start; --json keeps the one object the command writes.
func (a *app) sayBlocked(cmd *cobra.Command) *cobra.Command {
	run := cmd.RunE
	cmd.RunE = func(c *cobra.Command, args []string) error {
		if err := run(c, args); err != nil || a.json {
			return err
		}
		st, err := a.store(c.Context())
		if err != nil {
			return err
		}
		if r, err := st.GetCrew(c.Context(), args[0]); err == nil {
			if why := startBlocked(c.Context(), st, *r, ""); why != "" {
				fmt.Fprintf(c.OutOrStdout(), "  blocked: %s\n", why)
			}
		}
		return nil
	}
	return cmd
}
