package store

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing/fstest"

	bolt "go.etcd.io/bbolt"
)

// RepoLineDir holds a depot's own line in its repository, and RepoLineFile is
// its manifest. A repository that has one says there what its flows are, with
// each stage's role, max, pace and for, and its .flow files are read no more.
// It is read from the tip of the depot's base branch, as they are.
const (
	RepoLineDir  = ".yardr"
	RepoLineFile = RepoLineDir + "/line.yaml"
)

// LineReader reads the flows of the line whose directory is fsys, each with
// its Name, Type and Flow. The store may not import the reader of lines
// (internal/pack), so it is given one with its Catalogue.
type LineReader func(fsys fs.FS) ([]RepoFlow, error)

// Called is the flow's name among its repository's: the file's path under
// RepoFlowDir less .flow, or what the depot's line calls it.
func (rf RepoFlow) Called() string {
	if _, name, ok := strings.Cut(rf.Path, RepoLineFile+"#"); ok {
		return name
	}
	return strings.TrimSuffix(strings.TrimPrefix(rf.Path, RepoFlowDir+"/"), ".flow")
}

// lineFlows reads the line in tree as repository flows. One that does not read
// is the depot's own flow with its error, so that every bead it would govern
// fails to resolve and none goes on by what the yard had before.
func (c *repoCache) lineFlows(tree fs.FS) []RepoFlow {
	var flows []RepoFlow
	err := errors.New("this process was given no reader of lines")
	if c.line != nil {
		flows, err = c.line(tree)
	}
	for i := range flows {
		flows[i].Path = RepoLineFile + "#" + flows[i].Name
		if err == nil {
			err = flows[i].Flow.normalize()
		}
	}
	if err != nil {
		return []RepoFlow{{Path: RepoLineFile, Name: "default", Error: err.Error()}}
	}
	return flows
}

// LineTreeAt is RepoLineDir at commit in the repository at dir, nil where it
// holds no line. A link is irregular: MapFS follows ModeSymlink to any depth.
func LineTreeAt(ctx context.Context, dir, commit string) (fs.FS, error) {
	list, err := git(ctx, dir, "ls-tree", "-r", "-z", commit, "--", RepoLineDir+"/")
	if err != nil {
		return nil, err
	}
	var paths []string
	var modes []fs.FileMode
	for _, l := range strings.Split(string(list), "\x00") {
		head, p, _ := strings.Cut(l, "\t")
		switch {
		case strings.HasPrefix(head, "120000 ") && p != RepoLineDir+"/connector.yaml" && p != RepoLineDir+"/pack.yaml":
			modes = append(modes, fs.ModeIrregular)
		case strings.HasPrefix(head, "100755 "):
			modes = append(modes, 0o755)
		case strings.HasPrefix(head, "100644 "):
			modes = append(modes, 0o644)
		default:
			continue // a submodule, a link that would pass for a second manifest, or the list's end
		}
		paths = append(paths, p)
	}
	if !slices.Contains(paths, RepoLineFile) {
		return nil, nil
	}
	texts, err := catBlobs(ctx, dir, commit, paths)
	if err != nil {
		return nil, err
	}
	tree := fstest.MapFS{}
	for i, p := range paths {
		tree[strings.TrimPrefix(p, RepoLineDir+"/")] = &fstest.MapFile{Data: texts[i], Mode: modes[i]}
	}
	return tree, nil
}

// yardrFiles lists the files under RepoLineDir at commit. A link or a file where
// it, flows or roles goes would read as a depot with none, so it is an error.
func yardrFiles(ctx context.Context, dir, commit string) ([]string, error) {
	list, err := git(ctx, dir, "ls-tree", "-r", "-z", "--name-only", commit, "--", RepoLineDir) // no slash, or a link is not listed
	files := strings.Split(string(list), "\x00")
	if i := slices.IndexFunc(files, func(f string) bool { return f == RepoLineDir || f == RepoFlowDir || f == RepoLineDir+"/roles" }); i >= 0 {
		err = fmt.Errorf("%s is a link or a file, and a git depot's must be a directory: commit the files there", files[i])
	}
	return files, err
}

// atOrUnder says files has p, or files in a directory p, whose read then fails.
func atOrUnder(files []string, p string) bool {
	return slices.ContainsFunc(files, func(f string) bool { return strings.HasPrefix(f+"/", p+"/") })
}

// lineStamp stamps a dir depot's line, using Lstat so a dangling manifest
// stays in front of its .flow files, and "" says there is no manifest.
func lineStamp(dir string) (string, error) {
	if _, err := os.Lstat(filepath.Join(dir, RepoLineFile)); errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	var stamp strings.Builder
	err := fs.WalkDir(os.DirFS(filepath.Join(dir, RepoLineDir)), ".", func(p string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		info, err := e.Info()
		if err == nil {
			fmt.Fprintf(&stamp, "%s\x00%d\x00%d\x00", p, info.ModTime().UnixNano(), info.Size())
		}
		return err
	})
	return stamp.String(), err
}

// RepoLines are the repository flows of the depots whose repository has a
// line, by depot and without the stage files: what a Seating and StageCaps
// follow besides the stored flows. A checkout that cannot be read is left out,
// as its beads' flows do not resolve either. The depots are read at once,
// since each may cost a git process.
func (s *Store) RepoLines(ctx context.Context) ([]RepoFlows, error) {
	depots, err := s.Depots(ctx)
	if err != nil {
		return nil, err
	}
	read := make([]RepoFlows, len(depots))
	var wg sync.WaitGroup
	for i, d := range depots {
		wg.Go(func() {
			if r, err := s.repos.load(ctx, d, ""); err == nil && r.Line {
				r.StageFiles = nil
				read[i] = *r
			}
		})
	}
	wg.Wait()
	return slices.DeleteFunc(read, func(r RepoFlows) bool { return !r.Line }), ctx.Err()
}

// linesOf are RepoLines by depot.
func linesOf(lines []RepoFlows) map[string]*RepoFlows {
	out := map[string]*RepoFlows{}
	for i := range lines {
		out[lines[i].Depot] = &lines[i]
	}
	return out
}

// arrivedByLine is GetBead's last step, err its error so far: who works a bead
// that came from another yard (arrivedWork) by its depot's own line, which git
// reads outside the transaction.
func (s *Store) arrivedByLine(ctx context.Context, b *Bead, err error) error {
	if err != nil || b.From() == nil || b.From().Arrived == nil || b.Group != nil {
		return err
	}
	repo, _ := s.repoFor(ctx, b.Depot, b.Type, PinnedFlow(b))
	if repo == nil || !repo.Line {
		return nil
	}
	return s.read(func(tx *bolt.Tx) error {
		routes, err := sortedRoutes(tx)
		if err != nil {
			return err
		}
		w, err := stageWork(tx, flowFor(tx, b, repo), routes, *b, b.Stage)
		b.From().Arrived = &w
		return err
	})
}
