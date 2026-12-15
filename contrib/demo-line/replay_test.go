package demoline

// The tests of what the script does for a replayed run (README.md, The
// replay): what `up` makes for it and proves, the beads `reset --replayed`
// makes, and what `go` lets work. The acts themselves are tested in
// acts_test.go, and the whole run in a yard with herdr in replayrun_test.go.

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// mode is the permission bits of a file.
func mode(t *testing.T, path string) os.FileMode {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info.Mode().Perm()
}

// readFile is a file's text.
func readFile(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// `up` makes what a replay is played with: the stand-in agent, built from this
// checkout as `claude` of a bin of its own, the environment the replay's
// group is given (the stand-in's bin first on its PATH, then Go's directory,
// found where `up` runs), the environment of the landing, which needs Go
// where the daemon's PATH has none, a copy of the acts, and the file run that
// tells the stand-in what to do. Both environment files are private, as a
// group's env_file must be, and the groups are given them.
func TestUpSetsUpAReplay(t *testing.T) {
	y := bareYard(t)
	out := y.mustLine([]string{"DEMO_LINE_MACHINE=", "DEMO_LINE_PACE=3"}, "up")
	stand := filepath.Join(y.home(), "demo", "stand-in")
	godir := goDir(t)
	for _, want := range []string{
		"a replay can be played here",
		"claude: " + stand + "/bin/claude",
		"go: " + godir + "/go",
		"gofmt: " + godir + "/gofmt",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("demo-line up did not say %q:\n%s", want, out)
		}
	}

	// The stand-in is the one this checkout builds: it says what Claude Code's
	// version flag says, and it is not a copy of a real agent.
	if version, err := exec.Command(filepath.Join(stand, "bin", "claude"), "--version").CombinedOutput(); err != nil || !bytes.Contains(version, []byte("(Claude Code)")) {
		t.Errorf("the stand-in agent said %q (%v) to --version", version, err)
	}
	wantEnv := "PATH=" + stand + "/bin:" + godir + ":/usr/bin:/bin\nZDOTDIR=" + stand + "/zdot\nDEMO_LINE_PACE=3\n"
	replayEnv := filepath.Join(stand, "env")
	if got := entries(readFile(t, replayEnv)); got != wantEnv {
		t.Errorf("the replay's environment file holds\n%s\nwant\n%s", got, wantEnv)
	}
	assemblyEnv := filepath.Join(y.home(), "demo", "assembly.env")
	if got, want := entries(readFile(t, assemblyEnv)), "PATH="+godir+":/usr/bin:/bin:/usr/sbin:/sbin\n"; got != want {
		t.Errorf("the landing's environment file holds\n%s\nwant\n%s", got, want)
	}
	for _, file := range []string{replayEnv, assemblyEnv} {
		if m := mode(t, file); m != 0o600 {
			t.Errorf("%s has the mode %v, want 0600: a group reads an env_file only if it is private", file, m)
		}
	}
	// The empty directory that keeps the person's own startup files from a
	// pane's zsh.
	if left, err := os.ReadDir(filepath.Join(stand, "zdot")); err != nil || len(left) != 0 {
		t.Errorf("the replay's ZDOTDIR is %v (%v), want an empty directory", left, err)
	}
	acts := filepath.Join(y.home(), "demo", "acts")
	if got, want := readFile(t, filepath.Join(stand, "run")), "sh '"+filepath.Join(acts, "act")+"'\n"; got != want {
		t.Errorf("the file run holds %q, want %q", got, want)
	}
	for _, file := range []string{"act", "lib.sh", filepath.Join("3-top", "new.patch"), filepath.Join("3-top", "review.2.sh")} {
		if got, want := readFile(t, filepath.Join(acts, file)), readFile(t, filepath.Join("acts", file)); got != want {
			t.Errorf("the yard's copy of acts/%s is not the checkout's", file)
		}
	}
	groups := y.groups()
	if got := groups["demo-replay"].Config["env_file"]; got != replayEnv {
		t.Errorf("the group demo-replay has the env_file %v, want %s", got, replayEnv)
	}
	if got := groups["demo-assembly"].Config["env_file"]; got != assemblyEnv {
		t.Errorf("the group demo-assembly has the env_file %v, want %s", got, assemblyEnv)
	}

	// The pace is the one `up` was run with, and a second `up` puts back what
	// the first made.
	y.mustLine([]string{"DEMO_LINE_MACHINE="}, "up")
	if got := entries(readFile(t, replayEnv)); !strings.HasSuffix(got, "DEMO_LINE_PACE=0\n") {
		t.Errorf("after a second up the replay's environment file holds\n%s\nwant the pace the second was given", got)
	}
	if status := exitOf(y.line([]string{"DEMO_LINE_PACE=fast"}, "up")); status != 2 {
		t.Errorf("demo-line up with a pace that is no number: exit status %d, want 2", status)
	}
}

// exitOf is a command's status, from what y.line returns.
func exitOf(_ string, status int) int { return status }

// entries is an environment file without its comments.
func entries(text string) string {
	var kept []string
	for _, line := range strings.Split(text, "\n") {
		if line != "" && !strings.HasPrefix(line, "#") {
			kept = append(kept, line)
		}
	}
	return strings.Join(kept, "\n") + "\n"
}

// `up` stops where a replay cannot be played, and says what the shell read: the
// stand-in has to be first on the PATH of a pane that has the replay group's
// environment, and Go's own go and gofmt have to be what that PATH finds. A
// login shell on a Mac puts the system's directories ahead of it, Homebrew's
// with the machine's real agent in it, so the replay would play nothing. What
// `up` made of the real line stays, no file run is left behind, and `reset
// --replayed` and `go` refuse where there is none.
func TestUpProvesAReplay(t *testing.T) {
	y := bareYard(t)
	stand := filepath.Join(y.home(), "demo", "stand-in")
	godir := goDir(t)

	// With no go on its PATH `up` stops before it changes anything. The yard's
	// own PATH is not one with no go on every machine: a runner's /usr/bin has
	// one.
	nogo := []string{"PATH=" + y.pathWithoutGo()}
	out, status := y.line(nogo, "up")
	if status != 2 || !strings.Contains(out, "go is not on PATH") || !strings.Contains(out, "nothing was changed") {
		t.Errorf("demo-line up with no go on PATH: exit status %d, want 2 and the words that go is not on PATH and nothing was changed\n%s", status, out)
	}
	if _, status := y.run(nil, "yardr", "depot", "show", "demo"); status == 0 {
		t.Error("up made the depot with no go on PATH")
	}
	if exists(filepath.Join(y.home(), "demo")) {
		t.Error("up made the demo's directory with no go on PATH")
	}

	// A go that cannot build the stand-in agent (a runner's older one, with no
	// toolchain to fetch) stops it the same way: the build is one of the checks,
	// made before the depot and the directory are, in a directory of its own
	// that is gone when `up` ends. Herdr is on this PATH, as in the cases below.
	failgo := t.TempDir()
	write(t, filepath.Join(failgo, "go"), "#!/bin/sh\necho 'go: this go cannot build the module' >&2\nexit 1\n")
	if err := os.Chmod(filepath.Join(failgo, "go"), 0o755); err != nil {
		t.Fatal(err)
	}
	tmp := t.TempDir()
	out, status = y.line([]string{"PATH=" + failgo + ":" + y.pathWithoutGo(), "TMPDIR=" + tmp}, "up")
	if status != 2 || !strings.Contains(out, "go build of the stand-in agent failed") || !strings.Contains(out, "nothing was changed") {
		t.Errorf("demo-line up with a go that cannot build the stand-in agent: exit status %d, want 2 and the words that the build failed and nothing was changed\n%s", status, out)
	}
	if _, status := y.run(nil, "yardr", "depot", "show", "demo"); status == 0 {
		t.Error("up made the depot with a go that cannot build the stand-in agent")
	}
	if exists(filepath.Join(y.home(), "demo")) {
		t.Error("up made the demo's directory with a go that cannot build the stand-in agent")
	}
	if left, err := os.ReadDir(tmp); err != nil || len(left) != 0 {
		t.Errorf("up left %v (%v) in its TMPDIR after the build failed", left, err)
	}

	// Another directory with a program of each name, for a shell's startup
	// files to put first.
	other := t.TempDir()
	for _, name := range []string{"claude", "go", "gofmt"} {
		write(t, filepath.Join(other, name), "#!/bin/sh\n")
		if err := os.Chmod(filepath.Join(other, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// Only sh, which the proof asks for go with, and nothing else.
	bare := t.TempDir()
	if err := os.Symlink("/bin/sh", filepath.Join(bare, "sh")); err != nil {
		t.Fatal(err)
	}
	ok := func(name, path string) string { return "  " + name + ": " + path }
	bad := func(name, got, want string) string { return "  " + name + ": read " + got + ", wanted " + want }
	for _, c := range []struct {
		name    string
		profile string
		want    []string
	}{
		{
			"a login shell's startup files put another claude first",
			"PATH=" + other + ":$PATH",
			// go and gofmt of the same directory are first as well, so
			// all three read what is not wanted.
			[]string{bad("claude", other+"/claude", stand+"/bin/claude"), bad("go", other+"/go", godir+"/go"), bad("gofmt", other+"/gofmt", godir+"/gofmt")},
		},
		{
			"another go and gofmt are first, the stand-in is too",
			"PATH=" + stand + "/bin:" + other + ":$PATH",
			[]string{ok("claude", stand+"/bin/claude"), bad("go", other+"/go", godir+"/go"), bad("gofmt", other+"/gofmt", godir+"/gofmt")},
		},
		{
			"no go is found, and the stand-in's bin is not on the PATH either",
			"PATH=" + bare,
			[]string{bad("claude", "nothing", stand+"/bin/claude"), bad("go", "nothing", godir+"/go"), bad("gofmt", "nothing", godir+"/gofmt")},
		},
	} {
		y.setProfile(c.profile)
		out, status := y.line(nil, "up")
		if status != 2 {
			t.Errorf("%s: demo-line up exit status %d, want 2\n%s", c.name, status, out)
		}
		for _, want := range append([]string{"a replayed run cannot be played on this machine", "did not keep the PATH"}, c.want...) {
			if !strings.Contains(out, want) {
				t.Errorf("%s: demo-line up did not say %q:\n%s", c.name, want, out)
			}
		}
		if exists(filepath.Join(stand, "run")) {
			t.Errorf("%s: a file run is left, which starts a replay that cannot be played", c.name)
		}
		// What is not the replay's is set up, and nothing asks for the replay.
		var depot struct{ Path string }
		y.json(&depot, "depot", "show", "demo")
		if g := y.groups()["demo-builders"]; g.Name == "" {
			t.Errorf("%s: the real line is not set up", c.name)
		}
		if out, status := y.line(nil, "reset", "--replayed"); status != 2 || !strings.Contains(out, "no replay is set up") {
			t.Errorf("%s: demo-line reset --replayed: exit status %d, want 2 and the words that no replay is set up\n%s", c.name, status, out)
		}
	}

	// A shell that keeps the PATH gets the replay, and the next `up` after the
	// failures puts the file back.
	y.setProfile("")
	out = y.mustLine(nil, "up")
	if !strings.Contains(out, "a replay can be played here") || !exists(filepath.Join(stand, "run")) {
		t.Errorf("demo-line up in a pane that keeps the PATH:\n%s", out)
	}
}

// `reset --replayed` makes the four beads for the stand-in to play: each with
// the label that routes it to the stand-in's group, and a title that every
// surface that shows the bead shows as a replay's. It writes the map from each
// bead to its acts, as `reset` does for any beads it makes, so that the next
// reset's beads are the map's and no earlier one's.
func TestResetReplayed(t *testing.T) {
	y := bareYard(t)
	y.mustLine([]string{"DEMO_LINE_MACHINE="}, "up")
	actmap := filepath.Join(y.home(), "demo", "acts.map")

	out := y.mustLine(nil, "reset", "--replayed")
	if !strings.Contains(out, "4 beads in backlog, each replayed") {
		t.Errorf("reset --replayed said:\n%s", out)
	}
	atStartOf(t, y, 0, true)
	checkMap := func(t *testing.T) {
		t.Helper()
		files, err := filepath.Glob(filepath.Join("beads", "*.md"))
		if err != nil || len(files) != 4 {
			t.Fatalf("beads/ holds %d files (%v), want 4", len(files), err)
		}
		titleOf := map[string]string{}
		for _, b := range y.beads("demo", false) {
			titleOf[strings.TrimPrefix(b.Title, replayedMark)] = b.ID
		}
		var want []string
		for _, file := range files {
			first, _, _ := strings.Cut(readFile(t, file), "\n")
			id := titleOf[first]
			if id == "" {
				t.Fatalf("no open bead has the title of %s, %q", file, first)
			}
			want = append(want, id+" "+strings.TrimSuffix(filepath.Base(file), ".md"))
		}
		if got := strings.TrimSpace(readFile(t, actmap)); got != strings.Join(want, "\n") {
			t.Errorf("the map of beads to acts holds\n%s\nwant\n%s", got, strings.Join(want, "\n"))
		}
		if m := mode(t, actmap); m != 0o600 {
			t.Errorf("the map has the mode %v, want 0600", m)
		}
	}
	checkMap(t)

	// A reset that asks for none makes the beads as it always did, and the
	// map is theirs.
	out = y.mustLine(nil, "reset")
	if strings.Contains(out, "replayed") {
		t.Errorf("a plain reset said:\n%s", out)
	}
	atStartOf(t, y, 4, false)
	checkMap(t)
	y.mustLine(nil, "reset", "--replayed")
	atStartOf(t, y, 8, true)
	checkMap(t)

	for _, args := range [][]string{{"reset", "--replayed", "now"}, {"reset", "--replay"}, {"reset", "replayed"}} {
		if out, status := y.line(nil, args...); status != 2 || !strings.Contains(out, "usage: demo-line up | reset [--replayed]") {
			t.Errorf("demo-line %v: exit status %d, want 2 and the usage\n%s", args, status, out)
		}
	}
	atStartOf(t, y, 8, true)
}

// `go` lets the groups work that the open beads are for: the stand-in's group
// two at a time where a bead is replayed, the real ones where one is not or
// where there is none yet, and neither where a replay is wanted and none is set
// up. `status` says whether one is.
func TestGoLetsTheReplayWork(t *testing.T) {
	y := bareYard(t)
	y.mustLine([]string{"DEMO_LINE_MACHINE="}, "up")
	limits := func() map[string]int {
		limits := map[string]int{}
		for name, g := range y.groups() {
			limits[name] = g.Limit
		}
		return limits
	}
	want := func(what string, builders, replay int) {
		t.Helper()
		got := limits()
		if got["demo-builders"] != builders || got["demo-reviewers"] != builders || got["demo-replay"] != replay {
			t.Errorf("%s: builders and reviewers at %d and %d, replay at %d; want %d and %d, and %d",
				what, got["demo-builders"], got["demo-reviewers"], got["demo-replay"], builders, builders, replay)
		}
	}

	y.mustLine(nil, "reset", "--replayed")
	out := y.mustLine(nil, "go")
	if !strings.Contains(out, "demo-replay limit 2") || strings.Contains(out, "demo-builders") {
		t.Errorf("demo-line go for replayed beads said:\n%s", out)
	}
	want("go for replayed beads", 0, 2)
	y.mustLine(nil, "stop")
	want("stop", 0, 0)

	y.mustLine(nil, "reset")
	y.mustLine(nil, "go")
	want("go for beads that are not replayed", 1, 0)
	y.mustLine(nil, "stop")

	// One of each: a bead made by hand with the label among the real ones.
	y.must("yardr", "bead", "create", "One more piece of work", "--depot", "demo", "--label", "replayed")
	y.mustLine(nil, "go")
	want("go for both kinds", 1, 2)
	y.mustLine(nil, "stop")
	y.mustLine([]string{"DEMO_LINE_MACHINE="}, "up")
	want("up after go", 0, 0)

	addressFile := filepath.Join(y.home(), "demo", "signalbox.address")
	out = y.mustLine(nil, "status")
	if !strings.Contains(out, "replays are set up") {
		t.Errorf("demo-line status after up:\n%s", out)
	}
	// The prompt names the file without exposing this yard's home path.
	if want := "demo: no signalbox address: record it in the demo's Signalbox address file under the yard home, or set DEMO_LINE_SIGNALBOX_ADDRESS"; !strings.Contains(out, want) {
		t.Errorf("demo-line status with no Signalbox address does not say %q:\n%s", want, out)
	}
	if err := os.WriteFile(addressFile, []byte("http://127.0.0.1:8794\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out := y.mustLine(nil, "status"); !strings.Contains(out, "demo: signalbox http://127.0.0.1:8794") {
		t.Errorf("demo-line status with a recorded Signalbox address:\n%s", out)
	}
	if out := y.mustLine([]string{"DEMO_LINE_SIGNALBOX_ADDRESS=https://demo.example.net"}, "status"); !strings.Contains(out, "demo: signalbox https://demo.example.net") {
		t.Errorf("demo-line status with a Signalbox address override:\n%s", out)
	}
	if err := os.Remove(addressFile); err != nil {
		t.Fatal(err)
	}
	// Without the file run, no replay is asked for or started, and nothing is
	// changed by the asking.
	if err := os.Remove(filepath.Join(y.home(), "demo", "stand-in", "run")); err != nil {
		t.Fatal(err)
	}
	if out := y.mustLine(nil, "status"); !strings.Contains(out, "no replay is set up") {
		t.Errorf("demo-line status with no file run:\n%s", out)
	}
	out, status := y.line(nil, "go")
	if status != 2 || !strings.Contains(out, "no replay is set up") {
		t.Errorf("demo-line go for a replayed bead with no replay set up: exit status %d, want 2 and the words that none is\n%s", status, out)
	}
	want("go with no replay set up", 0, 0)
	if out, status := y.line(nil, "reset", "--replayed"); status != 2 || !strings.Contains(out, "no replay is set up") {
		t.Errorf("demo-line reset --replayed with no replay set up: exit status %d, want 2 and the words that none is\n%s", status, out)
	}
}
