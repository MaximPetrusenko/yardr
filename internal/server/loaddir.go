package server

import (
	"context"
	"path/filepath"

	"yardr.dev/yardr/internal/pack"
	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/packs"
)

// LoadDir is pack.LoadDir for every directory a person may name: one of
// yardr's own packs in a checkout does not hold the files it shares with
// another there, so it is read with them (packs.Checkout).
func LoadDir(dir string) (*pack.Pack, error) {
	fsys := packs.Checkout(dir)
	if fsys == nil {
		return pack.LoadDir(dir)
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	p, err := pack.Load(fsys, dir)
	if p != nil {
		p.Dir = abs
	}
	return p, err
}

// LoadYardDir is pack.LoadYardDir, reading a directory that is no depot's own
// line as LoadDir does. Only the error of reading that directory alone is
// passed over for it: any other, a depot's own line that does not read among
// them, is the answer.
func LoadYardDir(ctx context.Context, st store.API, dir, depot string) (*pack.Pack, *store.Depot, error) {
	p, owner, err := pack.LoadYardDir(ctx, st, dir, depot)
	if owner != nil || packs.Checkout(dir) == nil {
		return p, owner, err
	}
	if err != nil {
		if _, alone := pack.LoadDir(dir); alone == nil || alone.Error() != err.Error() {
			return nil, nil, err
		}
	}
	p, err = LoadDir(dir)
	return p, nil, err
}
