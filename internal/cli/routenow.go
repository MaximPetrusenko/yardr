package cli

import (
	"fmt"
	"strings"

	"yardr.dev/yardr/internal/store"
)

// routeNow says where a bead's route would send it now. A hypothetical
// move has no stage reason because the bead has yet to enter that stage.
func routeNow(b store.Bead, rs []store.Route, groups map[string]store.Group, def, operator string, active map[string]int, stageReason string) []string {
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
	var wait []string
	if stageReason != "" && groups[winner.Worker()].Runner != "manual" {
		wait = []string{(&groupWait{StageReason: stageReason}).line()}
	}
	group := readOnlyChoice(*winner)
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
		if !agent {
			return wait
		}
		match := routeMatch(*winner)
		line := fmt.Sprintf("goes to the first of %s whose condition holds at the claim, by route %s",
			strings.Join(names, ", "), routeWord(*winner))
		if match != "" {
			line += " (" + match + ")"
		}
		lines := append([]string{line}, wait...)
		lines = append(lines, routeNowLabels(b, matches, winner)...)
		return lines
	}
	g, ok := groups[group]
	if !ok || !g.StartsAgents(def) {
		return wait
	}

	match := routeMatch(*winner)
	line := fmt.Sprintf("goes to %s by route %s", group, routeWord(*winner))
	if match != "" {
		line += " (" + match + ")"
	}
	lines := append([]string{line}, wait...)
	if len(wait) == 0 && active[group] >= g.Limit {
		// A group's limit or pause holds the bead hard, whatever the route.
		if g.Limit == 0 {
			lines = append(lines, fmt.Sprintf("waits: hard. %s paused", group))
		} else {
			lines = append(lines, fmt.Sprintf("waits: hard. %s has %d of %d running", group, active[group], g.Limit))
		}
	}
	lines = append(lines, routeNowLabels(b, matches, winner)...)
	return lines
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
	winner := store.MatchRoute(y.routes, *b, y.operator, y.groups)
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
		lines := routeNow(copy, y.routes, y.groups, y.def, y.operator, y.active, "")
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
