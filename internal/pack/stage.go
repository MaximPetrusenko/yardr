package pack

import (
	"fmt"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"yardr.dev/yardr/internal/store"
)

// stageKeysAPI is the pack API that brought a stage's max, pace and for.
const stageKeysAPI = 19

// stage reads one stage of a flow whose stages are named stages: its group,
// which is its role, its moves and its file, and from API 19 (api is the
// line's) its max, pace and for. A stage that closes the bead takes none of
// them but end.
func (r *reader) stage(e entry, stages []string, groups []Group, api int) Stage {
	s := Stage{Name: e.key}
	target := func(n *yaml.Node, key, to string) bool {
		if !slices.Contains(stages, to) {
			r.errf(n, key, "no stage %s in this flow (stages: %s)", to, strings.Join(stages, ", "))
			return false
		}
		return true
	}
	var exits []string
	badEnd := false
	for _, k := range r.entries(e.v, e.path, "group", "file", "outcomes", "manual", "end", "max", "pace", "for") {
		if (k.key == "max" || k.key == "pace" || k.key == "for") && api < stageKeysAPI {
			r.errf(k.k, k.path, "%s requires api: %d or higher (this line says api: %d; docs/pack-api.md)", k.key, stageKeysAPI, api)
		}
		switch k.key {
		case "max":
			exits = append(exits, k.key)
			s.Max, _ = r.count(k.v, k.path, "beads")
		case "pace":
			exits = append(exits, k.key)
			s.Pace = r.pace(k.v, k.path)
		case "for":
			exits = append(exits, k.key)
			s.For = r.forEntries(k, groups)
		case "file":
			// Nobody works a bead in a stage that closes it, so nobody would
			// be shown the file: it is refused with the ways out.
			exits = append(exits, k.key)
			s.File = r.stageFile(k.v, k.path)
		case "group":
			exits = append(exits, k.key)
			g, ok := r.str(k.v, k.path)
			if !ok {
				continue
			}
			if !slices.ContainsFunc(groups, func(have Group) bool { return have.Name == g }) {
				r.errf(k.v, k.path, "no group %s is declared under groups", g)
				continue
			}
			s.Group = g
		case "outcomes":
			exits = append(exits, k.key)
			for _, o := range r.entries(k.v, k.path) {
				if out, ok := r.outcome(o, target); ok {
					s.Outcomes = append(s.Outcomes, out)
				}
			}
		case "manual":
			exits = append(exits, k.key)
			for _, to := range r.strs(k.v, k.path) {
				if target(k.v, k.path, to) {
					s.Manual = append(s.Manual, to)
				}
			}
		case "end":
			// As for people: a bad value is one error, not also a flow
			// without an end.
			var ok bool
			if s.End, ok = r.boolean(k.v, k.path); !ok {
				s.End, badEnd = true, true
			}
		}
	}
	if s.End && !badEnd && len(exits) > 0 {
		r.errf(e.k, e.path, "a stage with end: true closes the bead on entry, so it has no %s", strings.Join(exits, ", "))
	}
	return s
}

// outcome reads one outcome of a stage: the stage it leads to, or a mapping
// that also limits the rounds back to it (`changes: { to: new, max: 3, then:
// decide }`), after which the outcome sends the bead to then instead. The
// limit's rules are the store's (Outcome.checkLimit), said in the pack's keys
// and with their lines: the plan is made from the flow as the pack states it
// and the store sees it only when the plan is applied, which would refuse a
// half-given limit without a file or a line. then is a stage of the flow as
// to is and nothing more asked of it; it may be one that closes the bead. An
// outcome with a mistake is left out, as one that leads nowhere is.
func (r *reader) outcome(e entry, target func(n *yaml.Node, key, to string) bool) (store.Outcome, bool) {
	o := store.Outcome{Name: e.key}
	if e.v.Kind != yaml.MappingNode {
		to, ok := r.str(e.v, e.path)
		o.To = to
		return o, ok && target(e.v, e.path, to)
	}
	keys := map[string]entry{}
	for _, k := range r.entries(e.v, e.path, "to", "max", "then") {
		keys[k.key] = k
	}
	to, hasTo := keys["to"]
	toOK := hasTo
	if !hasTo {
		r.errf(e.k, join(e.path, "to"), "missing: an outcome written as a mapping says the stage it leads to")
	} else if o.To, toOK = r.str(to.v, to.path); toOK {
		toOK = target(to.v, to.path, o.To)
	}
	rounds, hasMax := keys["max"]
	maxOK := true
	if hasMax {
		if o.Max, maxOK = r.count(rounds.v, rounds.path, "rounds"); maxOK && e.key == store.DefaultOutcome {
			r.errf(rounds.v, rounds.path, "%[1]s takes no limit: the estimate of when a bead arrives follows %[1]s on and counts no rounds, so limit an outcome that sends a bead back, as changes does", e.key)
			maxOK = false
		}
	}
	then, hasThen := keys["then"]
	thenOK := true
	if hasThen {
		if o.Then, thenOK = r.str(then.v, then.path); thenOK {
			thenOK = target(then.v, then.path, o.Then)
		}
		if thenOK && toOK && o.Then == o.To {
			r.errf(then.v, then.path, "then is the stage the outcome already leads to: a limit sends the bead somewhere else")
			thenOK = false
		}
	}
	pairOK := true
	switch {
	case hasMax && !hasThen:
		r.errf(rounds.v, rounds.path, "max needs a then: the stage the bead goes to once the rounds are used")
		pairOK = false
	case hasThen && !hasMax:
		r.errf(then.v, then.path, "then needs a max: how many rounds the outcome allows before it sends the bead there")
		pairOK = false
	}
	return o, toOK && maxOK && thenOK && pairOK
}

// pace reads a stage's or a for entry's pace: off, the one value, which
// waives the seat's comparisons for those beads (store.PaceOff). It is taken
// bare, as the line writes it, though str refuses a word YAML 1.1 reads as
// a boolean: here there is no other value it could be mistaken for.
func (r *reader) pace(n *yaml.Node, key string) string {
	if n.Kind == yaml.ScalarNode && n.Value == store.PaceOff {
		return store.PaceOff
	}
	if _, ok := r.str(n, key); ok {
		r.errf(n, key, "want %s, the one value: it waives the seat's comparisons for the stage's beads; leave pace out to keep them", store.PaceOff)
	}
	return ""
}

// forEntries reads a stage's exceptions for a kind of work, in the order
// written, the first that matches a bead deciding: each says when it holds,
// in the words of a hook's says lines (store.ParseWhere), and asks for a
// group declared under groups, or waives pace, or both. An entry with a
// mistake is left out.
func (r *reader) forEntries(k entry, groups []Group) []store.ForEntry {
	if k.v.Kind != yaml.SequenceNode {
		r.errf(k.v, k.path, "want a list of entries ({ when: \"label=eyes\", group: strong-builders }), got %s", describe(k.v))
		return nil
	}
	var out []store.ForEntry
	for i, n := range k.v.Content {
		path := fmt.Sprintf("%s[%d]", k.path, i)
		var fe store.ForEntry
		// An entry with a mistake has said it once: no second error for
		// what the mistake left out of it.
		before := len(r.errs)
		for _, l := range r.entries(n, path, "when", "group", "pace") {
			switch l.key {
			case "when":
				if text, ok := r.str(l.v, l.path); ok {
					if _, err := store.ParseWhere(text); err != nil {
						r.errf(l.v, l.path, "%v", err)
					}
					fe.When = text
				}
			case "group":
				if g, ok := r.str(l.v, l.path); ok && !slices.ContainsFunc(groups, func(have Group) bool { return have.Name == g }) {
					r.errf(l.v, l.path, "no group %s is declared under groups", g)
				} else {
					fe.Role = g
				}
			case "pace":
				fe.Pace = r.pace(l.v, l.path)
			}
		}
		if n.Kind != yaml.MappingNode || len(r.errs) > before {
			continue
		}
		if fe.When == "" {
			r.errf(n, join(path, "when"), "missing: the beads the entry is for, as key=value words (label=eyes)")
			continue
		}
		if fe.Role == "" && fe.Pace == "" {
			r.errf(n, path, "says nothing: give it a group, or pace: off")
			continue
		}
		out = append(out, fe)
	}
	return out
}
