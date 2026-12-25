package store

import (
	"fmt"
	"slices"
	"strings"
)

// grants are the crew member settings that let it act outside the yard,
// each with what it lets it do, as a refusal says it.
var grants = []struct {
	does string
	may  func(CrewMember) []string
}{
	{"open threads in", CrewMember.MayOpen},
	{"set the status of threads in", CrewMember.MaySetState},
	{"mail crew members of", CrewMember.MayMail},
}

// crewGrantsAdded answers what want lets its crew member do outside the
// yard that have does not, a phrase for each grant that grew, in the
// order PutCrew refuses them: "let <name> open threads in ...".
func crewGrantsAdded(have, want CrewMember) []string {
	var out []string
	for _, g := range grants {
		before := g.may(have)
		added := slices.DeleteFunc(g.may(want), func(s string) bool { return slices.Contains(before, s) })
		if len(added) == 0 {
			continue
		}
		out = append(out, fmt.Sprintf("let %s %s %s", want.Name, g.does, strings.Join(added, ", ")))
	}
	return out
}
