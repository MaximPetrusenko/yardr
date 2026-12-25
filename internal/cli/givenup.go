package cli

import (
	"context"
	"fmt"
	"io"

	"yardr.dev/yardr/internal/store"
)

// A crew member the daemon gave up on (store.MaxStartFails) is started again
// by yardr crew start alone, and, for the yardmaster, where a person asks for
// the yard to be started (retryGivenUp). yardr up only names one (givenUp).

// retryGivenUp does what yardr crew start does for a yardmaster the daemon
// gave up on, since the person has just asked for the yard to be started; a
// stopped (disabled) one stays so. One that cannot be tried again is still
// given up on, and the wait says so.
func (a *app) retryGivenUp(ctx context.Context, st store.API, yardmaster string, warn io.Writer) {
	r, err := st.GetCrew(ctx, yardmaster)
	if err != nil || !r.Enabled || r.State != "failed" {
		return
	}
	if err := st.SetCrewEnabled(ctx, yardmaster, true, "", a.who()); err != nil {
		fmt.Fprintf(warn, "yardr: %s was not tried again: %v\n", yardmaster, err)
	}
}

// givenUp are the crew members the daemon gave up on that are enabled. A crew
// that cannot be read names none: the parts' lines say what is wrong.
func givenUp(ctx context.Context, st store.API) []string {
	crew, err := st.Crew(ctx)
	if err != nil {
		return nil
	}
	var names []string
	for _, r := range crew {
		if r.Enabled && r.State == "failed" {
			names = append(names, r.Name)
		}
	}
	return names
}
