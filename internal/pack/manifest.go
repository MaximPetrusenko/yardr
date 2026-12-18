package pack

import (
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"

	"yardr.dev/yardr/packs"
)

// Manifests are the file names a line, connector or frame may use at its root.
var Manifests = packs.Manifests

// errNoManifest lets callers skip ordinary directories without hiding an ambiguous manifest.
var errNoManifest = errors.New("not found: a directory must contain connector.yaml, line.yaml or pack.yaml")

// Manifest gives the one manifest in fsys. No name takes precedence over
// another, so adding a file cannot silently replace the one a yard reads.
func Manifest(fsys fs.FS) (string, error) {
	return findManifest(func(name string) error {
		_, err := fs.Stat(fsys, name)
		return err
	})
}

// Over HTTP even a Stat costs a GET. Load probes with reads.file instead
// so the bytes that found the manifest are also the ones it checks and pins.
func findManifest(probe func(string) error) (string, error) {
	var found string
	for _, name := range Manifests {
		err := probe(name)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			continue
		case err != nil:
			return "", err
		case found != "":
			return "", fmt.Errorf("a directory must contain only one manifest: found both %s and %s", found, name)
		}
		found = name
	}
	if found == "" {
		return "", errNoManifest
	}
	return found, nil
}

// The spelling in a manifest may differ from the kind the store and
// clients know. A file name alone implies no kind, even for a frame.
func (r *reader) kind(e entry, manifest string) string {
	s, ok := r.str(e.v, e.path)
	if !ok {
		return ""
	}
	switch {
	case s == "connector" || s == KindSource:
		if manifest == "line.yaml" {
			r.errf(e.v, e.path, "kind %q is for a connector: use connector.yaml or pack.yaml", s)
		}
		return KindSource
	case slices.Contains(Kinds, s):
		if manifest == "connector.yaml" {
			r.errf(e.v, e.path, "kind %q is for a line: use line.yaml or pack.yaml", s)
		}
		return s
	default:
		r.errf(e.v, e.path, "kind %q: a line is for a depot of kind %s or says none and fits either depot; a connector is kind connector or source", s, strings.Join(Kinds, " or "))
		return ""
	}
}
