package store_test

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/storetest"
)

// Who works a stage changes freely from the yardmaster's pane until a bead
// would pass a stop of people, or reach a script, another yard or an agent that
// never asks where none worked: that is refused, with the routes and groups as
// they were, and the operator makes the same change.
func TestWhoMayLoosenAStage(t *testing.T) {
	t.Parallel()
	web, second, hot, issue, hal, urgent := "web", "yard", "hot", "issue", "hal", 0
	manual := func(name string, members ...string) store.Group {
		return store.Group{Name: name, Runner: "manual", Members: members}
	}
	agents := func(name string, args ...string) store.Group {
		return store.Group{Name: name, Runner: "herdr", Config: map[string]any{"kind": "claude", "args": args}}
	}
	outside := manual("customers", "jo")
	outside.Config = map[string]any{"outside": true}
	groups := []store.Group{manual("decisions", "jo", "yardmaster"), manual("desk", "jo"), manual("anyone"), manual("strangers", "jo", "hal"), outside,
		agents("askers", "--permission-mode", "auto"), agents("spare", "--permission-mode", "auto"),
		agents("loose", "--dangerously-skip-permissions"), agents("looser", "--dangerously-skip-permissions"),
		{Name: "land", Runner: "exec", Config: map[string]any{"cmd": "true"}}, {Name: "yard-crew", Runner: "herdr"},
		{Name: "exchange", Runner: store.PeerRunner, Config: map[string]any{"peer": "north"}}}

	type yard struct {
		*store.Store
		routes []*store.Route // those the case has standing, in its order
	}
	type change func(ctx context.Context, y yard, actor string) error
	add := func(r store.Route) change {
		return func(ctx context.Context, y yard, actor string) error {
			_, err := y.AddRoute(ctx, r, actor)
			return err
		}
	}
	set := func(e store.RouteEdit) change {
		return func(ctx context.Context, y yard, actor string) error {
			_, err := y.SetRoute(ctx, y.routes[0].ID, e, actor)
			return err
		}
	}
	to := func(name string) change { return set(store.RouteEdit{Group: &store.RouteGroup{Name: name}}) }
	remove := func(ctx context.Context, y yard, actor string) error {
		return y.DeleteRoute(ctx, y.routes[0].ID, actor)
	}
	removeGroup := func(ctx context.Context, y yard, actor string) error {
		_, err := y.DeleteGroup(ctx, "decisions", actor)
		return err
	}
	group := func(e store.GroupEdit) change {
		return func(ctx context.Context, y yard, actor string) error {
			_, err := y.SetGroup(ctx, "decisions", e, actor)
			return err
		}
	}
	put := func(g store.Group) change {
		return func(ctx context.Context, y yard, actor string) error { return y.PutGroup(ctx, g, actor) }
	}
	triage := []store.Route{{Stage: "triage", Group: "decisions"}}
	review := []store.Route{{Stage: "review", Group: "askers"}}
	own := []store.Route{{Stage: "approved", Depot: &web, Group: "decisions"}, {Stage: "approved", Group: "land"}}
	note, name, ten := "why", "the desk", 10

	for _, c := range []struct {
		name     string
		standing []store.Route
		change   change
		// refused is what the yardmaster may not do, "" where it may.
		refused string
	}{
		{"people to agents", triage, to("askers"), "send stage triage of depot web from the people of decisions to the agents of askers"},
		{"people to a script", triage, to("land"), "send stage triage of depot web from the people of decisions to the script of land"},
		{"people to another yard", triage, to("exchange"), "send stage triage of depot web from the people of decisions to the other yard of exchange"},
		{"people to nobody", triage, remove, "send stage triage of depot web from the people of decisions to nobody"},
		{"people to a group with no members", triage, to("anyone"), "send stage triage of depot web from the people of decisions to the people of anyone"},
		{"people to one who was no member", triage, to("strangers"), "to the people of strangers"},
		{"people to a group no one here watches", triage, to("customers"), "to the people of customers"},
		{"agents that ask to agents that do not", review, to("loose"), "send stage review of depot web from the agents of askers to the agents of loose, which run without asking"},
		{"a fallback to agents that do not ask", review, set(store.RouteEdit{Else: &[]store.RouteGroup{{Name: "loose"}}}), "to the agents of loose, which run without asking"},
		{"agents to a script", review, to("land"), "from the agents of askers to the script of land"},
		{"its agents made another yard", []store.Route{{Stage: "review", Group: "yard-crew"}}, put(store.Group{Name: "yard-crew", Runner: store.PeerRunner, Config: map[string]any{"peer": "north"}}), "change peer on group yard-crew"},
		{"another yard for the one there", []store.Route{{Stage: "review", Group: "exchange"}}, put(store.Group{Name: "exchange", Runner: store.PeerRunner, Config: map[string]any{"peer": "south"}}), "change peer on group exchange"},
		{"a first route to a script", nil, add(store.Route{Stage: "ship", Group: "land"}), "send stage ship of depot web from nobody to the script of land"},
		{"an own route removed that uncovers a script", own, remove, "send stage approved of depot web from the people of decisions to the script of land"},
		{"its group removed", own, removeGroup, "send stage approved of depot web from the people of decisions to the script of land"},
		{"a route for a label", triage, add(store.Route{Stage: "triage", Label: &hot, Group: "askers"}), "from the people of decisions to the agents of askers"},
		{"a route for the most urgent", triage, add(store.Route{Stage: "triage", BeadPriority: &urgent, Group: "askers"}), "from the people of decisions to the agents of askers"},
		{"a route for one originator", triage, add(store.Route{Stage: "triage", Originator: &hal, Group: "askers"}), "from the people of decisions to the agents of askers"},
		{"a route that meets the people's in one bead alone",
			[]store.Route{{Stage: "triage", Type: &issue, Group: "decisions"}, {Stage: "triage", Group: "askers"}},
			add(store.Route{Stage: "triage", Label: &hot, Group: "spare"}), "from the people of decisions to the agents of spare"},
		{"a route for beads of no depot", []store.Route{{Stage: "triage", Group: "decisions"}, {Stage: "triage", Depot: &web, Group: "askers"}, {Stage: "triage", Depot: &second, Group: "askers"}},
			to("askers"), "send stage triage of depot (none) from the people of decisions to the agents of askers"},
		{"a group that has a yard default serve", []store.Route{{Stage: "triage", Group: "decisions"}, {Stage: "triage", Label: &hot, Group: "{depot}-crew"}},
			put(store.Group{Name: "web-crew", Runner: "herdr"}), "from the people of decisions to the agents of web-crew"},
		{"outside", nil, group(store.GroupEdit{Set: map[string]any{"outside": true}}), "change outside on group decisions"},
		{"queue", nil, group(store.GroupEdit{Set: map[string]any{"queue": true}}), "change queue on group decisions"},
		{"members", nil, group(store.GroupEdit{Members: &[]string{}}), "change members on group decisions"},
		{"a runner from manual", nil, put(store.Group{Name: "decisions", Runner: "herdr"}), "change runner on group decisions"},
		{"a runner to manual", nil, put(manual("yard-crew")), "change runner on group yard-crew"},

		{"a condition", review, set(store.RouteEdit{Group: &store.RouteGroup{Name: "askers", When: "Weekly<80"}}), ""},
		{"a note and a name", triage, set(store.RouteEdit{Note: &note, Name: &name}), ""},
		{"a fallback to agents that ask too", review, set(store.RouteEdit{Else: &[]store.RouteGroup{{Name: "spare"}}}), ""},
		{"a first route to people", nil, add(triage[0]), ""},
		{"a first route to agents that ask", nil, add(review[0]), ""},
		{"agents to people", review, to("anyone"), ""},
		{"people to fewer of them", triage, to("desk"), ""},
		{"agents to other agents", review, to("spare"), ""},
		{"a route of agents removed", review, remove, ""},
		{"a label to agents that do not ask, where some work", []store.Route{{Stage: "new", Group: "looser"}}, add(store.Route{Stage: "new", Label: &hot, Group: "loose"}), ""},
		{"a label to the script that works the stage", []store.Route{{Stage: "land", Group: "land"}}, add(store.Route{Stage: "land", Label: &hot, Group: "land"}), ""},
		{"a new group of people outside", nil, put(store.Group{Name: "guests", Runner: "manual", Config: map[string]any{"outside": true, "queue": true}}), ""},
		{"agents for another yard", []store.Route{{Stage: "review", Group: "exchange"}}, put(store.Group{Name: "exchange", Runner: "herdr"}), ""},
		{"a limit", nil, group(store.GroupEdit{Limit: &ten}), ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			_, own := storetest.NewOwned(t)
			y := yard{Store: own}
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			must(y.SetSetting(ctx, store.OperatorSetting, "jo", "jo"))
			_, err := y.AddUser(ctx, "hal", "jo")
			must(err)
			_, err = y.PutCrew(ctx, store.CrewMember{Name: "yardmaster", Runner: "herdr"}, "jo")
			must(err)
			for _, peer := range []string{"north", "south"} {
				_, err = y.AddPeer(ctx, store.Peer{Name: peer, Key: peerKey(t), URL: "https://" + peer + ".example"}, "jo")
				must(err)
				_, err = y.AllowPeer(ctx, peer, store.PeerAllow{Send: []string{store.PeerBead}}, "jo")
				must(err)
			}
			for _, depot := range []string{"web", "yard"} {
				must(y.PutDepot(ctx, store.Depot{Name: depot, Base: "origin/main"}, "jo"))
			}
			for _, g := range groups {
				must(y.PutGroup(ctx, g, "jo"))
			}
			for _, r := range c.standing {
				any := store.OriginatorAny
				r.Originator = &any
				saved, err := y.AddRoute(ctx, r, "jo")
				must(err)
				y.routes = append(y.routes, saved)
			}
			stands := func() (rs []store.Route, gs []store.Group) {
				t.Helper()
				rs, err := y.Routes(ctx)
				must(err)
				gs, err = y.Groups(ctx)
				must(err)
				return rs, gs
			}
			routes, groups := stands()

			// The pane says who calls, whatever name the call gives.
			err = c.change(crewPane(t, y, ctx, "yardmaster"), y, "jo")
			if c.refused == "" {
				must(err)
				return
			}
			if err == nil || !strings.Contains(err.Error(), "only the operator (jo) may ") || !strings.Contains(err.Error(), c.refused+"; this is yardmaster") {
				t.Fatalf("from the yardmaster's pane = %v, want it refused saying %q", err, c.refused)
			}
			if ask, ok := store.IsOperatorOnly(err); !ok || ask != store.Alone {
				t.Errorf("the refusal's mark = %v, %v; want the operator's alone", ask, ok)
			}
			if strings.HasPrefix(c.refused, "send") && !strings.HasSuffix(err.Error(), ": file it as a general card (G:)") {
				t.Errorf("the refusal does not end with how to go on: %v", err)
			}
			if rs, gs := stands(); !reflect.DeepEqual(rs, routes) || !reflect.DeepEqual(gs, groups) {
				t.Errorf("the refused change left routes %+v and groups %+v, want them as they were", rs, gs)
			}
			must(c.change(ctx, y, "jo"))
		})
	}
}
