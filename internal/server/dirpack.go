package server

import (
	"context"
	"fmt"
	"slices"

	"yardr.dev/yardr/internal/pack"
	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/version"
)

// A pack apply card of a directory is carded from the directory as it
// stands, read again at approval and held to its digest: the store judges
// the directory against the yard's depots before this reading is asked
// (runask_packdir.go), and this reading trusts the directory it is given.
// The label says where it was read from, as the embedded reading's says
// whose binary it was: the directory, with the build beside it, so an
// approval can tell a build that moved alone from bytes that moved.

// directoryReaderFor is the reading of a pack in a directory that the
// server registers on its store (store.SetDirectoryPackReader): a pack
// apply run ask of a directory is carded from it, and the carrying out
// of an approved one applies from the same reading, held to the card's
// digest. home is the yard's, as packReaderFor's.
func directoryReaderFor(home string) store.PackReader {
	return func(ctx context.Context, dir string, depot string, mappings store.Mappings, yard store.API) (*store.PackReading, error) {
		reading, _, err := readDirectoryPack(ctx, dir, depot, mappings, yard, home)
		return reading, err
	}
}

// readDirectoryPack returns the load as well as the reading so a carry
// plans and copies from the same tree. A depot's base can advance between
// readings. Its name belongs in the label, its bytes in the digest.
func readDirectoryPack(ctx context.Context, dir string, depot string, mappings store.Mappings, yard store.API, home string) (*store.PackReading, *pack.Pack, error) {
	p, owner, err := pack.LoadYardDir(ctx, yard, dir, depot)
	if err != nil {
		return nil, nil, err
	}
	label := "directory " + p.Dir
	if owner != nil {
		depot = owner.Name
		label = fmt.Sprintf("depot %s, %s at %s", depot, store.RepoLineFile, pack.RepoBase(*owner))
	}
	reading, err := readPack(ctx, p, p.ReadFile, label+" in yardr "+version.Describe(), dir, depot, mappings, yard, home)
	return reading, p, err
}

// completedRepoChanges restores the unchanged side of a removal for the
// carry checks. A repository line plans every pointer it can clear, so a
// different pointer would still appear as new work. An import, however,
// can still stand and no longer qualify for replacement.
func (c *carrier) completedRepoChanges(ctx context.Context, plan *pack.Plan, card, now *store.AskPlan) error {
	if plan.Dir != store.RepoLineDir {
		return nil
	}
	for _, o := range card.Objects {
		if o.Action != pack.Change || (o.Kind != "pointer" && o.Kind != "import") {
			continue
		}
		if slices.ContainsFunc(now.Objects, func(n store.AskPlanObject) bool { return n.Kind == o.Kind && n.Name == o.Name }) {
			continue
		}
		if o.Kind == "import" {
			records, err := c.st.Packs(ctx)
			if err != nil {
				return err
			}
			if slices.ContainsFunc(records, func(r store.PackImport) bool { return r.Depot == plan.Depot && r.Pack == o.Name }) {
				continue
			}
		}
		now.Objects = append(now.Objects, store.AskPlanObject{Kind: o.Kind, Name: o.Name, Action: pack.Unchanged})
	}
	return nil
}
