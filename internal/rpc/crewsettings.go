package rpc

import (
	"context"
	"fmt"
	"slices"

	"yardr.dev/yardr/internal/agents"
	"yardr.dev/yardr/internal/store"
)

// putCrewSettings is PutCrewSettings behind the one check the store cannot
// make, whose tests of a kind read the catalogue alone: a kind whose program is
// not on the yard's machine is refused before the store is asked, a plan of it
// too, since its session could not start. One that is only not signed in is let
// through, and the yard leads the sign-in at its login screen as for any session.
func putCrewSettings(st *store.Store) func(context.Context, string, map[string]any, []string, string, *store.CrewChange, string, bool) (*store.CrewChange, error) {
	return func(ctx context.Context, crew string, set map[string]any, unset []string, preset string, expect *store.CrewChange, actor string, weighed bool) (*store.CrewChange, error) {
		kind, _ := set["kind"].(string)
		if slices.Contains(unset, "kind") {
			kind = agents.DefaultKind
		}
		if h, ok := agents.Lookup(kind); ok && !providerInstalled(kind) {
			return nil, fmt.Errorf("%s is not installed on the yard's machine", h.Label)
		}
		return st.PutCrewSettings(ctx, crew, set, unset, preset, expect, actor, weighed)
	}
}
