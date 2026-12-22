package store

import (
	"strings"
	"testing"
)

// seating is a yard of one depot, web, whose stored flow line has roles, bound
// as rec says.
func seating(roles map[string]StageRole, rec map[string]string) *Seating {
	return &Seating{
		flows:    []Flow{{Name: "line", Stages: []string{"new"}, Roles: roles}, {Name: "plain", Stages: []string{"new"}}},
		pointers: []FlowPointer{{Depot: "web", Flow: "line"}, {Depot: "web", Type: "bug", Flow: "plain"}},
		packs:    []PackImport{{Pack: "line", Depot: "web", Groups: rec, Objects: []PackObject{{Kind: "flow", Name: "line"}}}},
	}
}

// Where a bead of a flow with roles goes: the first matching for entry over the
// stage's role, an agent role by its seat whatever a record binds, a script's
// and people's by the record, and a seat's row by originator.
func TestSeatingRoute(t *testing.T) {
	t.Parallel()
	everyone, hal, web, old := OriginatorAny, "hal", "web", "old"
	groups := map[string]Group{}
	for name, runner := range map[string]string{"opus": "herdr", "strong-opus": "herdr", "hal-opus": "herdr", "web-builders": "herdr", "web-assembly": "exec", "decisions": "manual", "plain-builders": "herdr"} {
		groups[name] = Group{Name: name, Runner: runner, Limit: 1}
	}
	seats := []Route{
		{ID: "route", Stage: "new", Group: "plain-builders", Originator: &everyone},
		{ID: "builders", Role: "builders", Group: "opus", When: "Weekly<80", Else: []RouteGroup{{Name: "strong-opus", When: "Weekly<90"}}},
		{ID: "builders-hal", Role: "builders", Group: "hal-opus", Originator: &hal},
		{ID: "strong", Role: "strong", Group: "strong-opus", Originator: &everyone},
		{ID: "codex", Role: "codex", Group: "web-builders"},
		{ID: "neon", Role: "neon", Group: "opus", When: "Weekly<80", Else: []RouteGroup{{Name: RouteWait}}},
		{ID: "neon-hal", Role: "neon", Group: "hal-opus", Originator: &hal},
		{ID: "people", Role: "decisions", Group: "opus"},
		{ID: "light", Role: "light", Group: "web-builders"},
	}
	entries := []ForEntry{{When: "priority=0 priority=1 label=eyes", Role: "strong"}, {When: "label=eyes", Pace: PaceOff}, {When: "type=chore label=eyes", Role: "never"}, {When: "originator=ada", Role: "strong"}}
	s := seating(map[string]StageRole{
		"new":        {Role: "builders", For: append(entries, ForEntry{When: "label=muse", Role: "strong"})},
		"directions": {Role: "visual-designers", For: []ForEntry{{When: "label=codex", Role: "strong"}}},
		"land":       {Role: "assembly"}, "ask": {Role: "decisions"}, "odd": {Role: "ghosts"},
	}, map[string]string{"builders": "web-builders", "assembly": "web-assembly", "neon": "web-assembly"})
	art := "art"
	s.flows = append(s.flows, Flow{Name: "visuals", Roles: map[string]StageRole{
		"new": {Role: "builders", For: []ForEntry{{When: "label=muse", Role: "light"}}},
	}})
	s.pointers = append(s.pointers, FlowPointer{Depot: art, Flow: "visuals"})
	bead := func(edit func(*Bead)) Bead {
		b := Bead{ID: "b", Stage: "new", Type: "task", Depot: &web, Priority: 2}
		edit(&b)
		return b
	}
	for name, c := range map[string]struct {
		b     Bead
		seats []Route
		want  string // the route's id, or the group of a role bound to one
		path  string
	}{
		"the operator's row, over an older record's binding": {bead(func(b *Bead) {}), seats, "builders", "role builders of flow line, stage new"},
		"the first matching entry":                           {bead(func(b *Bead) { b.Labels, b.Priority = []string{"eyes"}, 1 }), seats, "strong", "role strong (for priority=0 priority=1 label=eyes) of flow line, stage new"},
		"an entry that says pace alone keeps the role":       {bead(func(b *Bead) { b.Labels, b.Type = []string{"eyes"}, "chore" }), seats, "builders", "role builders (for label=eyes) of flow line, stage new"},
		"an entry for an originator":                         {bead(func(b *Bead) { b.Originator = "ada" }), seats, "strong", "role strong (for originator=ada)"},
		"first wish before entries and bindings":             {bead(func(b *Bead) { b.Labels, b.Priority = []string{"eyes", "neon", "codex"}, 1 }), seats, "neon", "role neon (label neon)"},
		"a wish takes the user's row":                        {bead(func(b *Bead) { b.Originator, b.Labels = "hal", []string{"neon"} }), seats, "neon-hal", "role neon (label neon)"},
		"no row even where the next label has one":           {bead(func(b *Bead) { b.Originator, b.Labels = "hal", []string{"codex", "neon"} }), seats, "", "role codex (label codex)"},
		"no people group in place of a wish":                 {bead(func(b *Bead) { b.Originator, b.Labels = "eve", []string{"decisions"} }), seats, "", "role decisions (label decisions)"},
		"the line decides without a muse seat":               {bead(func(b *Bead) { b.Labels = []string{"muse"} }), seats, "strong", "role strong (for label=muse)"},
		"another line for the same label":                    {bead(func(b *Bead) { b.Depot, b.Labels = &art, []string{"muse"} }), seats, "light", "role light (for label=muse)"},
		"directions is no builder stage":                     {bead(func(b *Bead) { b.Stage, b.Labels = "directions", []string{"codex"} }), seats, "strong", "role strong (for label=codex)"},
		"the row that names the user":                        {bead(func(b *Bead) { b.Originator = "hal" }), seats, "builders-hal", "role builders of"},
		"a user with no row and no any row":                  {bead(func(b *Bead) { b.Originator = "eve" }), seats, "", "role builders of"},
		"a script role by the record":                        {bead(func(b *Bead) { b.Stage = "land" }), seats, "web-assembly", "role assembly of"},
		"a people role by its name":                          {bead(func(b *Bead) { b.Stage = "ask"; b.Originator = "eve" }), seats, "decisions", "role decisions of"},
		"a role with no row, where another has one":          {bead(func(b *Bead) { b.Stage = "odd" }), seats, "", "role ghosts of"},
		"no seat row in the yard":                            {bead(func(b *Bead) {}), seats[:1], "route", "role builders of"},
		"a type whose flow has no roles":                     {bead(func(b *Bead) { b.Type = "bug" }), seats, "route", ""},
		"a pin to a flow without roles":                      {bead(func(b *Bead) { b.Metadata = map[string]any{"flow": "plain"} }), seats, "route", ""},
		"a depot with no stored flow":                        {bead(func(b *Bead) { b.Depot = &old }), seats, "route", ""},
	} {
		r, path := s.Route(c.seats, c.b, "me", groups)
		got, by := "", ""
		if r != nil {
			got = or(r.ID, r.Group)
		}
		if path != nil {
			by = path.String()
		}
		if got != c.want || c.path == "" != (by == "") || !strings.HasPrefix(by, c.path) {
			t.Errorf("%s: goes to %q by %q, want %q by %q", name, got, by, c.want, c.path)
		}
		if unseated := path != nil && path.NoRowFor != ""; unseated != (c.want == "") {
			t.Errorf("%s: path %+v", name, path)
		}
	}
	// pace: off waives the seat's comparisons and keeps its order, and the
	// stored row stays as it is.
	r, _ := s.Route(seats, bead(func(b *Bead) { b.Labels = []string{"eyes"} }), "me", groups)
	if got := r.GroupList(); got != "opus else strong-opus" || seats[1].GroupList() != "opus@Weekly<80 else strong-opus@Weekly<90" {
		t.Errorf("a stage with pace off goes to %q, and the seat reads %q", got, seats[1].GroupList())
	}
	// Neither source of pace: off waives a wished seat's comparison.
	used := 85.0
	for _, from := range []string{"stage", "depot"} {
		line := seating(map[string]StageRole{"build": {Role: "builders"}}, nil)
		if from == "stage" {
			line.flows[0].Roles["build"] = StageRole{Role: "builders", Pace: PaceOff}
		} else {
			line.packs[0].Pace = map[string]string{"build": PaceOff}
		}
		r, path := line.Route(seats, bead(func(b *Bead) { b.Stage, b.Labels = "build", []string{"neon"} }), "me", groups)
		if r == nil || r.ID != "neon" || path.Pace != "" {
			t.Fatalf("pace off from %s: route %+v, path %+v", from, r, path)
		}
		choice := r.Choose(func(string, string) Quota {
			return Quota{Windows: []QuotaWindow{{Label: "Weekly", UsedPercent: &used}}}
		}, nil)
		if choice.Group != "" || len(choice.Passed) != 1 {
			t.Errorf("pace off from %s: want a wait at 85%%, got %+v", from, choice)
		}
	}
	// A seat is no route of a stage: the routes alone never pick one.
	if r := MatchRoute(seats[1:], Bead{Type: "task", Depot: &web}, "me", groups); r != nil {
		t.Errorf("a bead with no stage takes the seat %+v", r)
	}
	var none *Seating
	if r, path := none.Route(seats, bead(func(b *Bead) {}), "me", groups); path != nil || r == nil || r.ID != "route" {
		t.Errorf("a yard whose flows name no roles goes by %+v, %+v", r, path)
	}
}

// A run ask proposes a seat's change: its card shows the seat now and after,
// a crew member's own seat set is the operator's to approve, and a card whose
// seat was set since runs nothing.
func TestRunAskSeatSet(t *testing.T) {
	t.Parallel()
	y := listYard(t)
	for _, name := range []string{"opus", "spare"} {
		if err := y.PutGroup(y.ctx, Group{Name: name, Runner: "herdr", Config: map[string]any{"kind": "codex"}}, "mckean"); err != nil {
			t.Fatal(err)
		}
	}
	saved, err := y.AddRoute(y.ctx, Route{Role: "makers", Group: "opus", When: "Weekly<80", Else: []RouteGroup{{Name: RouteWait}}}, "yardmaster")
	if err != nil {
		t.Fatal(err)
	}
	spare := RouteGroup{Name: "spare"}
	if _, err := y.SetRoute(y.ctx, saved.ID, RouteEdit{Group: &spare}, "yardmaster"); err == nil {
		t.Error("a crew member set a seat with no card")
	} else if ask, ok := IsOperatorOnly(err); !ok || ask != Askable {
		t.Errorf("a crew member's seat set = %v, want one a run ask may propose", err)
	}
	for words, want := range map[string]string{
		"seat set makers opus@Weekly<80 else wait": "is set so already",
		"seat set ghosts opus":                     "seat ghosts has no row",
		"seat set makers":                          "--run takes " + seatSetUse,
		"seat set makers --note opus":              "not --note",
		"seat set makers ghost":                    "ghost",
	} {
		if _, err := y.AddAsk(y.ctx, y.bead, listAsk("mckean", words), "yardmaster"); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("asking %q = %v, want %q", words, err, want)
		}
	}
	const words = "seat set makers spare@Weekly<target+10 else opus"
	first, second := y.ask(t, listAsk("mckean", words), "yardmaster"), y.ask(t, listAsk("mckean", "seat set makers spare"), "yardmaster")
	notes, err := y.Notes(y.ctx, y.bead)
	if err != nil {
		t.Fatal(err)
	}
	card := storedAsk(t, notes, first)
	does := strings.Join(card.Run.Does, "\n")
	for _, want := range []string{"every depot", "Now, in order: opus@Weekly<80 else wait.", "After, in order: spare@Weekly<target+10 else opus."} {
		if !strings.Contains(does, want) {
			t.Errorf("the card lacks %q:\n%s", want, does)
		}
	}
	if want := "yardr seat set makers 'opus@Weekly<80 else wait'"; card.Run.Back != want {
		t.Errorf("the way back is %q, want %q", card.Run.Back, want)
	}
	if _, err := y.ApproveAsk(y.ctx, y.bead, first, "mckean", true, nil, 0); err != nil {
		t.Fatal(err)
	}
	routes, err := y.Routes(y.ctx)
	if err != nil {
		t.Fatal(err)
	}
	r, err := SeatRow(routes, "makers", "", "mckean")
	if err != nil || r.GroupList() != "spare@Weekly<target+10 else opus" {
		t.Fatalf("the approved seat = %+v, %v", r, err)
	}
	if _, err := y.ApproveAsk(y.ctx, y.bead, second, "mckean", true, nil, 0); err == nil || !strings.Contains(err.Error(), "it was set since") {
		t.Errorf("approving the card of the seat as it was = %v", err)
	}
}
