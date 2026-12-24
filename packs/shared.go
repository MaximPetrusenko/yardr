package packs

import (
	_ "embed"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// sharedJSON names the files packs show that they do not hold. A pack is
// applied alone and may not read another pack's file, so each shows the file
// as its own; the repository holds it at the path on the left, under packs/ or,
// for a script whose tests are there, under contrib/, and the directories on
// the right show it under the same name. A change to the file is a change to
// every pack in its row; a pack whose file is to differ leaves the row and
// holds its own. It is a file of its own, with paths from the repository's
// root, so that a program that takes the packs from a checkout without yardr,
// such as the site's, reads the same table.
//
//go:embed shared.json
var sharedJSON []byte

var shared = func() (out map[string][]string) {
	if err := json.Unmarshal(sharedJSON, &out); err != nil {
		panic("packs/shared.json: " + err.Error())
	}
	return out
}()

// homes is, for each path under packs/ a pack shows a shared file at, where the
// repository holds it.
var homes = func() map[string]string {
	out := map[string]string{}
	for home, dirs := range shared {
		for _, dir := range dirs {
			out[strings.TrimPrefix(path.Join(dir, path.Base(home)), "packs/")] = home
		}
	}
	return out
}()

// tree is the packs' directory with every shared file at each path it is
// shown at. A file that stands at such a path itself is the one read.
type tree struct {
	packs, contrib fs.FS
}

// home is the file system and the path the file at name is read from.
func (t tree) home(name string) (fs.FS, string) {
	home, ok := homes[name]
	if !ok {
		return t.packs, name
	}
	if _, err := fs.Lstat(t.packs, name); !errors.Is(err, fs.ErrNotExist) {
		return t.packs, name
	}
	if script, ok := strings.CutPrefix(home, "contrib/"); ok {
		return t.contrib, script
	}
	return t.packs, strings.TrimPrefix(home, "packs/")
}

// Open opens the file or directory at name.
func (t tree) Open(name string) (fs.File, error) {
	if entries := t.list(name); entries != nil {
		return &dir{dirInfo(path.Base(name)), entries}, nil
	}
	fsys, at := t.home(name)
	return fsys.Open(at)
}

// ReadFile is the content of the file at name.
func (t tree) ReadFile(name string) ([]byte, error) {
	fsys, at := t.home(name)
	return fs.ReadFile(fsys, at)
}

// ReadDir is what the directory at name holds, sorted by name.
func (t tree) ReadDir(name string) ([]fs.DirEntry, error) {
	if entries := t.list(name); entries != nil {
		return entries, nil
	}
	return fs.ReadDir(t.packs, name)
}

// Lstat and ReadLink show a link in a checkout as the link it is, which the
// reader of a pack refuses.
func (t tree) Lstat(name string) (fs.FileInfo, error) {
	if t.list(name) != nil {
		return dirInfo(path.Base(name)), nil
	}
	fsys, at := t.home(name)
	return fs.Lstat(fsys, at)
}

func (t tree) ReadLink(name string) (string, error) { return fs.ReadLink(t.packs, name) }

// list is what the directory at name holds where shared files, or directories
// of nothing else, are among it, and nil for any other name.
func (t tree) list(name string) []fs.DirEntry {
	shown := map[string]fs.FileInfo{}
	for at := range homes {
		rest, under := strings.CutPrefix(at, name+"/")
		if !under {
			continue
		}
		child, _, deeper := strings.Cut(rest, "/")
		if deeper {
			shown[child] = dirInfo(child)
		} else if fsys, home := t.home(at); home != at {
			if info, err := fs.Stat(fsys, home); err == nil {
				shown[child] = info
			}
		}
	}
	if len(shown) == 0 {
		return nil
	}
	entries, err := fs.ReadDir(t.packs, name)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	for _, e := range entries {
		delete(shown, e.Name())
	}
	if len(shown) == 0 {
		return nil
	}
	for _, info := range shown {
		entries = append(entries, fs.FileInfoToDirEntry(info))
	}
	slices.SortFunc(entries, func(a, b fs.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
	return entries
}

// dirInfo describes a directory by its name, as an embedded one is described.
type dirInfo string

func (d dirInfo) Name() string     { return string(d) }
func (dirInfo) Size() int64        { return 0 }
func (dirInfo) Mode() fs.FileMode  { return fs.ModeDir | 0o555 }
func (dirInfo) ModTime() time.Time { return time.Time{} }
func (dirInfo) IsDir() bool        { return true }
func (dirInfo) Sys() any           { return nil }

// dir is an open directory that shows a shared file.
type dir struct {
	info    dirInfo
	entries []fs.DirEntry
}

func (d *dir) Stat() (fs.FileInfo, error) { return d.info, nil }
func (d *dir) Close() error               { return nil }
func (d *dir) Read([]byte) (int, error) {
	return 0, &fs.PathError{Op: "read", Path: d.info.Name(), Err: errors.New("is a directory")}
}

func (d *dir) ReadDir(n int) ([]fs.DirEntry, error) {
	if n > 0 && len(d.entries) == 0 {
		return nil, io.EOF
	}
	if n <= 0 || n > len(d.entries) {
		n = len(d.entries)
	}
	out := d.entries[:n:n]
	d.entries = d.entries[n:]
	return out, nil
}

// Checkout is the pack in dir with the files it shares, where dir is the
// directory of an embedded pack in a checkout of yardr or a link to one, and
// nil where it is not: any other directory holds all its files itself.
func Checkout(dir string) fs.FS {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return nil
	}
	root, name := filepath.Split(resolved)
	if _, err := os.Stat(filepath.Join(root, "packs.go")); err != nil || filepath.Base(root) != "packs" {
		return nil
	}
	if _, err := embedded.ReadDir(name); err != nil {
		return nil
	}
	sub, err := fs.Sub(tree{os.DirFS(root), os.DirFS(filepath.Join(root, "..", "contrib"))}, name)
	if err != nil {
		return nil
	}
	return sub
}
