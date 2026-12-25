package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"yardr.dev/yardr/internal/config"
	"yardr.dev/yardr/internal/rpc"
	"yardr.dev/yardr/internal/scripttest"
	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/storetest"
	"yardr.dev/yardr/internal/version"
)

// scriptSource is the path in the checkout of the source named name.
func scriptSource(t *testing.T, name string) string {
	t.Helper()
	for _, rel := range upgradeScriptSources {
		if filepath.Base(rel) == name {
			return rel
		}
	}
	t.Fatalf("no script source is named %s", name)
	return ""
}

// scriptsCheckout is a depot checkout whose HEAD holds these scripts, by name,
// at the paths the upgrade reads them from.
func scriptsCheckout(t *testing.T, bodies map[string]string) string {
	t.Helper()
	dir := scripttest.SeedEmptyRepo(t)
	commitScripts(t, dir, bodies)
	return dir
}

// commitScripts writes these scripts, by name, into the checkout at the paths
// the upgrade reads them from, commits them, and returns the commit as the
// upgrade names it.
func commitScripts(t *testing.T, checkout string, bodies map[string]string) string {
	t.Helper()
	for name, body := range bodies {
		path := filepath.Join(checkout, filepath.FromSlash(scriptSource(t, name)))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return commitAll(t, checkout)
}

// commitAll commits everything in the checkout and returns the commit as the
// upgrade names it.
func commitAll(t *testing.T, checkout string) string {
	t.Helper()
	scripttest.Git(t, checkout, "add", "-A")
	scripttest.Git(t, checkout, "commit", "-q", "--allow-empty", "-m", "scripts")
	out, err := gitBytes(context.Background(), checkout, nil, "log", "-1", "--format=%h")
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(out))
}

// scriptsHome is a yard's home whose scripts directory holds these, by name.
// They are not executable, so that a replacement which makes them so shows.
func scriptsHome(t *testing.T, bodies map[string]string) string {
	t.Helper()
	home := t.TempDir()
	dir := filepath.Join(home, "scripts")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range bodies {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return home
}

func scriptText(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func scriptStat(t *testing.T, path string) os.FileInfo {
	t.Helper()
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return fi
}

// scriptFiles are the names in a yard's scripts directory, to see that a run
// left nothing but what it should.
func scriptFiles(t *testing.T, home string) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(home, "scripts"))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func wantFiles(t *testing.T, home string, want ...string) {
	t.Helper()
	if got := scriptFiles(t, home); strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("%s/scripts holds %v, want %v", home, got, want)
	}
}

const (
	scriptOlder = "#!/bin/sh\necho older\n"
	scriptOld   = "#!/bin/sh\necho old\n"
	scriptNew   = "#!/bin/sh\necho new\n"
	scriptBroke = "#!/bin/sh\nif true; then\n  echo unfinished\n"
)

// A script whose bytes are the checkout's is left alone: the same file, not
// rewritten with the same bytes, and no copy kept of what did not change.
func TestUpgradeScriptsEqualIsUntouched(t *testing.T) {
	t.Parallel()
	checkout := scriptsCheckout(t, map[string]string{"merge-local": scriptNew})
	home := scriptsHome(t, map[string]string{"merge-local": scriptNew})
	live := filepath.Join(home, "scripts", "merge-local")
	before := scriptStat(t, live)

	var warn strings.Builder
	s := upgradeScriptsInstall(context.Background(), checkout, []string{home}, nil, &warn)

	after := scriptStat(t, live)
	if !os.SameFile(before, after) || !after.ModTime().Equal(before.ModTime()) || after.Mode().Perm() != 0o644 {
		t.Fatalf("the equal script was rewritten: %v -> %v", before, after)
	}
	wantFiles(t, home, "merge-local")
	if got := s.summary(); got != "current" || len(s.replaced) != 0 || warn.Len() != 0 {
		t.Fatalf("summary %q, replaced %v, warned %q; want current, none, nothing", got, s.replaced, warn.String())
	}
}

// A script that differs is replaced by a new file, mode 0755, with the old
// bytes kept as name.previous. The old file itself is not written to: a
// landing that is running holds it open and sh reads it as it goes.
func TestUpgradeScriptsDifferingIsReplaced(t *testing.T) {
	t.Parallel()
	checkout := scriptsCheckout(t, map[string]string{"merge-local": scriptNew})
	home := scriptsHome(t, map[string]string{"merge-local": scriptOld})
	live := filepath.Join(home, "scripts", "merge-local")
	running, err := os.Open(live)
	if err != nil {
		t.Fatal(err)
	}
	defer running.Close()
	before := scriptStat(t, live)
	// An edit nobody committed, in the file and in the index, reaches no yard.
	source := filepath.Join(checkout, filepath.FromSlash(scriptSource(t, "merge-local")))
	if err := os.WriteFile(source, []byte("#!/bin/sh\necho staged\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	scripttest.Git(t, checkout, "add", "-A")
	if err := os.WriteFile(source, []byte("#!/bin/sh\necho dirty\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	var warn strings.Builder
	s := upgradeScriptsInstall(context.Background(), checkout, []string{home}, nil, &warn)

	after := scriptStat(t, live)
	if got := scriptText(t, live); got != scriptNew {
		t.Fatalf("merge-local = %q, want the checkout's", got)
	}
	if after.Mode().Perm() != 0o755 {
		t.Fatalf("mode = %v, want 0755", after.Mode().Perm())
	}
	if os.SameFile(before, after) {
		t.Fatalf("merge-local is the same file: it was written in place")
	}
	if got := scriptText(t, live+".previous"); got != scriptOld {
		t.Fatalf("merge-local.previous = %q, want the replaced bytes", got)
	}
	if old, err := io.ReadAll(running); err != nil || string(old) != scriptOld {
		t.Fatalf("the open file now reads %q, %v: the running landing's script changed under it", old, err)
	}
	wantFiles(t, home, "merge-local", "merge-local.previous")
	if got := s.summary(); got != "merge-local refreshed" || warn.Len() != 0 {
		t.Fatalf("summary %q, warned %q", got, warn.String())
	}
	t.Run("line copies", testUpgradeScriptsLineCopies)
}

// Only a script the yard already has is refreshed: one it lacks is not
// added, and a home with no scripts directory does not get one.
func TestUpgradeScriptsAbsentIsNotAdded(t *testing.T) {
	t.Parallel()
	checkout := scriptsCheckout(t, map[string]string{
		"merge-local":     scriptNew,
		"integrate-train": scriptNew,
		"deploy-dokku":    scriptNew,
	})
	partial := scriptsHome(t, map[string]string{"integrate-train": scriptOld})
	bare := t.TempDir()

	var warn strings.Builder
	s := upgradeScriptsInstall(context.Background(), checkout, []string{partial, bare}, nil, &warn)

	wantFiles(t, partial, "integrate-train", "integrate-train.previous")
	if _, err := os.Stat(filepath.Join(bare, "scripts")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a home with no scripts directory got one: %v", err)
	}
	if got := s.summary(); got != "integrate-train refreshed" || warn.Len() != 0 {
		t.Fatalf("summary %q, warned %q", got, warn.String())
	}
}

// A script the yard lacks is added where one of its groups runs it: the
// group's cmd names <home>/scripts/<name>, and adding the group was the
// consent. The script is added executable with no .previous, a group that
// runs another path adds nothing, and a rollback removes what was added.
func TestUpgradeScriptsGroupRunsIsAdded(t *testing.T) {
	t.Parallel()
	user, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	tildeHome := filepath.Join(user, ".yardr")
	tilde := filepath.Join(tildeHome, "scripts", "take-branch")
	for _, tc := range []struct {
		runner      string
		cmd         any
		runs, maybe bool
	}{
		{"exec", "~/.yardr/scripts/take-branch", true, false},
		{"exec", "  ~/.yardr/scripts/take-branch --depot yardr", true, false},
		{"exec", "~/.yardr/scripts/./take-branch", true, false},
		{"exec", "YARDR_LAND=squash A='x y' ~/.yardr/scripts/take-branch", true, false},
		{"exec", "YARDR_LAND=~/.yardr/scripts/take-branch /bin/true", false, false},
		{"exec", "~/.yardr/scripts/take-branch.sh", false, false},
		{"exec", "sh ~/.yardr/scripts/take-branch", false, false},
		{"exec", "~/other/scripts/take-branch", false, false},
		{"exec", `"$SCRIPT" --depot yardr`, false, true},
		{"exec", "A=b $HOME/.yardr/scripts/take-branch", false, true},
		{"exec", "`command -v take-branch`", false, true},
		{"exec", "/bin/true $SCRIPT", false, false},
		{"exec", "", false, false},
		{"exec", []string{"~/.yardr/scripts/take-branch"}, false, false},
		{"herdr", "~/.yardr/scripts/take-branch", false, false},
	} {
		groups := []store.Group{{Name: "g", Runner: tc.runner, Config: map[string]any{"cmd": tc.cmd}}}
		if runs, maybe := upgradeGroupsRun(groups, tilde); runs != tc.runs || maybe != tc.maybe {
			t.Errorf("%s cmd %q runs take-branch = %v, %v, want %v, %v", tc.runner, tc.cmd, runs, maybe, tc.runs, tc.maybe)
		}
	}
	// Another path to the same file is the same script.
	linked := filepath.Join(t.TempDir(), "linked")
	dir := scriptsHome(t, map[string]string{"take-branch": scriptNew})
	if err := os.Symlink(dir, linked); err != nil {
		t.Fatal(err)
	}
	groups := []store.Group{{Name: "g", Runner: "exec", Config: map[string]any{"cmd": filepath.Join(linked, "scripts", "take-branch")}}}
	if runs, _ := upgradeGroupsRun(groups, filepath.Join(dir, "scripts", "take-branch")); !runs {
		t.Error("a path through a link does not run the script")
	}

	checkout := scriptsCheckout(t, map[string]string{
		"take-branch": scriptNew,
		"merge-local": scriptNew,
		"pr-train":    scriptNew,
	})
	// The README's cmd begins with a literal ~, which is this machine's
	// home and not the test's, so the group names the home's own path.
	home := t.TempDir()
	other := scriptsHome(t, map[string]string{"pr-train": scriptOld})
	// An executable named by a variable adds nothing: which script it is,
	// nobody can say.
	groupsOf := func(h string) ([]store.Group, bool) {
		switch h {
		case home:
			return []store.Group{
				{Name: "byhand", Runner: "manual", Config: map[string]any{"wait": "1d"}},
				{Name: "take-branch", Runner: "exec", Config: map[string]any{"cmd": "YARDR_DEPOT=r " + filepath.Join(home, "scripts", "take-branch")}},
				{Name: "assembly", Runner: "exec", Config: map[string]any{"cmd": "/elsewhere/merge-local --squash"}},
				{Name: "any", Runner: "exec", Config: map[string]any{"cmd": `"$SCRIPT"`}},
			}, true
		case other:
			return []store.Group{{Name: "train", Runner: "exec", Config: map[string]any{"cmd": filepath.Join(other, "scripts", "..", "scripts", "take-branch") + " --x"}}}, true
		}
		return nil, true
	}

	var warn strings.Builder
	s := upgradeScriptsInstall(context.Background(), checkout, []string{home, other}, groupsOf, &warn)

	wantFiles(t, home, "take-branch")
	wantFiles(t, other, "pr-train", "pr-train.previous", "take-branch")
	for _, h := range []string{home, other} {
		path := filepath.Join(h, "scripts", "take-branch")
		if got := scriptText(t, path); got != scriptNew {
			t.Fatalf("%s = %q, want the checkout's bytes", path, got)
		}
		if mode := scriptStat(t, path).Mode().Perm(); mode != 0o755 {
			t.Fatalf("%s mode = %v, want 0755", path, mode)
		}
	}
	if fi := scriptStat(t, filepath.Join(home, "scripts")); fi.Mode().Perm() != 0o755 {
		t.Fatalf("scripts directory mode = %v, want 0755", fi.Mode().Perm())
	}
	if got := s.summary(); got != "take-branch added, pr-train refreshed" || warn.Len() != 0 {
		t.Fatalf("summary %q, warned %q", got, warn.String())
	}
	if got := strings.Join(s.names(), ","); got != "pr-train" {
		t.Fatalf("names %q, want only the refreshed pr-train", got)
	}

	names := s.putBack(&warn)

	if strings.Join(names, ",") != "pr-train,take-branch" || warn.Len() != 0 {
		t.Fatalf("put back %v, warned %q", names, warn.String())
	}
	wantFiles(t, home)
	wantFiles(t, other, "pr-train")
	if got := scriptText(t, filepath.Join(other, "scripts", "pr-train")); got != scriptOld {
		t.Fatalf("pr-train = %q, want the old bytes", got)
	}
}

// A checkout without a script has nothing to give: the yard's copy is kept
// as it is and nothing is said, since not every depot is a full yardr tree.
func TestUpgradeScriptsMissingFromTheCheckout(t *testing.T) {
	t.Parallel()
	checkout := scriptsCheckout(t, nil)
	home := scriptsHome(t, map[string]string{"merge-local": scriptOld})

	var warn strings.Builder
	s := upgradeScriptsInstall(context.Background(), checkout, []string{home}, nil, &warn)

	if got := scriptText(t, filepath.Join(home, "scripts", "merge-local")); got != scriptOld {
		t.Fatalf("merge-local = %q, want it kept", got)
	}
	wantFiles(t, home, "merge-local")
	if got := s.summary(); got != "current" || warn.Len() != 0 {
		t.Fatalf("summary %q, warned %q", got, warn.String())
	}
}

// A new file that the shell refuses is not installed: the yard's script is
// kept as it was (the same file, no copy, no stray temporary), the script is
// named with the shell's words, and the others are refreshed all the same.
func TestUpgradeScriptsSyntaxErrorIsKept(t *testing.T) {
	t.Parallel()
	checkout := scriptsCheckout(t, map[string]string{"merge-local": scriptBroke, "pr-merge": scriptNew})
	home := scriptsHome(t, map[string]string{"merge-local": scriptOld, "pr-merge": scriptOld})
	live := filepath.Join(home, "scripts", "merge-local")
	before := scriptStat(t, live)
	// A line's copy of it, unedited: the checkout had these bytes.
	commitScripts(t, checkout, map[string]string{"merge-local": scriptOld})
	commitScripts(t, checkout, map[string]string{"merge-local": scriptBroke})
	packsCopy(t, home, "starter", "merge-local", scriptOld)
	lineCopy := filepath.Join(home, "packs", "starter", "scripts", "merge-local")

	var warn strings.Builder
	s := upgradeScriptsInstall(context.Background(), checkout, []string{home}, nil, &warn)

	if got := scriptText(t, live); got != scriptOld || !os.SameFile(before, scriptStat(t, live)) {
		t.Fatalf("merge-local = %q: the script that fails sh -n replaced the yard's", got)
	}
	if _, err := os.Stat(lineCopy + ".previous"); scriptText(t, lineCopy) != scriptOld || !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the line's copy = %q, its .previous %v: the script that fails sh -n replaced it", scriptText(t, lineCopy), err)
	}
	if !strings.Contains(warn.String(), lineCopy+" was not refreshed") {
		t.Fatalf("the warnings do not name the line's copy:\n%s", warn.String())
	}
	wantFiles(t, home, "merge-local", "pr-merge", "pr-merge.previous")
	// The shell's own words differ by shell (bash says "syntax error", dash
	// "Syntax error"), so the case is not part of what is asked.
	for _, want := range []string{live, "kept as it is", "sh -n", "syntax error"} {
		if !strings.Contains(strings.ToLower(warn.String()), strings.ToLower(want)) {
			t.Fatalf("the warning lacks %q:\n%s", want, warn.String())
		}
	}
	if got := s.summary(); got != "pr-merge refreshed" {
		t.Fatalf("summary %q, want the one that was refreshed", got)
	}

	// Where nothing could be refreshed the line does not say "current", and
	// does not end in "refreshed", which merge-local would read names from.
	only := scriptsHome(t, map[string]string{"merge-local": scriptOld})
	got := upgradeScriptsInstall(context.Background(), checkout, []string{only}, nil, io.Discard).summary()
	if got != "kept as they were, see the warnings above" || strings.HasSuffix(got, " refreshed") {
		t.Fatalf("summary %q, want the one that says they were kept", got)
	}
}

// A script that cannot be read, in the yard or in the checkout, is kept as it
// is and said, and the upgrade goes on to the others. A directory stands in
// for the file that cannot be read.
func TestUpgradeScriptsUnreadableIsKept(t *testing.T) {
	t.Parallel()
	checkout := scriptsCheckout(t, map[string]string{"merge-local": scriptNew, "pr-merge": scriptNew})
	home := scriptsHome(t, map[string]string{"pr-merge": scriptOld, "integrate-train": scriptOld, "pr-train": scriptOld})

	// The yard's merge-local is a directory, and the checkout's pr-train too.
	if err := os.Mkdir(filepath.Join(home, "scripts", "merge-local"), 0o755); err != nil {
		t.Fatal(err)
	}
	held := filepath.Join(checkout, filepath.FromSlash(scriptSource(t, "pr-train")))
	if err := os.MkdirAll(held, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(held, "file"), []byte("in it\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	commitAll(t, checkout)

	var warn strings.Builder
	s := upgradeScriptsInstall(context.Background(), checkout, []string{home}, nil, &warn)

	for _, want := range []string{filepath.Join(home, "scripts", "merge-local") + " could not be read", scriptSource(t, "pr-train") + " in " + checkout + " could not be read"} {
		if !strings.Contains(warn.String(), want) {
			t.Fatalf("the warnings lack %q:\n%s", want, warn.String())
		}
	}
	if fi := scriptStat(t, filepath.Join(home, "scripts", "merge-local")); !fi.IsDir() {
		t.Fatalf("the yard's merge-local is no longer what it was: %v", fi.Mode())
	}
	if got := scriptText(t, filepath.Join(home, "scripts", "pr-train")); got != scriptOld {
		t.Fatalf("pr-train = %q, want the yard's kept", got)
	}
	if got := s.summary(); got != "pr-merge refreshed" {
		t.Fatalf("summary %q, want the one script that could be refreshed", got)
	}
	t.Run("checkout git failures", testUpgradeScriptsKeepsCopiesWhereGitFails)
}

// The new file is 0755 whatever the umask of the process that upgrades, as
// install(1), which the docs have the operator use, leaves it. The umask is
// the process's, so this test does not run beside the others.
func TestUpgradeScriptsModeIgnoresUmask(t *testing.T) {
	was := syscall.Umask(0o077)
	t.Cleanup(func() { syscall.Umask(was) })
	checkout := scriptsCheckout(t, map[string]string{"merge-local": scriptNew})
	home := scriptsHome(t, map[string]string{"merge-local": scriptOld})

	upgradeScriptsInstall(context.Background(), checkout, []string{home}, nil, io.Discard)

	if mode := scriptStat(t, filepath.Join(home, "scripts", "merge-local")).Mode().Perm(); mode != 0o755 {
		t.Fatalf("mode = %v under umask 077, want 0755", mode)
	}
}

// A rollback puts back each script the run replaced, the old bytes in the old
// mode, and the copy it came from is spent.
func TestUpgradeScriptsRollbackPutsBack(t *testing.T) {
	t.Parallel()
	checkout := scriptsCheckout(t, map[string]string{"merge-local": scriptOld, "pr-train": scriptNew})
	commitScripts(t, checkout, map[string]string{"merge-local": scriptNew})
	home := scriptsHome(t, map[string]string{"merge-local": scriptOld, "pr-train": scriptOld, "pr-merge": scriptOld})
	packsCopy(t, home, "starter", "merge-local", scriptOld)
	lineCopy := filepath.Join(home, "packs", "starter", "scripts", "merge-local")
	s := upgradeScriptsInstall(context.Background(), checkout, []string{home}, nil, io.Discard)
	if got := s.summary(); got != "merge-local, pr-train refreshed" {
		t.Fatalf("summary %q", got)
	}
	if got := scriptText(t, lineCopy); got != scriptNew {
		t.Fatalf("the line's copy = %q, want the checkout's", got)
	}

	var warn strings.Builder
	names := s.putBack(&warn)

	if strings.Join(names, ",") != "merge-local,pr-train,packs/starter/scripts/merge-local" || warn.Len() != 0 {
		t.Fatalf("put back %v, warned %q", names, warn.String())
	}
	if _, err := os.Stat(lineCopy + ".previous"); scriptText(t, lineCopy) != scriptOld || !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the line's copy = %q, its .previous %v: want the old bytes back and the copy spent", scriptText(t, lineCopy), err)
	}
	for _, name := range []string{"merge-local", "pr-train", "pr-merge"} {
		path := filepath.Join(home, "scripts", name)
		if got := scriptText(t, path); got != scriptOld {
			t.Fatalf("%s = %q, want the old bytes", name, got)
		}
		if mode := scriptStat(t, path).Mode().Perm(); mode != 0o644 {
			t.Fatalf("%s mode = %v, want the old 0644", name, mode)
		}
	}
	wantFiles(t, home, "merge-local", "pr-merge", "pr-train")
}

// A script whose copy has gone cannot be put back: it is said, with where
// the old bytes were, and the ones that can be still are.
func TestUpgradeScriptsPutBackWithoutTheCopy(t *testing.T) {
	t.Parallel()
	checkout := scriptsCheckout(t, map[string]string{"merge-local": scriptNew, "pr-train": scriptNew})
	home := scriptsHome(t, map[string]string{"merge-local": scriptOld, "pr-train": scriptOld})
	s := upgradeScriptsInstall(context.Background(), checkout, []string{home}, nil, io.Discard)
	if err := os.Remove(filepath.Join(home, "scripts", "merge-local.previous")); err != nil {
		t.Fatal(err)
	}

	var warn strings.Builder
	names := s.putBack(&warn)

	if strings.Join(names, ",") != "pr-train" {
		t.Fatalf("put back %v, want only pr-train", names)
	}
	if !strings.Contains(warn.String(), filepath.Join(home, "scripts", "merge-local")) || !strings.Contains(warn.String(), "merge-local.previous") {
		t.Fatalf("the warning does not name the script and its copy:\n%s", warn.String())
	}
}

// Every covered yard has its own scripts directory refreshed: each that has
// the script, once the name is told, and none that lacks it.
func TestUpgradeScriptsEveryCoveredYard(t *testing.T) {
	t.Parallel()
	checkout := scriptsCheckout(t, map[string]string{"merge-local": scriptNew})
	first := scriptsHome(t, map[string]string{"merge-local": scriptOld})
	second := scriptsHome(t, map[string]string{"merge-local": scriptOld + "# the second yard's\n"})
	third := scriptsHome(t, nil)

	s := upgradeScriptsInstall(context.Background(), checkout, []string{first, second, third}, nil, io.Discard)

	for _, home := range []string{first, second} {
		if got := scriptText(t, filepath.Join(home, "scripts", "merge-local")); got != scriptNew {
			t.Fatalf("%s: merge-local = %q, want the checkout's", home, got)
		}
	}
	wantFiles(t, third)
	if got := s.summary(); got != "merge-local refreshed" || len(s.replaced) != 2 {
		t.Fatalf("summary %q, %d replaced; want the name once and two replaced", got, len(s.replaced))
	}
	if names := s.putBack(io.Discard); len(names) != 1 {
		t.Fatalf("put back %v, want the name once", names)
	}
	if got := scriptText(t, filepath.Join(second, "scripts", "merge-local")); got != scriptOld+"# the second yard's\n" {
		t.Fatalf("the second yard's merge-local = %q, want its own bytes back", got)
	}
}

// The copy is one generation, overwritten each time: after a second refresh
// it holds what the second replaced, not the first's.
func TestUpgradeScriptsPreviousIsOneGeneration(t *testing.T) {
	t.Parallel()
	home := scriptsHome(t, map[string]string{"merge-local": scriptOld})
	live := filepath.Join(home, "scripts", "merge-local")
	for _, body := range []string{"#!/bin/sh\necho two\n", "#!/bin/sh\necho three\n"} {
		checkout := scriptsCheckout(t, map[string]string{"merge-local": body})
		upgradeScriptsInstall(context.Background(), checkout, []string{home}, nil, io.Discard)
	}
	if got := scriptText(t, live); got != "#!/bin/sh\necho three\n" {
		t.Fatalf("merge-local = %q", got)
	}
	if got := scriptText(t, live+".previous"); got != "#!/bin/sh\necho two\n" {
		t.Fatalf("merge-local.previous = %q, want only the last generation", got)
	}
}

// A temporary left by a run that died is replaced, not written through: here
// it is a link to a file that must stay as it is.
func TestUpgradeScriptsLeftoverIsNotWrittenThrough(t *testing.T) {
	t.Parallel()
	checkout := scriptsCheckout(t, map[string]string{"merge-local": scriptNew})
	home := scriptsHome(t, map[string]string{"merge-local": scriptOld})
	elsewhere := filepath.Join(t.TempDir(), "elsewhere")
	if err := os.WriteFile(elsewhere, []byte("keep me\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, filepath.Join(home, "scripts", ".merge-local.new")); err != nil {
		t.Fatal(err)
	}

	upgradeScriptsInstall(context.Background(), checkout, []string{home}, nil, io.Discard)

	if got := scriptText(t, elsewhere); got != "keep me\n" {
		t.Fatalf("the link's target now reads %q", got)
	}
	if got := scriptText(t, filepath.Join(home, "scripts", "merge-local")); got != scriptNew {
		t.Fatalf("merge-local = %q, want the checkout's", got)
	}
	wantFiles(t, home, "merge-local", "merge-local.previous")
}

// Every source is a file of this tree, so a typo in the list cannot leave a
// script that is never refreshed. The test reads only that the file is
// there; a moved or removed source then fails when that source's row selects
// this package, or when the test gate selects the whole suite.
func TestUpgradeScriptSourcesAreInTheTree(t *testing.T) {
	t.Parallel()
	seen := map[string]bool{}
	for _, rel := range upgradeScriptSources {
		if fi, err := os.Stat(filepath.Join("..", "..", filepath.FromSlash(rel))); err != nil || !fi.Mode().IsRegular() {
			t.Errorf("%s is not a file of this tree: %v", rel, err)
		}
		if name := filepath.Base(rel); seen[name] {
			t.Errorf("two sources install as %s", name)
		} else {
			seen[name] = true
		}
	}
}

// upgradeScene is a yard that can be upgraded with nothing started or built:
// a depot checkout holding the new scripts, a yard script directory holding
// the old, and every outward step of the run stood in for. The "binary" it
// runs from and the one a build writes are copies of the test's own, the one
// file the run reads the build of; the gate's answer is the test's.
type upgradeScene struct {
	a        *app
	home     string
	st       store.API
	self     string // the test binary, which a build writes
	target   string // the binary the yard runs from, which the install replaces
	scripts  string // the yard's merge-local
	previous string // its copy
	// gate answers the installed binary's --check: nil passes.
	gate func() error
}

// build stands in for go build: it writes the test binary where it is asked.
func (sc *upgradeScene) build(_ context.Context, _, file string) (string, error) {
	return "", copyFile(sc.self, file)
}

func newUpgradeScene(t *testing.T) *upgradeScene {
	t.Helper()
	ctx := context.Background()
	home, st, mk := upgradeYard(t)
	if err := st.SetSetting(ctx, store.OperatorSetting, "jo", "jo"); err != nil {
		t.Fatal(err)
	}
	// The scene's store is in its own temp dir while the run backs up into
	// the yard home's, as the daemon does; the store writes a backup only
	// in its directories of them, so the home's is named. The store stays
	// out of the home on purpose: the rollback path opens the home's store
	// file itself, which must not be this open one.
	if err := st.SetSetting(ctx, store.BackupDirSetting, filepath.Join(home, "backups"), "jo"); err != nil {
		t.Fatal(err)
	}
	checkout := scriptsCheckout(t, map[string]string{"merge-local": scriptNew})
	if err := st.PutDepot(ctx, store.Depot{Name: "yardr", Path: checkout}, "jo"); err != nil {
		t.Fatal(err)
	}
	// The yard runs from a copy of the test binary, by its resolved path.
	target := filepath.Join(realTempDir(t), "yardr")
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := copyFile(self, target); err != nil {
		t.Fatal(err)
	}
	stub(t, &upgradeExecutable, func() (string, error) { return target, nil })
	stub(t, &lookPath, func(string) (string, error) { return "/bin/go", nil })
	// Nothing is signed unless a test says so: the scene sets no identity
	// and is not darwin.
	stub(t, &upgradeCodesign, func(context.Context, string, string) (string, error) {
		t.Error("upgradeCodesign called with no identity set, or off darwin")
		return "", nil
	})
	// No login service names another yard, and none restarts a view.
	stub(t, &goos, "linux")
	stub(t, &serviceDir, func() (string, error) { return t.TempDir(), nil })
	// The server answers, so none is started and none is stopped for real.
	stub(t, &serverRunning, func(context.Context, *config.Config) bool { return true })
	stub(t, &upgradeServerStart, func(context.Context, *config.Config) error { return nil })
	stub(t, &upgradeServerStop, func(*config.Config) error { return nil })
	stub(t, &upgradeStopDaemon, func(*config.Config, time.Duration) (int, error) { return 0, nil })

	sc := &upgradeScene{a: mk(), home: home, st: st, self: self, target: target, scripts: filepath.Join(home, "scripts", "merge-local")}
	sc.previous = sc.scripts + ".previous"
	stub(t, &upgradeGoBuild, sc.build)
	// The scene's build is newer than what runs, so the install's guard
	// passes unless a test names other builds.
	now := time.Now()
	stub(t, &upgradeCurrentBuild, func() version.Build {
		return version.Build{Revision: "bbbbbbbbbbbb", Time: now}
	})
	stub(t, &upgradeReadBuild, func(string) (version.Build, error) {
		return version.Build{Revision: "cccccccccccc", Time: now.Add(time.Hour)}, nil
	})
	if err := os.MkdirAll(filepath.Dir(sc.scripts), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sc.scripts, []byte(scriptOld), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(sc.scripts, 0o755); err != nil {
		t.Fatal(err)
	}
	stub(t, &upgradeRunInstalled, func(_ context.Context, _, _ string, args ...string) (string, error) {
		if sc.gate == nil {
			return "", nil
		}
		if err := sc.gate(); err != nil {
			return "server    fail: " + err.Error(), err
		}
		return "", nil
	})
	return sc
}

// upgrade runs yardr upgrade as the operator on the scene's yard, with more
// flags if given. The gate's bound starts before the install, so a run that
// must pass leaves it at its default; one that must fail gives it a short one,
// since a failing check is only judged at the bound.
func (sc *upgradeScene) upgrade(t *testing.T, flags ...string) (string, error) {
	t.Helper()
	return run(t, sc.a.rootCmd(), append([]string{"--actor", "jo", "upgrade", "--from", "yardr"}, flags...)...)
}

// The upgrade refreshes scripts and signs only when configured; failed
// signing puts the previous binary back before the gates come down.
func TestUpgradeRunRefreshesScripts(t *testing.T) {
	t.Run("refreshes scripts", func(t *testing.T) { testUpgradeRunRefreshesScripts(t) })
	t.Run("adds a script run by another covered yard", func(t *testing.T) {
		sc := newUpgradeScene(t)
		ctx := context.Background()
		depot, err := sc.st.GetDepot(ctx, "yardr")
		if err != nil {
			t.Fatal(err)
		}
		source := filepath.Join(depot.Path, "contrib", "byhand", "take-branch")
		if err := os.MkdirAll(filepath.Dir(source), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(source, []byte(scriptNew), 0o755); err != nil {
			t.Fatal(err)
		}
		commitAll(t, depot.Path)

		otherHome := newHomeDir(t)
		if err := os.MkdirAll(otherHome, 0o700); err != nil {
			t.Fatal(err)
		}
		otherAPI, otherStore := storetest.NewOwnedIn(t, otherHome)
		testYard(t, otherAPI, otherHome)
		if err := otherAPI.PutGroup(ctx, store.Group{
			Name: "take-branch", Runner: "exec",
			Config: map[string]any{"cmd": "YARDR_DEPOT=yardr " + filepath.Join(otherHome, "scripts", "take-branch")},
		}, "jo"); err != nil {
			t.Fatal(err)
		}
		listener, err := net.Listen("unix", config.At(otherHome).Socket())
		if err != nil {
			t.Fatal(err)
		}
		server := &http.Server{Handler: rpc.Handler(otherStore, nil), ConnContext: rpc.ConnContext}
		go func() { _ = server.Serve(listener) }()
		t.Cleanup(func() { _ = server.Close() })

		services := t.TempDir()
		stub(t, &serviceDir, func() (string, error) { return services, nil })
		unit := fmt.Sprintf("[Service]\nExecStart=%s daemon\nWorkingDirectory=%s\n", sc.target, otherHome)
		if err := os.WriteFile(filepath.Join(services, "yardr-daemon-other.service"), []byte(unit), 0o644); err != nil {
			t.Fatal(err)
		}

		out, err := sc.upgrade(t)
		if err != nil {
			t.Fatalf("upgrade: %v\n%s", err, out)
		}
		want := "scripts    take-branch added, merge-local refreshed"
		if !strings.Contains(out, want+"\n") {
			t.Fatalf("scripts line lacks %q:\n%s", want, out)
		}
		live := filepath.Join(otherHome, "scripts", "take-branch")
		if got := scriptText(t, live); got != scriptNew {
			t.Fatalf("take-branch = %q, want the checkout's", got)
		}
		if mode := scriptStat(t, live).Mode().Perm(); mode != 0o755 {
			t.Fatalf("take-branch mode = %v, want 0755", mode)
		}
		if _, err := os.Stat(live + ".previous"); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("new take-branch has a previous copy: %v", err)
		}
	})
	t.Run("prints stale pack copies", func(t *testing.T) { testUpgradeRunPrintsStalePackCopies(t) })
	t.Run("signs installed binary on darwin", func(t *testing.T) { testUpgradeRunSignsInstalledBinaryOnDarwin(t) })
	t.Run("leaves binary unsigned", func(t *testing.T) { testUpgradeRunLeavesBinaryUnsigned(t) })
	t.Run("sign failure restores previous binary", func(t *testing.T) { testUpgradeRunSignFailureRestoresPrevious(t) })
}

func testUpgradeRunRefreshesScripts(t *testing.T) {
	sc := newUpgradeScene(t)

	out, err := sc.upgrade(t)
	if err != nil {
		t.Fatalf("upgrade: %v\n%s", err, out)
	}

	lines := strings.Split(strings.TrimSpace(out), "\n")
	var seen []string
	for _, l := range lines {
		seen = append(seen, strings.Fields(l)[0])
	}
	if strings.Join(seen, " ") != "backup keep install scripts health" {
		t.Fatalf("the output's lines are %v:\n%s", seen, out)
	}
	if want := "scripts    merge-local refreshed"; lines[3] != want {
		t.Fatalf("scripts line = %q, want %q", lines[3], want)
	}
	if got := scriptText(t, sc.scripts); got != scriptNew {
		t.Fatalf("merge-local = %q, want the checkout's", got)
	}
	if got := scriptText(t, sc.previous); got != scriptOld {
		t.Fatalf("merge-local.previous = %q, want the replaced bytes", got)
	}
}

// A second upgrade on the same checkout has nothing to refresh, and says so.
func TestUpgradeRunScriptsCurrent(t *testing.T) {
	sc := newUpgradeScene(t)
	if out, err := sc.upgrade(t); err != nil {
		t.Fatalf("first upgrade: %v\n%s", err, out)
	}
	out, err := sc.upgrade(t)
	if err != nil {
		t.Fatalf("second upgrade: %v\n%s", err, out)
	}
	if !strings.Contains(out, "scripts    current\n") {
		t.Fatalf("no current line:\n%s", out)
	}
}

// When the gate fails the upgrade rolls back, and the scripts go back with
// the binary: the yard ends on the old bytes, in the old mode, and the
// output says so. With no web view kept as a login service, the service
// manager is asked for nothing. The rollback starts a server again only
// where one answered before the upgrade: one the upgrade started for the
// backup is left stopped.
func TestUpgradeRunRollbackPutsScriptsBack(t *testing.T) {
	for _, tc := range []struct {
		name string
		ran  bool     // the server answered before the upgrade
		want []string // the server's starts and stops around the install
	}{
		{"server running", true, []string{"install", "stop", "start"}},
		{"server stopped", false, []string{"start", "install", "stop"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sc := newUpgradeScene(t)
			sc.gate = func() error { return errors.New("the new build does not answer") }
			var asked, did []string
			stub(t, &serviceCtl, func(_ context.Context, name string, args ...string) (string, error) {
				asked = append(asked, strings.Join(append([]string{name}, args...), " "))
				return "", nil
			})
			running := tc.ran
			stub(t, &serverRunning, func(context.Context, *config.Config) bool { return running })
			stub(t, &upgradeServerStart, func(context.Context, *config.Config) error {
				running, did = true, append(did, "start")
				return nil
			})
			stub(t, &upgradeServerStop, func(*config.Config) error {
				running, did = false, append(did, "stop")
				return nil
			})
			stub(t, &upgradeGoBuild, func(ctx context.Context, dir, file string) (string, error) {
				did = append(did, "install")
				return sc.build(ctx, dir, file)
			})

			out, err := sc.upgrade(t, "--timeout", "50ms")

			if err == nil || !strings.Contains(err.Error(), "rolled back") {
				t.Fatalf("upgrade = %v, want a rollback\n%s", err, out)
			}
			if !slices.Equal(did, tc.want) {
				t.Fatalf("the server and the install went %q, want %q", did, tc.want)
			}
			if _, err := os.Stat(config.At(sc.home).UpgradeFailed()); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("the yard is marked down: %v", err)
			}
			if len(asked) != 0 {
				t.Fatalf("the service manager was asked %q with no web service", asked)
			}
			if got := scriptText(t, sc.scripts); got != scriptOld {
				t.Fatalf("merge-local = %q after the rollback, want the old bytes", got)
			}
			if mode := scriptStat(t, sc.scripts).Mode().Perm(); mode != 0o755 {
				t.Fatalf("merge-local mode = %v, want the old 0755", mode)
			}
			if _, err := os.Stat(sc.previous); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("the spent copy is still there: %v", err)
			}
			for _, want := range []string{"scripts    merge-local refreshed\n", "scripts    merge-local put back\n"} {
				if !strings.Contains(out, want) {
					t.Fatalf("the output lacks %q:\n%s", want, out)
				}
			}
		})
	}
}

// packsCopy installs body as the home's installed pack copy of the pack's
// script name, as a pack import leaves it.
func packsCopy(t *testing.T, home, pack, name, body string) {
	t.Helper()
	dir := filepath.Join(home, "packs", pack, "scripts")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
}

// The stale-pack line names each installed pack copy of a refreshed script
// whose bytes differ, with the exact command that re-applies its pack: a
// matching copy, a script the run did not refresh, and a yard with no
// packs directory are no entry. A pack imported into the yard itself
// re-applies with no --depot; the first recorded depot is the command's
// where several imported the pack; a copy with no recorded import is named
// with no command.
func TestUpgradeStalePackLine(t *testing.T) {
	t.Parallel()
	fresh := map[string][]byte{"pr-ci": []byte(scriptNew), "merge-local": []byte(scriptNew)}
	every := func(string, string) bool { return true }
	line := func(homes, names []string, packsOf func(string) ([]store.PackImport, string, bool)) string {
		return upgradeStalePackLine(fresh, homes, names, upgradeImportsOf(homes, packsOf), every)
	}
	home := scriptsHome(t, map[string]string{"pr-ci": scriptOld})
	packsCopy(t, home, "contributors", "pr-ci", scriptOld)
	packsCopy(t, home, "starter", "pr-ci", scriptNew)
	packsCopy(t, home, "contributors", "merge-local", scriptOld)
	packsOf := func(home string) ([]store.PackImport, string, bool) {
		return []store.PackImport{
			{Pack: "contributors", Depot: "zebra"},
			{Pack: "contributors", Depot: "alpha"},
			{Pack: "linear", Objects: []store.PackObject{{Kind: "source", Name: "linear"}}},
		}, "yardr", true
	}
	for _, tc := range []struct {
		name  string
		names []string
		want  string
	}{
		{"stale names the copy and the first depot's command, and a matching copy is no entry", []string{"pr-ci"},
			"packs/contributors/scripts/pr-ci is stale until replaced: yardr line apply contributors --depot zebra --replace scripts/pr-ci"},
		{"unrefreshed script is no entry", []string{"pr-train"}, ""},
		{"unknown name is no entry", []string{"nosuch"}, ""},
		{"no names is no entry", nil, ""},
	} {
		if got := line([]string{home}, tc.names, packsOf); got != tc.want {
			t.Errorf("%s: line = %q, want %q", tc.name, got, tc.want)
		}
	}

	// A copy no group of the yard runs is nobody's to take, so it is left out.
	starterOnly := func(_, path string) bool { return strings.Contains(path, filepath.Join("packs", "starter")) }
	ran := scriptsHome(t, map[string]string{"pr-ci": scriptOld})
	packsCopy(t, ran, "contributors", "pr-ci", scriptOld)
	packsCopy(t, ran, "starter", "pr-ci", scriptOld)
	if got, want := upgradeStalePackLine(fresh, []string{ran}, []string{"pr-ci"}, upgradeImportsOf([]string{ran}, packsOf), starterOnly),
		"packs/starter/scripts/pr-ci is stale; starter has no recorded import, so re-apply it by hand"; got != want {
		t.Errorf("a copy no group runs: line = %q, want %q", got, want)
	}

	// Two stale copies join on one line, in the order of the names.
	if got, want := line([]string{home}, []string{"pr-ci", "merge-local"}, packsOf),
		"packs/contributors/scripts/pr-ci is stale until replaced: yardr line apply contributors --depot zebra --replace scripts/pr-ci; packs/contributors/scripts/merge-local is stale until replaced: yardr line apply contributors --depot zebra --replace scripts/merge-local"; got != want {
		t.Errorf("two stale copies: line = %q, want %q", got, want)
	}

	// A pack imported into the yard itself re-applies with no --depot.
	linear := scriptsHome(t, map[string]string{"pr-ci": scriptOld})
	packsCopy(t, linear, "linear", "pr-ci", scriptOld)
	if got, want := line([]string{linear}, []string{"pr-ci"}, packsOf),
		"packs/linear/scripts/pr-ci is stale until replaced: yardr connector apply linear --replace scripts/pr-ci"; got != want {
		t.Errorf("yard-wide pack: line = %q, want %q", got, want)
	}

	// A stale copy with no recorded import is named with no command.
	hand := scriptsHome(t, map[string]string{"pr-ci": scriptOld})
	packsCopy(t, hand, "handmade", "pr-ci", scriptOld)
	if got, want := line([]string{hand}, []string{"pr-ci"}, packsOf),
		"packs/handmade/scripts/pr-ci is stale; handmade has no recorded import, so re-apply it by hand"; got != want {
		t.Errorf("unrecorded pack: line = %q, want %q", got, want)
	}

	// A yard with no packs directory has no stale copy.
	bare := scriptsHome(t, map[string]string{"pr-ci": scriptOld})
	if got := line([]string{bare}, []string{"pr-ci"}, packsOf); got != "" {
		t.Errorf("bare yard: line = %q, want empty", got)
	}

	// A failed records read names the stale copy but does not claim that no
	// import exists or invent a re-apply command.
	if got, want := line([]string{home}, []string{"pr-ci"}, func(string) ([]store.PackImport, string, bool) {
		return nil, "yardr", false
	}), "packs/contributors/scripts/pr-ci is stale; imports for yardr could not be read, so the re-apply command is unknown"; got != want {
		t.Errorf("unreadable pack records: line = %q, want %q", got, want)
	}

	// An installed copy that cannot be read is named as unknown, not treated
	// as absent or stale.
	unreadable := scriptsHome(t, map[string]string{"pr-ci": scriptOld})
	badCopy := filepath.Join(unreadable, "packs", "broken", "scripts", "pr-ci")
	if err := os.MkdirAll(badCopy, 0o755); err != nil {
		t.Fatal(err)
	}
	if got, want := line([]string{unreadable}, []string{"pr-ci"}, func(string) ([]store.PackImport, string, bool) {
		return nil, "yardr", true
	}), "packs/broken/scripts/pr-ci could not be read, so its staleness is unknown"; got != want {
		t.Errorf("unreadable pack copy: line = %q, want %q", got, want)
	}

	// A packs directory that cannot be listed also reports an unknown state.
	unlistable := scriptsHome(t, map[string]string{"pr-ci": scriptOld})
	if err := os.WriteFile(filepath.Join(unlistable, "packs"), []byte("not a directory"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, want := line([]string{unlistable}, []string{"pr-ci"}, func(string) ([]store.PackImport, string, bool) {
		return nil, "yardr", true
	}), "installed copies of pr-ci in yardr could not be listed, so staleness is unknown"; got != want {
		t.Errorf("unlistable pack copies: line = %q, want %q", got, want)
	}

	// Where several yards are covered the line uses each yard's name rather
	// than exposing its home path.
	first := scriptsHome(t, map[string]string{"pr-ci": scriptOld})
	second := scriptsHome(t, map[string]string{"pr-ci": scriptOld})
	packsCopy(t, second, "contributors", "pr-ci", scriptOld)
	packsOfSeveral := func(home string) ([]store.PackImport, string, bool) {
		if home == second {
			return []store.PackImport{{Pack: "contributors", Depot: "r"}}, "second-yard", true
		}
		return nil, "first-yard", true
	}
	want := "yard second-yard: packs/contributors/scripts/pr-ci is stale until replaced: yardr line apply contributors --depot r --replace scripts/pr-ci"
	if got := line([]string{first, second}, []string{"pr-ci"}, packsOfSeveral); got != want {
		t.Errorf("several yards: line = %q, want %q", got, want)
	}
	duplicateNames := func(home string) ([]store.PackImport, string, bool) {
		if home == second {
			return []store.PackImport{{Pack: "contributors", Depot: "r"}}, "yardr", true
		}
		return nil, "yardr", true
	}
	want = "yard yardr (2): packs/contributors/scripts/pr-ci is stale until replaced: yardr line apply contributors --depot r --replace scripts/pr-ci"
	if got := line([]string{first, second}, []string{"pr-ci"}, duplicateNames); got != want {
		t.Errorf("duplicate yard names: line = %q, want %q", got, want)
	}
}

// The upgrade replaces the line copies nobody edited and says so in a line
// after the scripts line, then names in the next the edited copies a group
// runs; where neither is so it prints neither.
func testUpgradeRunPrintsStalePackCopies(t *testing.T) {
	ctx := context.Background()
	plain := newUpgradeScene(t)
	out, err := plain.upgrade(t)
	if err != nil {
		t.Fatalf("upgrade: %v\n%s", err, out)
	}
	if strings.Contains(out, "packscripts") || strings.Contains(out, "linescripts") {
		t.Fatalf("the output names line copies with none installed:\n%s", out)
	}

	sc := newUpgradeScene(t)
	depot, err := sc.st.GetDepot(ctx, "yardr")
	if err != nil {
		t.Fatal(err)
	}
	was := commitScripts(t, depot.Path, map[string]string{"merge-local": scriptOlder})
	now := commitScripts(t, depot.Path, map[string]string{"merge-local": scriptNew})
	packsCopy(t, sc.home, "contributors", "merge-local", scriptOlder)
	packsCopy(t, sc.home, "starter", "merge-local", scriptOld)
	packsCopy(t, sc.home, "design", "merge-local", scriptOld)
	if err := sc.st.PutGroup(ctx, store.Group{Name: "assembly", Runner: "exec", Config: map[string]any{
		"cmd": "YARDR_LAND=squash " + filepath.Join(sc.home, "packs", "starter", "scripts", "merge-local"),
	}}, "jo"); err != nil {
		t.Fatal(err)
	}
	if _, err := sc.st.RecordPack(ctx, store.PackImport{Pack: "starter", Depot: "yardr", Source: "embedded test"}, true, "jo"); err != nil {
		t.Fatal(err)
	}
	out, err = sc.upgrade(t)
	if err != nil {
		t.Fatalf("upgrade: %v\n%s", err, out)
	}
	want := "scripts    merge-local refreshed\n" +
		"linescripts  packs/contributors/scripts/merge-local " + was + " to " + now + "\n" +
		"packscripts  packs/starter/scripts/merge-local is stale until replaced: yardr line apply starter --depot yardr --replace scripts/merge-local\n"
	if !strings.Contains(out, want) {
		t.Fatalf("the output lacks %q:\n%s", want, out)
	}
	copy := filepath.Join(sc.home, "packs", "contributors", "scripts", "merge-local")
	if scriptText(t, copy) != scriptNew || scriptText(t, copy+".previous") != scriptOlder {
		t.Fatalf("the unedited copy = %q, its .previous = %q", scriptText(t, copy), scriptText(t, copy+".previous"))
	}

	// A line copy can be the only file refreshed. That still means an edited
	// copy another group runs needs its re-apply command in the upgrade output.
	lineOnly := newUpgradeScene(t)
	depot, err = lineOnly.st.GetDepot(ctx, "yardr")
	if err != nil {
		t.Fatal(err)
	}
	was = commitScripts(t, depot.Path, map[string]string{"merge-local": scriptOlder})
	now = commitScripts(t, depot.Path, map[string]string{"merge-local": scriptNew})
	if err := os.WriteFile(lineOnly.scripts, []byte(scriptNew), 0o755); err != nil {
		t.Fatal(err)
	}
	packsCopy(t, lineOnly.home, "contributors", "merge-local", scriptOlder)
	packsCopy(t, lineOnly.home, "starter", "merge-local", scriptOld)
	if err := lineOnly.st.PutGroup(ctx, store.Group{Name: "assembly", Runner: "exec", Config: map[string]any{
		"cmd": "YARDR_LAND=squash " + filepath.Join(lineOnly.home, "packs", "starter", "scripts", "merge-local"),
	}}, "jo"); err != nil {
		t.Fatal(err)
	}
	if _, err := lineOnly.st.RecordPack(ctx, store.PackImport{Pack: "starter", Depot: "yardr", Source: "embedded test"}, true, "jo"); err != nil {
		t.Fatal(err)
	}
	out, err = lineOnly.upgrade(t)
	if err != nil {
		t.Fatalf("upgrade with only a line copy refreshed: %v\n%s", err, out)
	}
	want = "scripts    current\n" +
		"linescripts  packs/contributors/scripts/merge-local " + was + " to " + now + "\n" +
		"packscripts  packs/starter/scripts/merge-local is stale until replaced: " +
		"yardr line apply starter --depot yardr --replace scripts/merge-local\n"
	if !strings.Contains(out, want) {
		t.Fatalf("the upgrade missed an edited copy after refreshing only a line copy:\n%s", out)
	}
}

// A line's copy that holds what the checkout had before is nobody's edit: it
// is replaced, its old bytes kept, and said with the commits of both texts,
// whether or not a group runs it. One with a byte changed is left, and named
// where a group of its yard runs it or its yard's groups cannot be read.
func testUpgradeScriptsLineCopies(t *testing.T) {
	ctx := context.Background()
	checkout := scriptsCheckout(t, map[string]string{"merge-local": scriptOlder})
	older, err := gitBytes(ctx, checkout, nil, "log", "-1", "--format=%h")
	if err != nil {
		t.Fatal(err)
	}
	was := commitScripts(t, checkout, map[string]string{"merge-local": scriptOld})
	now := commitScripts(t, checkout, map[string]string{"merge-local": scriptNew})
	// A later commit that leaves merge-local is not the one "to" names, and an
	// edit nobody committed reaches no copy.
	commitScripts(t, checkout, map[string]string{"pr-train": scriptNew})
	source := filepath.Join(checkout, filepath.FromSlash(scriptSource(t, "merge-local")))
	if err := os.WriteFile(source, []byte("#!/bin/sh\necho dirty\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	home, other := t.TempDir(), t.TempDir()
	edited := strings.Replace(scriptOld, "old", "olD", 1)     // one byte
	packsCopy(t, home, "contributors", "merge-local", edited) // no group runs it
	packsCopy(t, home, "design", "merge-local", edited)       // a group runs it
	packsCopy(t, home, "starter", "merge-local", scriptOld)   // unedited, no group
	packsCopy(t, home, "website", "merge-local", scriptOlder) // unedited, older
	packsCopy(t, other, "design", "merge-local", edited)      // groups unreadable
	groupsOf := func(h string) ([]store.Group, bool) {
		if h == other {
			return nil, false
		}
		return []store.Group{{Name: "land", Runner: "exec", Config: map[string]any{
			"cmd": "YARDR_LAND=squash " + filepath.Join(home, "packs", "design", "scripts", "merge-local"),
		}}}, true
	}

	var warn strings.Builder
	s := upgradeScriptsInstall(ctx, checkout, []string{home, other}, groupsOf, &warn)

	for _, c := range []struct{ home, line, text, previous string }{
		{home, "contributors", edited, ""},
		{home, "design", edited, ""},
		{home, "starter", scriptNew, scriptOld},
		{home, "website", scriptNew, scriptOlder},
		{other, "design", edited, ""},
	} {
		path := filepath.Join(c.home, "packs", c.line, "scripts", "merge-local")
		previous, err := os.ReadFile(path + ".previous")
		if got := scriptText(t, path); got != c.text || string(previous) != c.previous || (c.previous == "") != errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s: %q, its .previous %q (%v); want %q and %q", path, got, previous, err, c.text, c.previous)
		}
	}
	if got := s.summary(); got != "current" || warn.Len() != 0 {
		t.Fatalf("summary %q, warned %q", got, warn.String())
	}
	imports := upgradeImportsOf([]string{home, other}, func(h string) ([]store.PackImport, string, bool) {
		if h == other {
			return []store.PackImport{{Pack: "design", Depot: "r"}}, "second", true
		}
		return []store.PackImport{{Pack: "design", Depot: "r"}, {Pack: "contributors", Depot: "r"}}, "first", true
	})
	if got, want := s.lineScripts([]string{home, other}, imports),
		"yard first: packs/starter/scripts/merge-local "+was+" to "+now+
			"; yard first: packs/website/scripts/merge-local "+strings.TrimSpace(string(older))+" to "+now; got != want {
		t.Errorf("linescripts = %q, want %q", got, want)
	}
	if got, want := upgradeStalePackLine(s.fresh, []string{home, other}, []string{"merge-local"}, imports, s.named),
		"yard first: packs/design/scripts/merge-local is stale until replaced: yardr line apply design --depot r --replace scripts/merge-local"+
			"; yard second: packs/design/scripts/merge-local is stale until replaced: yardr line apply design --depot r --replace scripts/merge-local"; got != want {
		t.Errorf("packscripts = %q, want %q", got, want)
	}
}

// Where git cannot show that a copy is unedited it is left as it is: a
// checkout with no repository gives nothing at all, and one whose history
// cannot be read gives the yard's own scripts, which need none, and keeps the
// lines' copies.
func testUpgradeScriptsKeepsCopiesWhereGitFails(t *testing.T) {
	for _, tc := range []struct {
		name string
		// breakIt breaks the checkout; first is its first commit.
		breakIt    func(t *testing.T, checkout, first string)
		own, warns string
	}{
		{"no repository", func(t *testing.T, checkout, _ string) {
			if err := os.RemoveAll(filepath.Join(checkout, ".git")); err != nil {
				t.Fatal(err)
			}
		}, scriptOld, "could not be read at its HEAD"},
		{"history unreadable", func(t *testing.T, checkout, first string) {
			if err := os.Remove(filepath.Join(checkout, ".git", "objects", first[:2], first[2:])); err != nil {
				t.Fatal(err)
			}
		}, scriptNew, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkout := scriptsCheckout(t, map[string]string{"merge-local": scriptOld})
			first, err := gitBytes(context.Background(), checkout, nil, "rev-parse", "HEAD")
			if err != nil {
				t.Fatal(err)
			}
			commitScripts(t, checkout, map[string]string{"merge-local": scriptNew})
			home := scriptsHome(t, map[string]string{"merge-local": scriptOld})
			packsCopy(t, home, "starter", "merge-local", scriptOld)
			tc.breakIt(t, checkout, strings.TrimSpace(string(first)))

			var warn strings.Builder
			upgradeScriptsInstall(context.Background(), checkout, []string{home}, nil, &warn)

			if got := scriptText(t, filepath.Join(home, "scripts", "merge-local")); got != tc.own {
				t.Errorf("the yard's script = %q, want %q", got, tc.own)
			}
			if got := scriptText(t, filepath.Join(home, "packs", "starter", "scripts", "merge-local")); got != scriptOld {
				t.Errorf("the line's copy = %q, want it kept", got)
			}
			if tc.warns != "" && !strings.Contains(warn.String(), tc.warns) {
				t.Errorf("the warnings lack %q:\n%s", tc.warns, warn.String())
			}
		})
	}
}
