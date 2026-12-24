package store

import (
	"slices"
	"strings"
)

// FlowPointer says which named flow governs a depot's beads, or, with Type,
// the depot's beads of that type.
type FlowPointer struct {
	Depot string `json:"depot"`
	Type  string `json:"type,omitempty"`
	Flow  string `json:"flow"`
	// From is the named flow of the depot's repository that Flow was copied
	// from, where a pointer led there before the copy (copyRepoFlowsPlan). A
	// copy is named after its depot and type whatever it was made from, so this
	// is what finds that file again (ShadowedRepoFlow).
	From string `json:"from,omitempty"`
}

func (p FlowPointer) String() string {
	if p.Type != "" {
		return "depot " + p.Depot + " type " + p.Type
	}
	return "depot " + p.Depot
}

// PointedTypes are the types whose governing flow a pointer in the store
// answers for, "" being the depot's own: a pointer that leads to a flow of
// the repository counts, since it stands in front of the type's file all the
// same. A type's file in the repository that no pointer of its own answers for
// is read by nobody once the depot's own pointer is in the store, which wins
// as a whole (resolveFlow).
func PointedTypes(flows []DepotFlow) map[string]bool {
	pointed := map[string]bool{}
	for _, df := range flows {
		pointed[df.Type] = df.Source.Kind == "store"
	}
	return pointed
}

// ShadowedRepoFlow is the file of the depot's repository that df, a flow in
// the store, stands in front of: the named flow df was copied from
// (FlowSource.From), where the repository still has it; else default.flow for
// the depot's own flow, and for a type's the type's file, else the named flow
// of df's own name less a .local (a first save copies yardr.train as
// yardr.train.local, planCopyItem). It is nil where df is a repository flow,
// where repo is nil and where the repository has no such file. A file that does
// not parse is answered all the same, with its Error, since it is still
// shadowed.
func ShadowedRepoFlow(repo *RepoFlows, df DepotFlow) *RepoFlow {
	if repo == nil || !df.Source.InStore() {
		return nil
	}
	if df.Source.From != "" {
		if rf := repo.find(df.Source.From, ""); rf != nil {
			return rf
		}
	}
	if rf := repo.find("default", df.Type); rf != nil || df.Type == "" {
		return rf
	}
	return repo.find(strings.TrimSuffix(df.Flow.Name, ".local"), "")
}

// backByPointer says whether the yard's flow of typ's place goes back to rf,
// the file it stands in front of, by a pointer to rf's name: a named flow does.
// The depot's default.flow and a type's file govern their own place once its
// pointer is cleared.
func backByPointer(rf *RepoFlow, typ string) bool {
	return rf.Type == "" && (typ != "" || rf.Name != "default")
}

// FlowDiffersFromRepo says whether the store flow df differs from the
// repository files it shadows, by what both hold now, and for which of its
// stages the stage file does. The yard keeps no record of what the files said
// when a copy was made of them, so a difference does not say which side moved:
// the yard's copy was edited, or the repository changed since.
//
// The flow differs where its canonical text and roles do (Flow.Digest, which
// leaves the name out), unless the repository's is what the store flow reads as
// once written to a file (readsBackAs): a flow equal to its own text in the
// repository does not differ, though a file cannot give every order the store
// holds. It differs too where the stage file of one of its stages does (byte for
// byte, a stage with no file and one with nothing in it counting as the same, as
// whoever reads the stage has it), where the shadowed file does not parse, and,
// for the depot's own flow, where the repository has a type's file that no
// pointer answers for (pointed, from PointedTypes): it landed after the copy
// and nothing reads it. A stage only the repository's flow has would make the
// flows differ already, so the stages walked are the store flow's. A repository
// flow, and a store flow that shadows no file, differ from nothing.
//
// home is the yard's home, where a store flow's stage files are, and repo the
// one the caller read already, so the comparison runs no git of its own.
func FlowDiffersFromRepo(home string, df DepotFlow, repo *RepoFlows, pointed map[string]bool) (flowDiffers bool, stageDiffers map[string]bool, err error) {
	if repo == nil || !df.Source.InStore() {
		return false, nil, nil
	}
	if df.Type == "" {
		for _, rf := range repo.Flows {
			if rf.Type != "" && !pointed[rf.Type] {
				flowDiffers = true
			}
		}
	}
	rf := ShadowedRepoFlow(repo, df)
	switch {
	case rf == nil:
		return flowDiffers, nil, nil
	case rf.Error != "" || rf.Flow == nil:
		return true, nil, nil
	}
	stored, err := df.Flow.Digest()
	if err != nil {
		return false, nil, err
	}
	landed, err := rf.Flow.Digest()
	if err != nil {
		return false, nil, err
	}
	flowDiffers = flowDiffers || (stored != landed && !readsBackAs(df.Flow, rf.Flow))
	stageDiffers = map[string]bool{}
	for _, stage := range df.Flow.Stages {
		stored, err := HomeStageFile(home, df.Flow.Name, stage)
		if err != nil {
			return false, nil, err
		}
		var homeText, repoText string
		if stored != nil {
			homeText = stored.Text
		}
		if sf := repo.StageFile(rf.Flow.Name, stage); sf != nil {
			repoText = sf.Text
		}
		if homeText != repoText {
			stageDiffers[stage] = true
			flowDiffers = true
		}
	}
	return flowDiffers, stageDiffers, nil
}

// readsBackAs reports whether repo is what stored reads as once written to a
// flow file, by the yard (String) or by a client that commits the flow it read
// from the Line (asLineLists). A file has no words for roles, so what is read
// back keeps stored's, and the order of terminal stages says nothing.
func readsBackAs(stored, repo *Flow) bool {
	repo = repo.clone()
	slices.Sort(repo.Terminal)
	want, err := repo.Digest()
	if err != nil {
		return false
	}
	return slices.ContainsFunc([]*Flow{stored, asLineLists(stored)}, func(f *Flow) bool {
		back, err := ReadFlow(stored.Name, f.String())
		if err != nil {
			return false // not every flow can be written as a file
		}
		back.Roles = stored.Roles
		slices.Sort(back.Terminal)
		digest, err := back.Digest()
		return err == nil && digest == want
	})
}

// asLineLists is a copy of f as the Line lists it (lineStage): the stages in
// the order a bead travels them, and done named on a stage's only way out.
func asLineLists(f *Flow) *Flow {
	c := f.clone()
	c.Stages = f.TravelOrder()
	for s := range c.Transitions {
		c.Outcomes[s] = f.OutcomesFrom(s)
	}
	return c
}
