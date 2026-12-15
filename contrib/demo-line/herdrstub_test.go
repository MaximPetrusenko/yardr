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

// lineEnv is what the script runs with in a yard, before what a test adds: the
// way to Go that a person's shell has and the yard's PATH lacks, the caches
// of the go the tests run with (up builds the stand-in agent with it), and no
// pause between the steps of an act.
func (y *yard) lineEnv() []string {
	return append([]string{
		"PATH=" + filepath.Join(y.dir, "bin") + ":" + goDir(y.t) + ":/usr/bin:/bin:/usr/sbin:/sbin",
		"DEMO_LINE_PACE=0",
	}, goCaches()...)
}
