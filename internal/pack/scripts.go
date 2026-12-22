// The script groups that lines keep, as the yard's listings name them.

package pack

import "yardr.dev/yardr/internal/store"

// LineScript is a script group a line keeps: the line, and the depot whose
// import record holds it. It is zero for a group no line keeps.
type LineScript struct {
	Line  string `json:"line,omitempty"`
	Depot string `json:"depot,omitempty"`
}

// LineScripts are the groups of the yard that a line keeps, by name: those
// whose import into a depot holds them without Found, and that still run a
// script.
func LineScripts(records []store.PackImport, groups []store.Group) map[string]LineScript {
	script := map[string]bool{}
	for _, g := range groups {
		script[g.Name] = g.Runner == "exec"
	}
	out := map[string]LineScript{}
	for _, r := range records {
		for _, o := range r.Objects {
			if o.Kind == "group" && !o.Found && script[o.Name] {
				out[o.Name] = LineScript{Line: r.Pack, Depot: r.Depot}
			}
		}
	}
	return out
}

// Words are what keeps the group as a listing says it, "" for none. It is not
// String, which a row that embeds the field would take as its own.
func (l LineScript) Words() string {
	if l.Line == "" {
		return ""
	}
	return "line " + l.Line + " in " + l.Depot
}
