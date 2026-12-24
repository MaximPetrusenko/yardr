package server

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/storetest"
)

// noDepots is a store that cannot say what its depots are.
type noDepots struct{ store.API }

func (noDepots) Depots(context.Context) ([]store.Depot, error) {
	return nil, errors.New("the depots do not read")
}

// A pack's directory in a checkout is read with the files it shares, and that
// hides no other error: not a store that does not answer, and not that the
// directory is a depot's own line, reached through a link, which does not read.
func TestLoadYardDirPassesOverNoOtherError(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := storetest.New(t)
	starter, err := filepath.Abs("../../packs/starter")
	if err != nil {
		t.Fatal(err)
	}
	if p, owner, err := LoadYardDir(ctx, st, starter, "web"); err != nil || owner != nil || p.Name != "starter" || p.Dir != starter {
		t.Fatalf("the starter's directory: %+v of %+v, %v", p, owner, err)
	}
	if p, _, err := LoadYardDir(ctx, noDepots{st}, starter, "web"); err == nil || p != nil || !strings.Contains(err.Error(), "the depots do not read") {
		t.Errorf("with no answer from the store: %+v, %v", p, err)
	}
	root := t.TempDir()
	if err := os.Symlink(starter, filepath.Join(root, store.RepoLineDir)); err != nil {
		t.Fatal(err)
	}
	if err := st.PutDepot(ctx, store.Depot{Name: "notes", Kind: store.DepotDir, Path: root}, "me"); err != nil {
		t.Fatal(err)
	}
	if p, _, err := LoadYardDir(ctx, st, starter, "web"); err == nil || p != nil || !strings.Contains(err.Error(), store.RepoLineFile) {
		t.Errorf("a depot's own line that does not read: %+v, %v", p, err)
	}
}
