package cli

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"yardr.dev/yardr/internal/store"
)

// detectDepotKind is the kind of depot a path makes when depot add is given no
// --kind: git when git sees a repository there, else a plain directory. With no
// git on PATH it cannot be asked, and a path with a .git there or above it is
// refused rather than taken for a directory, which would leave a repository
// with no base to branch from or land on. A yard of plain directories needs no
// git, so a path with none is a directory still.
func detectDepotKind(path string) (string, error) {
	if _, err := lookPath("git"); err != nil {
		if top := dotGitDir(path); top != "" {
			return "", fmt.Errorf("git is not on PATH, so the repository at %s cannot be read: install git, or give --kind dir for a plain directory", top)
		}
		return store.DepotDir, nil
	}
	if exec.Command("git", "-C", path, "rev-parse", "--git-dir").Run() == nil {
		return store.DepotGit, nil
	}
	return store.DepotDir, nil
}

// dotGitDir is the directory at or above path that holds a .git, "" for none:
// a repository's own directory, or the file a linked worktree and a submodule
// have in its place.
func dotGitDir(path string) string {
	// A symlink into a repository hides .git from the path's textual parents.
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		path = resolved
	}
	for {
		if _, err := os.Lstat(filepath.Join(path, ".git")); err == nil {
			return path
		}
		up := filepath.Dir(path)
		if up == path {
			return ""
		}
		path = up
	}
}

// addBase is the base depot add registers the git checkout at path with:
// the one given, else the checkout's default. Branches for beads start from
// it, so it has to resolve, and one that does not is refused with the refs
// that would.
func addBase(ctx context.Context, path, given string) (string, error) {
	base := given
	if base == "" {
		base = defaultBase(ctx, path)
	}
	if err := store.CheckBaseResolves(ctx, path, base); err != nil {
		return "", fmt.Errorf("%w; pass --base", err)
	}
	return base, nil
}

// defaultBase is the base of a git depot that was given none: the branch the
// checkout holds as origin's default (refs/remotes/origin/HEAD), else
// origin/main, which depot add gave every depot before it read one. git clone
// writes that ref from what the remote answers, so a repository whose default
// branch is master, trunk or develop is cloned and registered without anyone
// looking the branch up first, which is what lets a list of repositories be
// registered by a loop. The ref is read and nothing is fetched: a checkout
// whose remote moved its default since says the old one until git remote
// set-head origin --auto, and --base says another.
func defaultBase(ctx context.Context, path string) string {
	if b, _ := git(ctx, path, "symbolic-ref", "--short", "-q", "refs/remotes/origin/HEAD"); b != "" {
		return b
	}
	return "origin/main"
}
