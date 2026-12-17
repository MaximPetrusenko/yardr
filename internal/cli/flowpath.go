package cli

import (
	"fmt"
	"io"
	"slices"
	"strings"

	"yardr.dev/yardr/internal/store"
)

type flowException struct {
	Match  string
	Groups string
}

// flowLine returns the stages on a flow's normal path and the stages marked
// optional. It follows done outcomes, with the first later transition only
// for a stage that names no outcome.
func flowLine(f *store.Flow) ([]string, map[string]bool) {
	if f == nil || len(f.Stages) == 0 {
		return nil, nil
	}
	index := func(stage string) int {
		return slices.Index(f.Stages, stage)
	}
	var line []string
	seen := map[string]bool{}
	stage := f.Stages[0]
	for stage != "" && !seen[stage] {
		seen[stage] = true
		line = append(line, stage)
		if f.IsTerminal(stage) {
			break
		}
		next := ""
		outcomes := f.OutcomesFrom(stage)
		if len(outcomes) > 0 {
			for _, outcome := range outcomes {
				if outcome.Name == store.DefaultOutcome {
					next = outcome.To
					break
				}
			}
		} else {
			from := index(stage)
			for _, to := range f.Transitions[stage] {
				if index(to) > from {
					next = to
					break
				}
			}
			if next == "" {
				if from+1 < len(f.Stages) {
					next = f.Stages[from+1]
				}
			}
		}
		if next == "" {
			break
		}
		stage = next
	}

	marked := map[string]bool{}
	lineIndex := make(map[string]int, len(line))
	for i, stage := range line {
		lineIndex[stage] = i
	}
	for i := 1; i < len(line); i++ {
		prev := line[i-1]
		skip := false
		for _, to := range f.Transitions[prev] {
			if at, ok := lineIndex[to]; ok && at > i {
				skip = true
				break
			}
		}
		if !skip {
			for _, outcome := range f.OutcomesFrom(prev) {
				if at, ok := lineIndex[outcome.To]; ok && at > i {
					skip = true
					break
				}
			}
		}
		if skip {
			marked[line[i]] = true
		}
	}
	return line, marked
}

func flowStageExceptions(rd viewReads, depot, stage string, plain *store.Route) []flowException {
	routes := store.EffectiveRoutes(rd.rt.routes, &depot, rd.rt.operator, rd.rt.byName)
	store.SortRoutes(routes)
	var exceptions []flowException
	for _, route := range routes {
		if route.Stage != stage || (plain != nil && route.ID == plain.ID) {
			continue
		}
		match := routeMatch(route)
		if match == "" {
			match = "all beads"
		}
		groups := strings.Join(append([]string{route.Worker()}, route.Further()...), " else ")
		exceptions = append(exceptions, flowException{Match: match, Groups: groups})
	}
	return exceptions
}

func stagePathWho(s stageView) string {
	switch {
	case s.Human:
		members := strings.Join(s.Members, ", ")
		if members == "" {
			members = "anyone"
		}
		return members
	case s.Yard != "":
		return "yard " + s.Yard
	case s.exec:
		if s.Group == "" {
			break
		}
		return "script " + s.Group
	case s.Group != "":
		return strings.Join(append([]string{s.Group}, s.Else...), " else ")
	}
	return "no route: a person moves it"
}

// writeFlowPath writes the compact path view used by flow show --path.
func writeFlowPath(w io.Writer, v flowView, depot string) {
	heading := "flow " + v.Flow.Name
	if v.Type != "" {
		heading += " (type " + v.Type + ")"
	}
	fmt.Fprintln(w, heading)

	line, marked := flowLine(&v.Flow)
	if len(line) == 0 {
		return
	}
	width := 0
	for _, stage := range line {
		name := stage
		if marked[stage] {
			name += "?"
		}
		width = max(width, len(name))
	}
	names := make([]string, len(line))
	for i, stage := range line {
		name := stage
		if marked[stage] {
			name += "?"
		}
		names[i] = name
	}
	fmt.Fprintln(w, strings.Join(names, " > "))

	views := make(map[string]stageView, len(v.Stages))
	for _, stage := range v.Stages {
		views[stage.Stage] = stage
	}
	for _, stage := range line {
		s := views[stage]
		name := stage
		if marked[stage] {
			name += "?"
		}
		who := stagePathWho(s)
		exceptions := s.exceptions
		if len(exceptions) > 0 {
			parts := make([]string, 0, 4)
			for _, exception := range exceptions[:min(len(exceptions), 3)] {
				parts = append(parts, exception.Match+": "+exception.Groups)
			}
			if len(exceptions) > 3 {
				parts = append(parts, fmt.Sprintf("and %d more: yardr route list --depot %s", len(exceptions)-3, depot))
			}
			who += "; " + strings.Join(parts, "; ")
		}
		fmt.Fprintf(w, "  %-*s  %s\n", width, name, who)
	}
}
