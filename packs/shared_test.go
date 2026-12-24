package packs

import (
	"bytes"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

// The packs read as a plain file system, the shared files among their own
// (TestFS opens, lists and reads every one), and a pack's directory in a
// checkout is the same pack: the same files with the same content, a script
// executable, which an embedded file cannot say.
func TestEveryPackIsWholeInTheBinaryAndInACheckout(t *testing.T) {
	if err := fstest.TestFS(FS, "contributors/roles/builder.md", "design/scripts/merge-local", "google-docs/google-mint"); err != nil {
		t.Fatal(err)
	}
	entries, err := fs.ReadDir(FS, ".")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		dir := Checkout(e.Name())
		if dir == nil {
			t.Errorf("%s is not taken for a pack's directory in a checkout", e.Name())
			continue
		}
		whole, err := fs.Sub(FS, e.Name())
		if err != nil {
			t.Fatal(err)
		}
		files := 0
		for _, side := range []fs.FS{whole, dir} {
			err := fs.WalkDir(side, ".", func(p string, d fs.DirEntry, err error) error {
				if err != nil || d.IsDir() {
					return err
				}
				files++
				want, err := fs.ReadFile(whole, p)
				if err != nil {
					return err
				}
				got, err := fs.ReadFile(dir, p)
				if err != nil {
					return err
				}
				if !bytes.Equal(got, want) {
					t.Errorf("%s/%s in the checkout differs from the embedded one", e.Name(), p)
				}
				info, err := fs.Lstat(dir, p)
				if err != nil {
					return err
				}
				if path.Dir(p) == "scripts" && info.Mode().Perm()&0o111 == 0 {
					t.Errorf("%s/%s must be executable", e.Name(), p)
				}
				return nil
			})
			if err != nil {
				t.Errorf("%s: %v", e.Name(), err)
			}
		}
		if files == 0 {
			t.Errorf("%s holds no file", e.Name())
		}
	}
}

// A row of the table names a file that is there and packs that are there, are
// shown it by no other row, and do not hold it themselves: one that does is
// read in place of the shared file, so a change to the shared one would pass
// that pack by.
func TestNoPackHoldsAFileItIsShown(t *testing.T) {
	shownFrom := map[string]string{}
	for home, dirs := range shared {
		for _, dir := range dirs {
			at, ok := strings.CutPrefix(path.Join(dir, path.Base(home)), "packs/")
			if !ok {
				t.Errorf("shared.json shows %s in %s, which is no directory under packs/", home, dir)
				continue
			}
			// Of two rows, homes would keep a different one in each process.
			if other, twice := shownFrom[at]; twice {
				t.Errorf("shared.json shows both %s and %s at %s: take %s out of one row", other, home, at, dir)
			}
			shownFrom[at] = home
			name, _, _ := strings.Cut(at, "/")
			if _, err := embedded.ReadDir(name); err != nil {
				t.Errorf("shared.json shows %s at %s, and yardr embeds no pack %s", home, at, name)
			}
			if _, err := fs.Stat(embedded, at); err == nil {
				t.Errorf("packs/%s is read in place of %s, which shared.json shows there: delete it, or take %s out of the row if this pack's file is to differ", at, home, dir)
			}
			if _, err := fs.Stat(FS, at); err != nil {
				t.Errorf("shared.json shows %s at %s, and yardr embeds no such file: %v", home, at, err)
			}
		}
	}
}

// Only the packs' own directories are read with the files of others, by
// whatever name they are reached.
func TestCheckoutIsAPacksDirectoryAndNoOther(t *testing.T) {
	bare := filepath.Join(t.TempDir(), "packs", "design")
	if err := os.MkdirAll(bare, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{"template", "testdata", ".", "../contrib/demo-line", bare} {
		if Checkout(dir) != nil {
			t.Errorf("%s is taken for a pack that yardr embeds", dir)
		}
	}
	design, err := filepath.Abs("design")
	if err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "mine")
	if err := os.Symlink(design, link); err != nil {
		t.Fatal(err)
	}
	fsys := Checkout(link)
	if fsys == nil {
		t.Fatal("a link to a pack's directory is not taken for the pack")
	}
	if _, err := fs.Stat(fsys, "roles/builder.md"); err != nil {
		t.Errorf("through a link: %v", err)
	}
}
