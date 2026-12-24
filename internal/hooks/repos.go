package hooks

import (
	"strings"

	"yardr.dev/yardr/internal/source"
	"yardr.dev/yardr/internal/store"
)

// RepoerFor is the declared source d of that name, if it keeps repositories
// (capable): the bead an event makes goes in the depot whose repository the
// event is in, and a depot's origin remote says which that is (dispatch),
// read by RemoteRepo.
func RepoerFor(source string, d *source.Declaration) (Declared, bool) {
	return capable(source, d, "", "", Declared.keepsRepos)
}

// RemoteRepo is the repository the git remote raw points at: its path
// past "host/", however the URL is written (store.RemoteForm), when the
// host is one of the link's and the repos pattern matches the path. ""
// for a remote elsewhere, and for one that names no repository.
func (d Declared) RemoteRepo(raw string) string {
	form := store.RemoteForm(raw)
	host, path, _ := strings.Cut(form, "/")
	if _, ok := d.D.LinkHost(host); !ok {
		return ""
	}
	repo, _ := d.D.Link.RepoOf(path)
	return repo
}
