package agents

import (
	"fmt"
	"maps"
	"regexp"
	"slices"

	"yardr.dev/yardr/internal/store"
)

// checkAction holds h's action to what the herdr runner's reader goes by: a
// session file to read, the paths of a call in it, words for each tool the file
// names and patterns that compile. Here and not in the store, which reads no
// word of it.
func checkAction(h store.Harness) error {
	a := h.Action
	if a == nil {
		return nil
	}
	switch {
	case h.Model == nil:
		return fmt.Errorf("action: without a model source there is no session file to read it from")
	case len(a.Types) == 0 || slices.Contains(a.Types, ""):
		return fmt.Errorf("action: types: name the type of each line that holds a call")
	case a.Calls == "" || a.Name == "" || a.Input == "" || a.At == "":
		return fmt.Errorf("action: calls, name, input and at are needed")
	case len(a.Tools) == 0:
		return fmt.Errorf("action: tools: no tool is named, and every call would read the same")
	}
	// In the order of their names, so that a file with two faults is told of the
	// same one each time.
	for _, name := range slices.Sorted(maps.Keys(a.Tools)) {
		if err := checkActionTool(a.Tools[name]); err != nil {
			return fmt.Errorf("action: tools: %s: %w", name, err)
		}
	}
	return nil
}

// checkActionTool holds one tool of an action, and each pattern of its match,
// to saying something or passing the call over.
func checkActionTool(t store.ActionTool) error {
	if t.Pattern != "" {
		return fmt.Errorf("pattern is a key of an entry of match")
	}
	if err := checkActionWords(t); err != nil {
		return err
	}
	for i, m := range t.Match {
		if _, err := regexp.Compile(m.Pattern); err != nil || m.Pattern == "" {
			return fmt.Errorf("match %d: pattern %q does not compile: %v", i+1, m.Pattern, err)
		}
		if m.File != "" || len(m.Match) > 0 {
			return fmt.Errorf("match %d: a pattern names a file by its group \"file\" and holds no match", i+1)
		}
		if err := checkActionWords(m); err != nil {
			return fmt.Errorf("match %d: %w", i+1, err)
		}
	}
	return nil
}

// checkActionWords holds a tool, or a pattern, to words of its own: it says
// something or passes the call over, and not both.
func checkActionWords(t store.ActionTool) error {
	switch {
	case t.Skip && (t.Say != "" || t.File != "" || len(t.Match) > 0):
		return fmt.Errorf("skip passes the call over, and takes no say, file or match")
	case !t.Skip && t.Say == "":
		return fmt.Errorf("no words: give say, or skip")
	}
	return nil
}
