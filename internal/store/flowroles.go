package store

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	bolt "go.etcd.io/bbolt"
)

// StageCap is the max of the stage of a bead no group owns: how many of its
// depot's beads the stage takes at once, what says so, and those claimed there.
type StageCap struct {
	Max     int      `json:"max"`
	From    string   `json:"from"`
	Holding []string `json:"holding,omitempty"`
}

// StageCaps answers by bead id for each such bead of a capped stage: the depot's
// own max (PackImport.Max) before the flow's, which is the yard's or its line's.
func (s *Store) StageCaps(ctx context.Context) (map[string]StageCap, error) {
	packs, err := s.Packs(ctx)
	if err != nil {
		return nil, err
	}
	lines, err := s.RepoLines(ctx)
	if err != nil {
		return nil, err
	}
	byDepot, out := linesOf(lines), map[string]StageCap{}
	return out, s.read(func(tx *bolt.Tx) error {
		rows, err := s.openBeads(tx)
		memo, claimed := flowMemo{}, map[[2]string][]string{}
		for _, r := range rows {
			if r.Group != nil {
				at := [2]string{depotOf(r), r.Stage}
				claimed[at] = append(claimed[at], r.ID)
			}
		}
		for _, r := range rows {
			f, _, ferr := memo.resolve(tx, r.Depot, r.Type, PinnedFlow(&r.Bead), byDepot[depotOf(r)])
			if r.Group != nil || ferr != nil || f == nil {
				continue // a flow that does not resolve is told where it is dispatched
			}
			c := StageCap{f.Roles[r.Stage].Max, "flow " + f.Name, claimed[[2]string{depotOf(r), r.Stage}]}
			if rec := flowPack(packs, depotOf(r), f.Name); rec != nil && rec.Max[r.Stage] > 0 {
				c.Max, c.From = rec.Max[r.Stage], "the depot's --max on line "+rec.Pack
			}
			if c.Max > 0 {
				out[r.ID] = c
			}
		}
		return err
	})
}

// PaceOff is the one value a Pace takes: the seat's comparisons are not read
// for those beads, its order is (design yardr-vzhx 3.4).
const PaceOff = "off"

// StageRole is what a line says of one stage of its flow beside the moves:
// the role that works it (the stage's group: in the line), how many of one
// depot's beads it takes at once (Max, 0 for no cap), whether it waits for
// pace, and the exceptions for a kind of work, the first whose When matches
// a bead deciding. A stored flow keeps the line's, the same for every depot
// that points at it; a depot's own are in its import record (PackImport's
// Max and Pace).
type StageRole struct {
	Role string     `json:"role,omitempty"`
	Max  int        `json:"max,omitempty"`
	Pace string     `json:"pace,omitempty"`
	For  []ForEntry `json:"for,omitempty"`
}

// ForEntry asks for a role, or waives pace, for the beads When matches, in
// the words of a hook's says lines (ParseWhere). Role "" keeps the stage's.
type ForEntry struct {
	When string `json:"when"`
	Role string `json:"role,omitempty"`
	Pace string `json:"pace,omitempty"`
}

// normalizeRoles checks each stage's record against the flow, once its
// stages are settled, and drops the records that say nothing, so a flow
// without roles keeps a nil map and reads as one stored before them.
func (f *Flow) normalizeRoles() error {
	for _, s := range slices.Sorted(maps.Keys(f.Roles)) { // for a stable error
		r := f.Roles[s]
		switch {
		case r.String() == "":
			delete(f.Roles, s)
		case strings.ContainsFunc(r.String(), func(c rune) bool { return !strconv.IsPrint(c) }): // flow show prints it to a terminal
			return fmt.Errorf("flow: stage %s: its role or a for entry holds a character that does not print, such as a terminal's escape", s)
		case !slices.Contains(f.Stages, s):
			return fmt.Errorf("flow: stage %s has a role but is no stage of the flow", s)
		case f.IsTerminal(s):
			return fmt.Errorf("flow: terminal stage %s takes no role: entering it closes the bead, so nobody works it", s)
		case r.Max < 0:
			return fmt.Errorf("flow: stage %s has max %d: a stage takes 1 bead at once or more, or leaves max out", s, r.Max)
		case checkPace(r.Pace) != nil:
			return fmt.Errorf("flow: stage %s: %w", s, checkPace(r.Pace))
		}
		for i, e := range r.For {
			if err := e.check(); err != nil {
				return fmt.Errorf("flow: stage %s, for entry %d: %w", s, i+1, err)
			}
		}
	}
	if len(f.Roles) == 0 {
		f.Roles = nil
	}
	return nil
}

func checkPace(pace string) error {
	if pace != "" && pace != PaceOff {
		return fmt.Errorf("pace %q: the one value is %s, which waives the seat's comparisons", pace, PaceOff)
	}
	return nil
}

func (e ForEntry) check() error {
	if strings.TrimSpace(e.When) == "" {
		return fmt.Errorf("when is missing: say which beads the entry is for, as key=value words")
	}
	if err := CheckForWhen(e.When); err != nil {
		return fmt.Errorf("when %w", err)
	}
	if e.Role == "" && e.Pace == "" {
		return fmt.Errorf("for %s says nothing: give it a role, or pace %s", e.When, PaceOff)
	}
	return checkPace(e.Pace)
}

// String is the record as flow show prints it and a plan compares it: its
// role, max and pace, then each for entry in order; "" for one that says
// nothing.
func (r StageRole) String() string {
	max := ""
	if r.Max != 0 {
		max = strconv.Itoa(r.Max)
	}
	parts := []string{roleWord("role", r.Role) + roleWord("max", max) + roleWord("pace", r.Pace)}
	for _, e := range r.For {
		parts = append(parts, " for "+e.When+":"+roleWord("role", e.Role)+roleWord("pace", e.Pace))
	}
	return strings.TrimSpace(strings.TrimPrefix(strings.Join(parts, ","), ","))
}

// roleWord is " <key> <value>", or "" for no value.
func roleWord(key, value string) string {
	if value == "" {
		return ""
	}
	return " " + key + " " + value
}

// RolesText is the flow's roles, a stage to a line in the flow's order, as
// flow show prints them below the flow; "" for a flow without any.
func (f *Flow) RolesText() string {
	var b strings.Builder
	for _, s := range f.Stages {
		if r, ok := f.Roles[s]; ok {
			fmt.Fprintf(&b, "%s: %s\n", s, r)
		}
	}
	return b.String()
}

// KeepRoles gives f, a normalized flow read from text, what have, the flow
// that stands, says of the stages f keeps, which a .flow text has no words
// for; a flow with roles of its own is left as given. It answers what goes
// with the stages f drops or ends at, in have's order: "<stage> (<record>)".
func (f *Flow) KeepRoles(have *Flow) (gone []string) {
	if f.Roles != nil || have == nil {
		return nil
	}
	kept := map[string]StageRole{}
	for _, s := range have.Stages {
		r, ok := have.Roles[s]
		switch {
		case !ok:
		case slices.Contains(f.Stages, s) && !f.IsTerminal(s):
			kept[s] = r
		default:
			gone = append(gone, fmt.Sprintf("%s (%s)", s, r))
		}
	}
	if len(kept) > 0 {
		f.Roles = kept
	}
	return gone
}

// roleLines are a card's lines for the records a flow change alters, which the
// flow text the card shows has no words for: a line for each stage, the ones
// want drops last, and one more where a record that stood goes or changes.
func roleLines(have, want Flow) (lines []string) {
	dropped := slices.DeleteFunc(slices.Clone(have.Stages), func(s string) bool { return slices.Contains(want.Stages, s) })
	lost := false
	for _, s := range append(slices.Clone(want.Stages), dropped...) {
		if was, now := have.Roles[s].String(), want.Roles[s].String(); was != now {
			lines = append(lines, fmt.Sprintf("Stage %s role: %s now; on approval %s.", s, or(was, "none"), or(now, "none")))
			lost = lost || was != ""
		}
	}
	if lost {
		lines = append(lines, "Setting the old text again does not bring back what these lines change: the flow text has no words for it.")
	}
	return lines
}
