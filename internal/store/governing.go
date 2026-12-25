package store

import (
	"context"
	"slices"

	bolt "go.etcd.io/bbolt"
)

// DepotFlow is a flow governing a depot's beads: the depot's own (Type "") or
// the one for its beads of Type.
type DepotFlow struct {
	Type   string     `json:"type,omitempty"`
	Flow   *Flow      `json:"flow"`
	Source FlowSource `json:"source"`
	// StageFiles maps each stage of a repository flow that has a stage
	// file to the file's path in the depot's repository. A store flow's are
	// files in the yard's home, which the store does not read
	// (HomeStageFiles).
	StageFiles map[string]string `json:"stage_files,omitempty"`
}

// DepotFlows lists the flows that govern depot's beads (pins aside): the depot's
// own first, then one per type that has its own, by type.
func (s *Store) DepotFlows(ctx context.Context, depot string) ([]DepotFlow, error) {
	repo, err := s.RepoFlows(ctx, depot)
	if err != nil {
		return nil, err
	}
	return s.depotFlowsOver(depot, repo)
}

// depotFlowsOver is DepotFlows over the repository's flows as they were read.
func (s *Store) depotFlowsOver(depot string, repo *RepoFlows) ([]DepotFlow, error) {
	out := []DepotFlow{}
	err := s.read(func(tx *bolt.Tx) error {
		var types []string
		if err := each(tx, bFlowPtrs, join(depot, ""), func(_ []byte, p *FlowPointer) error {
			if p.Depot == depot && p.Type != "" {
				types = append(types, p.Type)
			}
			return nil
		}); err != nil {
			return err
		}
		for _, rf := range repo.Flows {
			if rf.Type != "" {
				types = append(types, rf.Type)
			}
		}
		slices.Sort(types)
		for _, t := range append([]string{""}, slices.Compact(types)...) {
			f, src, err := resolveFlow(tx, &depot, t, "", repo)
			if err != nil {
				return err
			}
			// A type's file shadowed by a depot pointer in the store does not govern.
			if f != nil && src.Type == t {
				out = append(out, DepotFlow{Type: t, Flow: f, Source: *src, StageFiles: stageFilesOf(f, src, repo)})
			}
		}
		return nil
	})
	return out, err
}
