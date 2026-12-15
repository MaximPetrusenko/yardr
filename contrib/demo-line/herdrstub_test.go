package demoline

// What the script needs of a machine beyond the yard it runs in: Go, which
// `up` finds and hands on, and herdr, in a pane of which `up` proves that a
// replay can be played. A bare yard has no herdr server, so it gets a stand-in
// for the herdr program that answers the few commands of the proof; the yard
// of the quiet run has the real one.

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

// stubHerdr is the program herdr for a yard with no herdr server: the commands
// the script's proof uses (a workspace made with the environment a group's
// agents are given, a line run in its pane, what the pane printed, and the
// closing of both) and no more. A pane is a directory of the stand-in's, and
// a line is run in it by sh with that environment, after the file profile
// beside the panes, where a test writes what a shell's startup files do to
// the PATH (a login shell on a Mac puts the system's directories first). The
// real herdr runs the line in the shell it is configured for.
const stubHerdr = `#!/bin/sh
S='@STATE@'
case "$1 $2" in
"workspace create")
  shift 2
  p=$(mktemp -d "$S/pane.XXXXXX") || exit 1
  : >"$p/env"
  while [ $# -gt 0 ]; do
    case $1 in
    --env) printf '%s\n' "$2" >>"$p/env"; shift 2 ;;
    --cwd | --label) shift 2 ;;
    *) shift ;;
    esac
  done
  id=${p##*/}
  printf '{"id":"cli:workspace:create","result":{"root_pane":{"pane_id":"%s","workspace_id":"%s"},"type":"workspace_created","workspace":{"workspace_id":"%s"}}}\n' "$id" "$id" "$id"
  ;;
"pane run")
  p=$S/$3
  text=$4
  set --
  while IFS= read -r entry; do
    set -- "$@" "$entry"
  done <"$p/env"
  env "$@" sh -c 'if [ -f "$1" ]; then . "$1"; fi; eval "$2"' sh "$S/profile" "$text" >>"$p/out" 2>&1
  ;;
"pane wait-output") ;;
"pane read") cat "$S/$3/out" ;;
"pane close" | "workspace close") printf '{"id":"cli:close","result":{"type":"ok"}}\n' ;;
*)
  echo "the stand-in herdr has no command $*" >&2
  exit 2
  ;;
esac
`

// installStubHerdr puts the stand-in herdr in the yard's bin, where the
// script finds it as the herdr program.
func installStubHerdr(t *testing.T, y *yard) {
	t.Helper()
	state := filepath.Join(y.dir, "stub-herdr")
	if err := os.MkdirAll(state, 0o755); err != nil {
		t.Fatal(err)
	}
	prog := filepath.Join(y.dir, "bin", "herdr")
	write(t, prog, strings.ReplaceAll(stubHerdr, "@STATE@", state))
	if err := os.Chmod(prog, 0o755); err != nil {
		t.Fatal(err)
	}
}

// setProfile is what the stand-in herdr's panes run before their line: a
// shell's startup files, as far as the PATH goes. An empty text is none.
func (y *yard) setProfile(text string) {
	y.t.Helper()
	path := filepath.Join(y.dir, "stub-herdr", "profile")
	if text == "" {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			y.t.Fatal(err)
		}
		return
	}
	write(y.t, path, text+"\n")
}

// goDir is the directory of the go these tests run with, where `up` finds
// it: an isolated yard's own PATH is its bin and the system's directories, so
// the script is given the directory the way a person's shell has it.
func goDir(t *testing.T) string {
	t.Helper()
	path, err := exec.LookPath("go")
	if err != nil {
		t.Fatal("the demo-line tests need go, as the demo does, and it is not on PATH")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Dir(abs)
}

// goCaches are the build and module caches of the go the tests run with, as
// the yard's HOME would not have them: a cold cache compiles the standard
// library first, which is a minute's work for no reason of the test's.
var goCaches = sync.OnceValue(func() []string {
	out, err := exec.Command("go", "env", "GOCACHE", "GOMODCACHE").Output()
	if err != nil {
		return nil
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) != 2 {
		return nil
	}
	return []string{"GOCACHE=" + lines[0], "GOMODCACHE=" + lines[1], "GOPROXY=off"}
})

// systemPath is the directories an isolated yard's PATH ends in, after its own
// bin (the wrapper `e` of isolated-yard).
const systemPath = "/usr/bin:/bin:/usr/sbin:/sbin"

// lineEnv is what the script runs with in a yard, before what a test adds: the
// way to Go that a person's shell has and the yard's PATH lacks, the caches
// of the go the tests run with (up builds the stand-in agent with it), and no
// pause between the steps of an act.
func (y *yard) lineEnv() []string {
	return append([]string{
		"PATH=" + filepath.Join(y.dir, "bin") + ":" + goDir(y.t) + ":" + systemPath,
		"DEMO_LINE_PACE=0",
	}, goCaches()...)
}

// pathWithoutGo is the yard's own PATH, its bin and the system's directories,
// with no go in any of them. A test that takes the system's directories to hold
// none passes on a Mac and fails on a Linux runner, which keeps an older go in
// /usr/bin.
func (y *yard) pathWithoutGo() string {
	y.t.Helper()
	dirs := append([]string{filepath.Join(y.dir, "bin")}, withoutGo(y.t, strings.Split(systemPath, ":"))...)
	return strings.Join(dirs, ":")
}

// withoutGo is dirs with each one that holds a go or a gofmt replaced by a
// directory of links to the rest of what it holds. A PATH made of the result
// finds all that the PATH of dirs does but those two, where leaving a directory
// out would take the tools the script runs before it looks for go (git and
// dirname are in /usr/bin beside go on a runner) with it. A directory with
// neither, or none, is kept as it is.
func withoutGo(t *testing.T, dirs []string) []string {
	t.Helper()
	tools := []string{"go", "gofmt"}
	holdsGo := func(dir string) bool {
		return slices.ContainsFunc(tools, func(name string) bool {
			_, err := os.Stat(filepath.Join(dir, name))
			return err == nil
		})
	}
	var out []string
	for _, dir := range dirs {
		if !holdsGo(dir) {
			out = append(out, dir)
			continue
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		shadow := t.TempDir()
		for _, e := range entries {
			if slices.Contains(tools, e.Name()) {
				continue
			}
			if err := os.Symlink(filepath.Join(dir, e.Name()), filepath.Join(shadow, e.Name())); err != nil {
				t.Fatal(err)
			}
		}
		out = append(out, shadow)
	}
	return out
}

// A PATH made without go finds no go and no gofmt, and all else it found, where
// a directory of it holds them (a Linux runner's /usr/bin) as where none does
// (a Mac's). Only a runner has the first, so directories of the test's own
// stand for both, and the cases that need the PATH are shown to hold on any
// machine.
func TestWithoutGo(t *testing.T) {
	t.Parallel()
	dir := func(names ...string) string {
		t.Helper()
		d := t.TempDir()
		for _, name := range names {
			write(t, filepath.Join(d, name), "#!/bin/sh\necho "+name+"\n")
			if err := os.Chmod(filepath.Join(d, name), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		return d
	}
	// What a runner's /usr/bin is (a go beside what the script needs), a
	// directory with a gofmt and no go, one with neither, as a Mac's are, and
	// one that is not there.
	dirs := []string{dir("git", "dirname", "go", "gofmt"), dir("jq", "gofmt"), dir("tr"), filepath.Join(t.TempDir(), "sbin")}
	// found says what a shell finds on a PATH, as the script's `command -v` does.
	found := func(path, name string) bool {
		t.Helper()
		cmd := exec.Command("/bin/sh", "-c", `command -v "$1"`, "sh", name)
		cmd.Env = []string{"PATH=" + path}
		out, err := cmd.Output()
		return err == nil && len(out) != 0
	}
	for _, name := range []string{"go", "gofmt"} {
		if !found(strings.Join(dirs, ":"), name) {
			t.Fatalf("the directories as they stand find no %s, so what follows shows nothing", name)
		}
	}

	got := withoutGo(t, dirs)
	path := strings.Join(got, ":")
	for _, name := range []string{"go", "gofmt"} {
		if found(path, name) {
			t.Errorf("a PATH of the directories without go finds %s", name)
		}
	}
	for _, name := range []string{"git", "dirname", "jq", "tr"} {
		if !found(path, name) {
			t.Errorf("a PATH of the directories without go finds no %s, which it found before", name)
		}
	}
	if len(got) != len(dirs) || got[0] == dirs[0] || got[1] == dirs[1] || got[2] != dirs[2] || got[3] != dirs[3] {
		t.Errorf("the directories without go are\n%q\nfrom\n%q\nwant the two that held a go or a gofmt replaced, and no other", got, dirs)
	}
	// A link runs what it stands for.
	if out, err := exec.Command(filepath.Join(got[0], "git")).Output(); err != nil || string(out) != "git\n" {
		t.Errorf("the link to git in the directory made for %s ran as %q (%v)", dirs[0], out, err)
	}
}
