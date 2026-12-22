package cli

import (
	"fmt"
	"strings"

	"yardr.dev/yardr/internal/agents"
	"yardr.dev/yardr/internal/store"
)

// routeNow says where a bead's route, or its role's seat, would send it now.
// It reads only the yard's routes, flows, groups and live session counts. A
// hypothetical move has no stage reason because the bead has yet to enter
// that stage.
func routeNow(b store.Bead, seats *store.Seating, rs []store.Route, groups map[string]store.Group, def, operator string, active map[string]int, stageReason string) []string {
	r, path := seats.Route(rs, b, operator, groups)
	var lines []string
	switch {
	case path == nil:
		return routesNow(b, rs, groups, def, operator, active, stageReason)
	case path.ByRoute:
		lines = append([]string{store.NoSeats}, routesNow(b, rs, groups, def, operator, active, stageReason)...)
	case r == nil:
		lines = []string{"waits: no one works it. " + path.Unseated()}
	default:
		lines = goesNow(unpaused(*r, groups), path.Explain(r.Word()), groups, def, active, stageReason, nil)
		if stageReason == "" && len(lines) > 0 && allPaused(*r, groups) {
			lines[len(lines)-1] = "waits: hard. every group of " + r.Word() + " is paused"
		}
	}
	// A line may choose a different seat for this harness in each depot.
	// Only the winning for entry accounts for a label without its own seat.
	if path.Builder {
		entry := strings.Fields(path.For)
		for _, label := range b.Labels {
			if h, ok := agents.Lookup(label); ok && h.Kind == label && !store.HasSeat(rs, label) && !slicesContains(entry, "label="+label) {
				lines = append(lines, "label "+label+" names no seat")
			}
		}
	}
	return lines
}

// routesNow is routeNow by the yard's routes alone.
func routesNow(b store.Bead, rs []store.Route, groups map[string]store.Group, def, operator string, active map[string]int, stageReason string) []string {
	effective := store.EffectiveRoutes(rs, b.Depot, operator, groups)
	store.SortRoutes(effective)

	var matches []*store.Route
	for i := range effective {
		if effective[i].Matches(b, operator) {
			r := effective[i]
			matches = append(matches, &r)
		}
	}
	if len(matches) == 0 {
		return nil
	}
	winner := matches[0]
	by := "route " + routeWord(*winner)
	if match := routeMatch(*winner); match != "" {
		by += " (" + match + ")"
	}
	return goesNow(*winner, by, groups, def, active, stageReason, routeNowLabels(b, matches, winner))
}

// goesNow is the group winner would send a bead to now and what holds it
// there, by saying what sends it, then labels, what a route by name says of
// the bead's labels. A seat can also send the bead to a peer yard.
func goesNow(winner store.Route, by string, groups map[string]store.Group, def string, active map[string]int, stageReason string, labels []string) []string {
	var wait []string
	if stageReason != "" && groups[winner.Worker()].Runner != "manual" {
		wait = []string{(&groupWait{StageReason: stageReason}).line()}
	}
	seat := winner.Role != "" && winner.ID != ""
	group := readOnlyChoice(winner)
	if group == "" {
		agent := false
		names := make([]string, 0, len(winner.Groups()))
		for _, g := range winner.Groups() {
			if g.Name == store.RouteWait {
				continue
			}
			names = append(names, g.Name)
			if groups[g.Name].StartsAgents(def) {
				agent = true
			}
		}
		if !seat && !agent {
			return wait
		}
		line := fmt.Sprintf("goes to the first of %s whose condition holds at the claim, by %s",
			strings.Join(names, ", "), by)
		return append(append([]string{line}, wait...), labels...)
	}
	g, ok := groups[group]
	if !ok || !seat && !g.StartsAgents(def) {
		return wait
	}

	lines := append([]string{fmt.Sprintf("goes to %s by %s", group, by)}, wait...)
	if len(wait) == 0 && active[group] >= g.Limit {
		// A group's limit or pause holds the bead hard, whatever the route.
		if g.Limit == 0 {
			lines = append(lines, fmt.Sprintf("waits: hard. %s paused", group))
		} else {
			lines = append(lines, fmt.Sprintf("waits: hard. %s has %d of %d running", group, active[group], g.Limit))
		}
	}
	return append(lines, labels...)
}

func routeWord(r store.Route) string {
	if r.Name != "" {
		return r.Name
	}
	return r.ID
}

func routeNowLabels(b store.Bead, matches []*store.Route, winner *store.Route) []string {
	var labels []string
	for i := 1; i < len(matches) && len(labels) < 2; i++ {
		loser := matches[i]
		if len(loser.Labels()) == 0 {
			continue
		}
		for _, label := range loser.Labels() {
			if !slicesContains(b.Labels, label) || slicesContains(winner.Labels(), label) {
				continue
			}
			group := readOnlyChoice(*loser)
			if group == "" {
				group = loser.Worker()
			}
			leg := &routeExplainLeg{Leg: store.RankLeg(*winner, *loser)}
			labels = append(labels, fmt.Sprintf("label %s asks for route %s (%s), but route %s wins: %s",
				label, routeWord(*loser), group, routeWord(*winner),
				explainLegText(1, leg)))
			if len(labels) == 2 {
				break
			}
		}
	}
	more := lostLabelCount(b, matches, winner) - len(labels)
	if more > 0 {
		labels = append(labels, fmt.Sprintf("and %d more: yardr route explain %s", more, b.ID))
	}
	return labels
}

func lostLabelCount(b store.Bead, matches []*store.Route, winner *store.Route) int {
	n := 0
	for i := 1; i < len(matches); i++ {
		for _, label := range matches[i].Labels() {
			if slicesContains(b.Labels, label) && !slicesContains(winner.Labels(), label) {
				n++
			}
		}
	}
	return n
}

func slicesContains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func routePredictionsForShow(b *store.Bead, next *store.NextStages, y *waitView) []string {
	if y == nil || next == nil {
		return nil
	}
	winner := y.seats.Match(y.routes, *b, y.operator, y.groups)
	if winner == nil {
		return nil
	}
	group := readOnlyChoice(*winner)
	g, ok := y.groups[group]
	if ok && g.Runner == "manual" {
		// A person's stage has no route-now line itself.
	} else {
		return nil
	}

	var out []string
	for _, stage := range next.Stages {
		copy := *b
		copy.Stage = stage
		lines := routeNow(copy, y.seats, y.routes, y.groups, y.def, y.operator, y.active, "")
		if len(lines) == 0 {
			continue
		}
		out = append(out, "if sent to "+stage+" now:")
		for _, line := range lines {
			out = append(out, "  "+line)
		}
	}
	return out
}
