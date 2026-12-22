package cli

import (
	"strings"
	"testing"

	"yardr.dev/yardr/internal/store"
)

func TestRouteNowPlainAndFull(t *testing.T) {
	t.Parallel()
	groups := map[string]store.Group{
		"builders": {Name: "builders", Runner: "herdr", Limit: 8},
	}
	routes := []store.Route{{ID: "r1", Stage: "new", Group: "builders"}}
	b := store.Bead{ID: "b1", Stage: "new", Type: "task"}

	got := routeNow(b, nil, routes, groups, "claude", "me", map[string]int{"builders": 1}, "")
	want := []string{"goes to builders by route r1"}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("plain routeNow = %#v, want %#v", got, want)
	}

	got = routeNow(b, nil, routes, groups, "claude", "me", map[string]int{"builders": 8}, "")
	want = []string{"goes to builders by route r1", "waits: hard. builders has 8 of 8 running"}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("full routeNow = %#v, want %#v", got, want)
	}

	// A group at its limit and a group paused hold the bead hard alike.
	groups["builders"] = store.Group{Name: "builders", Runner: "herdr", Limit: 0}
	got = routeNow(b, nil, routes, groups, "claude", "me", map[string]int{}, "")
	want = []string{"goes to builders by route r1", "waits: hard. builders paused"}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("paused routeNow = %#v, want %#v", got, want)
	}
	got = routeNow(b, nil, routes, groups, "claude", "me", nil, "new is full")
	if len(got) != 2 || got[1] != "waits: stage. new is full" {
		t.Fatalf("stage wait should replace the pause: %q", got)
	}
}

func TestRouteNowLabelLossAndChain(t *testing.T) {
	t.Parallel()
	depot := "footplate"
	neon := "neon"
	eyes := "eyes"
	groups := map[string]store.Group{
		"a": {Name: "a", Runner: "herdr", Limit: 8},
		"b": {Name: "b", Runner: "herdr", Limit: 8},
	}
	routes := []store.Route{
		{ID: "winner", Stage: "new", Depot: &depot, Label: &eyes, AndLabels: []string{"claude"}, Group: "a"},
		{ID: "loser", Stage: "new", Label: &neon, Group: "b"},
	}
	b := store.Bead{ID: "b1", Stage: "new", Type: "task", Depot: &depot, Labels: []string{"neon", "eyes", "claude"}}

	got := routeNow(b, nil, routes, groups, "claude", "me", map[string]int{}, "")
	found := false
	for _, line := range got {
		if strings.Contains(line, "label neon asks for route loser (b), but route winner wins: below 1: asked for by name") {
			found = true
		}
	}
	if !found {
		t.Fatalf("routeNow label loss = %#v", got)
	}

	bridge := "bridge"
	task := "task"
	any := store.OriginatorAny
	rankedRoutes := []store.Route{
		routes[0],
		{ID: "middle", Stage: "new", Depot: &depot, Type: &task, Label: &bridge, Group: "b"},
		{ID: "third", Stage: "new", Label: &neon, Originator: &any, Group: "c"},
	}
	rankedBead := store.Bead{ID: "b3", Stage: "new", Type: task, Depot: &depot,
		Labels: []string{"neon", "eyes", "claude", "bridge"}}
	got = routeNow(rankedBead, nil, rankedRoutes, groups, "claude", "me", map[string]int{}, "")
	found = false
	for _, line := range got {
		if strings.Contains(line, "label neon asks for route third (c), but route winner wins: below 1: asked for by name") {
			found = true
		}
	}
	if !found {
		t.Fatalf("routeNow label loss with an intervening match = %#v", got)
	}

	chain := []store.Route{{ID: "chain", Stage: "new", Group: "a", When: "Weekly<80",
		Else: []store.RouteGroup{{Name: "b"}}}}
	got = routeNow(store.Bead{ID: "b2", Stage: "new", Type: "task"}, nil, chain, groups, "claude", "me", map[string]int{}, "")
	want := "goes to the first of a, b whose condition holds at the claim, by route chain"
	if len(got) != 1 || got[0] != want {
		t.Fatalf("chain routeNow = %#v, want %q", got, want)
	}
	got = routeNow(b, nil, chain, groups, "claude", "me", nil, "new is full")
	if len(got) != 2 || got[0] != want || got[1] != "waits: stage. new is full" {
		t.Fatalf("stage wait before group choice: %q", got)
	}
}

func TestRouteNowManualGroup(t *testing.T) {
	t.Parallel()
	groups := map[string]store.Group{"people": {Name: "people", Runner: "manual", Limit: 8}}
	routes := []store.Route{{ID: "people-route", Stage: "backlog", Group: "people"}}
	b := store.Bead{ID: "b1", Stage: "backlog", Type: "task"}
	if got := routeNow(b, nil, routes, groups, "claude", "me", nil, "backlog is full"); got != nil {
		t.Fatalf("manual routeNow = %#v, want nil", got)
	}
}
