package pack

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"yardr.dev/yardr/internal/store"
)

// routeName says a route by what it asks of a bead, as a plan does.
func (e *exporter) routeName(r store.Route) string {
	name := "yard default stage " + r.Stage
	if r.Depot != nil {
		name = "depot " + *r.Depot + " stage " + r.Stage
	}
	if r.Type != nil {
		name += " type " + *r.Type
	}
	if l := r.LabelList(); l != "" {
		name += " label " + l
	}
	if p := r.BeadPriorities(); p != "" {
		name += " beads " + p
	}
	if r.Originator != nil {
		name += " originator " + *r.Originator
	}
	return name + " -> " + r.GroupList()
}

// roleExport keeps the yard's seats apart from the rows suggested in Left.
// Only a seat the yard already has can turn a label into a wish.
type roleExport struct {
	*exporter
	operator string
	seats    []store.Route
	added    map[string][]store.Route
	yardOf   map[string]string
}

func (e *exporter) routes() error {
	listed, err := e.st.Groups(e.ctx)
	if err != nil {
		return err
	}
	e.byName = make(map[string]store.Group, len(listed))
	for _, g := range listed {
		e.byName[g.Name] = g
	}
	all, err := e.st.Routes(e.ctx)
	if err != nil {
		return err
	}
	settings, err := e.st.Settings(e.ctx)
	if err != nil {
		return err
	}
	x := roleExport{exporter: e, operator: settings[store.OperatorSetting], yardOf: map[string]string{}, added: map[string][]store.Route{}}
	for _, r := range all {
		if r.Role != "" {
			x.seats = append(x.seats, r)
		}
	}
	// Reserve the names the flows give themselves before naming new chains.
	own := map[string]bool{}
	for i, g := range e.governing {
		own[g.Type] = true
		if len(g.Flow.Roles) > 0 {
			if err := x.stored(&e.p.Flows[i], g.Flow); err != nil {
				return err
			}
		}
	}
	routes := store.EffectiveRoutes(all, &e.depot.Name, x.operator, e.byName)
	store.SortRoutes(routes)
	for i, f := range e.p.Flows {
		if len(e.governing[i].Flow.Roles) > 0 {
			continue
		}
		for j := range f.Stages {
			s := &f.Stages[j]
			var candidates []store.Route
			for _, r := range routes {
				if r.Stage != s.Name {
					continue
				}
				// A type without its own flow follows the depot's flow.
				if r.Type != nil && *r.Type != f.Type && (f.Type != "" || own[*r.Type]) {
					continue
				}
				candidates = append(candidates, r)
			}
			if err := x.stage(f, s, candidates); err != nil {
				return err
			}
		}
	}
	return nil
}

func (x *roleExport) declare(role, group string) error {
	if !validName.MatchString(role) {
		return fmt.Errorf("group %s: a line cannot call a group %q (letters, digits, '.', '_' or '-')", group, role)
	}
	if other, ok := x.yardOf[role]; ok {
		if other != group {
			return fmt.Errorf("groups %s and %s would both be %s in the line: rename one of them in the yard", other, group, role)
		}
		return nil
	}
	if _, ok := x.byName[group]; !ok {
		return fmt.Errorf("role %s of depot %s has no group %s to export: check yardr seat list and yardr group list", role, x.depot.Name, group)
	}
	x.yardOf[role] = group
	x.out.Groups = append(x.out.Groups, ExportedGroup{Name: role, Yard: group})
	return nil
}

// stored takes the declarations from the import or the seat, never from
// stage routes. A flow can also have been put in the store by hand.
func (x *roleExport) stored(f *Flow, source *store.Flow) error {
	var bindings map[string]string
	for _, p := range x.packs {
		if slices.ContainsFunc(p.Objects, func(o store.PackObject) bool { return o.Kind == "flow" && o.Name == source.Name }) {
			bindings = p.Groups
			break
		}
	}
	for i := range f.Stages {
		s := &f.Stages[i]
		r := source.Roles[s.Name]
		s.Group, s.Max, s.Pace, s.For = r.Role, r.Max, r.Pace, r.For
		roles := []string{s.Group}
		for _, entry := range s.For {
			roles = append(roles, entry.Role)
		}
		for _, role := range roles {
			if role != "" {
				if err := x.declare(role, x.storedGroup(role, bindings[role])); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func (x *roleExport) storedGroup(role, bound string) string {
	if g, ok := x.byName[bound]; ok && g.Runner != "herdr" {
		return bound
	}
	for _, who := range []string{x.operator, store.OriginatorAny} {
		if row, err := store.SeatRow(x.seats, role, who, x.operator); err == nil {
			return row.Group
		}
	}
	for _, row := range x.seats {
		if row.Role == role {
			return row.Group
		}
	}
	if _, ok := x.byName[bound]; ok {
		return bound
	}
	if _, ok := x.byName[role]; ok {
		return role
	}
	return store.DepotGroupPrefix(x.depot.Name) + role
}

// routeWhen omits a type already selected by the flow. Repeating a key
// means any of its values, so it can express a priority range but cannot
// require two labels at once.
func routeWhen(r store.Route, typ string) (when, why string) {
	var words []string
	if labels := r.Labels(); len(labels) > 1 {
		return "", "it requires two or more labels at once"
	} else if len(labels) == 1 {
		words = append(words, "label="+labels[0])
	}
	if r.Type != nil && *r.Type != typ {
		words = append(words, "type="+*r.Type)
	}
	for _, word := range words {
		if strings.ContainsFunc(word, unicode.IsSpace) || store.CheckForWhen(word) != nil {
			return "", "its label or type cannot be written as a when word"
		}
	}
	if r.BeadPriority != nil {
		// A bound is an arbitrary integer. Do not expand one filter past
		// the size of a whole manifest an import by URL could read.
		if *r.BeadPriority > MaxURLFile/len("priority=0 ") {
			return "", "its priority range is too large to write as a list"
		}
		for p := 0; p <= *r.BeadPriority; p++ {
			words = append(words, "priority="+strconv.Itoa(p))
		}
	}
	return strings.Join(words, " "), ""
}

func (x *roleExport) stage(f Flow, s *Stage, candidates []store.Route) error {
	type filter struct {
		route store.Route
		when  string
	}
	var filters []filter
	var whole *store.Route
	personal := map[string][]store.Route{}
	for _, r := range candidates {
		when, why := routeWhen(r, f.Type)
		switch {
		case s.End:
			why = "its stage closes the bead on entry"
		case why != "":
		case r.Originator != nil && *r.Originator != store.OriginatorAny:
			personal[when] = append(personal[when], r)
			continue
		case whole != nil:
			why = "an earlier route takes the whole stage"
		case when != "":
			filters = append(filters, filter{r, when})
			continue
		default:
			whole = &r
			continue
		}
		x.left("route %s (%s): not in the line: %s", x.routeName(r), r.ID, why)
	}
	// The stage's own role decides whether a label names a wish, even
	// though the route for the label comes first.
	if rows := personal[""]; whole == nil && len(rows) > 0 {
		whole, personal[""] = &rows[0], rows[1:]
	}
	if whole != nil {
		var err error
		s.Group, s.Pace, err = x.chain(*whole, personal[""])
		if err != nil {
			return err
		}
		delete(personal, "")
	}
	for _, item := range filters {
		r := item.route
		if s.Group == "builders" && r.Label != nil && x.hasSeat(*r.Label) {
			x.left("route %s: label %s takes the seat %s as a wish at stage %s", r.ID, *r.Label, *r.Label, s.Name)
			continue
		}
		// A line names no yard, so no for entry can lead to another yard's
		// group. At a builders stage a route that asks for one label alone is
		// a wish for the seat of that name, which the group can sit in. A seat
		// takes every type and priority, so a route that asks for either is
		// none.
		if x.byName[r.Group].Runner == store.PeerRunner {
			if labels := r.Labels(); s.Group == "builders" && len(labels) == 1 && r.Type == nil && r.BeadPriority == nil {
				x.addRow(labels[0], r)
			} else {
				x.left("route %s (%s): not in the line at stage %s of flow %s: a line names no yard, and only a label on its own at a builders stage reaches one, as a wish for that label's seat", x.routeName(r), r.ID, s.Name, f.Name)
			}
			continue
		}
		role, pace, err := x.chain(r, personal[item.when])
		if err != nil {
			return err
		}
		delete(personal, item.when)
		s.For = append(s.For, store.ForEntry{When: item.when, Role: role, Pace: pace})
	}
	// Attaching a filtered user's row to the whole stage would also
	// send that user's beads there when they lack the filter.
	for _, when := range slices.Sorted(maps.Keys(personal)) {
		for _, r := range personal[when] {
			if when != "" && x.byName[r.Group].Runner == store.PeerRunner {
				x.left("route %s (%s): not in the line at stage %s of flow %s: a line names no yard, and a peer group is reached only by a label on its own at a builders stage, as a wish for that label's seat", x.routeName(r), r.ID, s.Name, f.Name)
				continue
			}
			x.left("route %s (%s): no role for %s to take its originator row", x.routeName(r), r.ID, when)
		}
	}
	if !s.End && s.Group == "" && len(s.For) == 0 {
		x.left("stage %s of flow %s: no group in the line: the yard routes it to nobody", s.Name, f.Name)
	}
	return nil
}

func (x *roleExport) hasSeat(role string) bool {
	return slices.ContainsFunc(x.seats, func(row store.Route) bool { return row.Role == role })
}

func compared(r store.Route) bool {
	return slices.ContainsFunc(r.Groups(), func(g store.RouteGroup) bool { return g.When != "" })
}

// chain uses the row for the same originator. An any route must have
// its own role: adding any to an operator seat would open every stage
// that names the seat to every user's beads.
func (x *roleExport) chain(r store.Route, personal []store.Route) (role, pace string, err error) {
	role = r.Group
	if short, ok := strings.CutPrefix(role, store.DepotGroupPrefix(x.depot.Name)); ok && validName.MatchString(short) {
		role = short
	}
	if x.byName[r.Group].Runner != "herdr" {
		for _, row := range personal {
			x.left("route %s (%s): only an agent role takes an originator row", x.routeName(row), row.ID)
		}
		return role, "", x.declare(role, r.Group)
	}
	who := store.ResolvedOriginator(r.Originator, x.operator)
	if who != store.OriginatorAny {
		for _, row := range x.seats {
			if store.ResolvedOriginator(row.Originator, x.operator) != who || row.Group != r.Group || !slices.Equal(row.Further(), r.Further()) {
				continue
			}
			if !compared(r) && compared(row) {
				pace = store.PaceOff
			}
			for _, extra := range personal {
				x.addRow(row.Role, extra)
			}
			return row.Role, pace, x.declare(row.Role, row.Group)
		}
	}
	// A new seat can serve two stages only if they take the same
	// originators to the same chains. Otherwise a row added for one
	// stage would grant that user the other stage too.
	rows := append([]store.Route{r}, personal...)
	base := role
	for n := 2; x.hasSeat(role) || x.yardOf[role] != ""; n++ {
		if slices.EqualFunc(x.added[role], rows, func(a, b store.Route) bool {
			return deref(a.Originator) == deref(b.Originator) && slices.Equal(a.Groups(), b.Groups())
		}) {
			return role, "", nil
		}
		role = base + strconv.Itoa(n)
	}
	if err := x.declare(role, r.Group); err != nil {
		return "", "", err
	}
	for _, row := range rows {
		x.addRow(role, row)
	}
	return role, "", nil
}

func (x *roleExport) addRow(role string, r store.Route) {
	if runner := x.byName[r.Group].Runner; runner != "herdr" && runner != store.PeerRunner {
		x.left("route %s (%s): only agents or another yard can sit in seat %s", x.routeName(r), r.ID, role)
		return
	}
	who := store.ResolvedOriginator(r.Originator, x.operator)
	for _, rows := range [][]store.Route{x.seats, x.added[role]} {
		if old, err := store.SeatRow(rows, role, who, x.operator); err == nil {
			if !slices.Equal(old.Groups(), r.Groups()) {
				x.left("route %s: seat %s already has a different row for %s (%s)", r.ID, role, who, old.GroupList())
			}
			return
		}
	}
	r.Role = role
	x.added[role] = append(x.added[role], r)
	flag := ""
	if r.Originator != nil {
		flag = " --originator " + shellQuote(*r.Originator)
	}
	x.left("route %s: yardr seat add %s%s %s", r.ID, shellQuote(role), flag, shellQuote(r.GroupList()))
}
