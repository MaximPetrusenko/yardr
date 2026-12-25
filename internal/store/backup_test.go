package store_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/storetest"
)

// A backup is taken while the store serves, and opens as a store holding
// what was committed.
func TestBackupWhileServing(t *testing.T) {
	t.Parallel()
	s := storetest.New(t)
	ctx := context.Background()
	b, err := s.CreateBead(ctx, store.NewBead{Title: "kept"}, "me")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := s.SetSetting(ctx, store.BackupDirSetting, dir, "me"); err != nil {
		t.Fatal(err)
	}
	head, _ := s.Head(ctx)
	path := filepath.Join(dir, "backup.db")
	if err := os.WriteFile(path, []byte("old backup"), 0o600); err != nil {
		t.Fatal(err)
	}
	res, err := s.Backup(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if res.Path != path || res.Head != head || res.Bytes == 0 {
		t.Fatalf("backup result = %+v, head %d", res, head)
	}
	if st, err := os.Stat(path); err != nil || st.Size() != res.Bytes || st.Mode().Perm() != 0o600 {
		t.Fatalf("backup file: %v %v", st, err)
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(path), ".backup.db.tmp-*")); len(left) != 0 {
		t.Fatalf("temporary files left: %v", left)
	}
	// The store kept serving: a write after the backup is not in it.
	if _, err := s.CreateBead(ctx, store.NewBead{Title: "later"}, "me"); err != nil {
		t.Fatal(err)
	}
	copy := storetest.Open(t, path)
	got, err := copy.GetBead(ctx, b.ID)
	if err != nil || got.Title != "kept" {
		t.Fatalf("bead in backup = %+v, %v", got, err)
	}
	if bs, _ := copy.ListBeads(ctx, store.BeadFilter{}); len(bs) != 1 {
		t.Fatalf("backup holds %d beads, want 1", len(bs))
	}

	if _, err := s.Backup(ctx, "relative.db"); err == nil || !strings.Contains(err.Error(), "not absolute") {
		t.Fatalf("relative path: %v", err)
	}
}

// A backup is written in a directory of backups and nowhere else: its
// rename replaces what is at the path, which elsewhere may be a file of
// the operator's (a shell's rc file). A directory below backup_dir is not
// one, since a link there may lead anywhere, and a .. after a link in the
// path is not followed through it. The home's own is made where it is
// missing, and a backup_dir that is missing is not.
func TestBackupRefusesAPathOutsideTheBackups(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	s := storetest.NewIn(t, home)
	ctx := context.Background()
	backups, elsewhere := t.TempDir(), t.TempDir()
	if err := s.SetSetting(ctx, store.BackupDirSetting, backups, "me"); err != nil {
		t.Fatal(err)
	}
	rc := filepath.Join(elsewhere, ".bashrc")
	if err := os.WriteFile(rc, []byte("export PATH\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(backups, "below"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{rc, filepath.Join(backups, "below", "yard.db"), filepath.Join(backups, "..", filepath.Base(elsewhere), ".bashrc")} {
		if _, err := s.Backup(ctx, path); err == nil || !strings.Contains(err.Error(), "not in a directory of backups") {
			t.Errorf("backup to %s = %v, want it refused as outside the backups", path, err)
		}
	}
	if b, err := os.ReadFile(rc); err != nil || string(b) != "export PATH\n" {
		t.Errorf("the file outside the backups = %q, %v: want it untouched", b, err)
	}
	if _, err := s.Backup(ctx, filepath.Join(backups, "yard.db")); err != nil {
		t.Errorf("backup into backup_dir: %v", err)
	}

	sub := filepath.Join(elsewhere, "sub")
	if err := os.Mkdir(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(sub, filepath.Join(backups, "link")); err != nil {
		t.Fatal(err)
	}
	// Joined by hand: filepath.Join would take the link and its .. out of the
	// path before Backup saw them.
	kept := filepath.Join(backups, "escaped.db")
	if res, err := s.Backup(ctx, backups+"/link/../escaped.db"); err != nil || res.Path != kept {
		t.Errorf("backup to a path with .. after a link = %+v, %v: want it at %s", res, err, kept)
	}
	if _, err := os.Stat(kept); err != nil {
		t.Errorf("the backup in backup_dir: %v", err)
	}
	if _, err := os.Stat(filepath.Join(elsewhere, "escaped.db")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("beside the link's target = %v, want nothing written there", err)
	}

	own := filepath.Join(home, "backups")
	if _, err := s.Backup(ctx, filepath.Join(own, "yard.db")); err != nil {
		t.Errorf("backup into the home's missing backups: %v", err)
	}
	if st, err := os.Stat(own); err != nil || !st.IsDir() || st.Mode().Perm() != 0o700 {
		t.Errorf("the home's backups = %v, %v: want a directory of mode 0700", st, err)
	}
	gone := filepath.Join(t.TempDir(), "gone")
	if err := s.SetSetting(ctx, store.BackupDirSetting, gone, "me"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Backup(ctx, filepath.Join(gone, "yard.db")); err == nil || !strings.Contains(err.Error(), "no such file or directory") {
		t.Errorf("backup into a missing backup_dir = %v, want it refused", err)
	}
	if _, err := os.Stat(gone); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the missing backup_dir = %v, want it left unmade", err)
	}
}

// The dated copies of a directory are the files named as BackupName names
// one, oldest first, and nothing else that is there.
func TestDatedBackups(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	at := time.Date(2026, 10, 13, 14, 22, 33, 0, time.FixedZone("CEST", 2*3600))
	if got := store.BackupName(at); got != "yard-20261013T122233Z.db" {
		t.Fatalf("BackupName = %s", got)
	}
	for _, name := range []string{store.BackupName(at), store.BackupName(at.Add(-time.Hour)),
		"yard.db.before-the-move", "yard-20261013.db", "yard-20261313T122233Z.db", ".yard-20261013T122233Z.db.tmp-1", "yard-20261013T122233Z.db.bak",
		"20261013T122233Z.db"} {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	got, err := store.DatedBackups(dir)
	if err != nil || len(got) != 2 || !got[0].At.Equal(at.Add(-time.Hour)) || !got[1].At.Equal(at) ||
		got[1].Path != filepath.Join(dir, "yard-20261013T122233Z.db") {
		t.Fatalf("DatedBackups = %+v, %v", got, err)
	}
	if got, err := store.DatedBackups(filepath.Join(dir, "none")); err != nil || len(got) != 0 {
		t.Fatalf("a directory that is not there: %+v, %v", got, err)
	}
}

// The plan is the three settings as they are read: never unless asked,
// seven kept, in the home's backups.
func TestBackupPlanOf(t *testing.T) {
	t.Parallel()
	if p := store.BackupPlanOf(map[string]string{}, "/y"); p.Every != 0 || p.Keep != 7 || p.Dir != "/y/backups" {
		t.Fatalf("unset: %+v", p)
	}
	if p := store.BackupPlanOf(map[string]string{"backup_every": "0", "backup_keep": "3", "backup_dir": "/mnt/b"}, "/y"); p.Every != 0 || p.Keep != 3 || p.Dir != "/mnt/b" {
		t.Fatalf("0: %+v", p)
	}
	if p := store.BackupPlanOf(map[string]string{"backup_every": "1d"}, "/y"); p.Every != 24*time.Hour {
		t.Fatalf("1d: %+v", p)
	}
	if p := store.BackupPlanOf(map[string]string{"backup_dir": "/mnt/link/../b"}, "/y"); p.Dir != "/mnt/b" {
		t.Fatalf("a .. in backup_dir: %+v", p)
	}
	s := storetest.New(t)
	ctx := context.Background()
	for key, bad := range map[string]string{"backup_every": "daily", "backup_keep": "0", "backup_dir": "backups"} {
		if err := s.SetSetting(ctx, key, bad, "me"); err == nil {
			t.Errorf("%s=%s was taken", key, bad)
		}
	}
	for key, good := range map[string]string{"backup_every": "0", "backup_keep": "1", "backup_dir": "/mnt/b"} {
		if err := s.SetSetting(ctx, key, good, "me"); err != nil {
			t.Errorf("%s=%s: %v", key, good, err)
		}
	}
}
