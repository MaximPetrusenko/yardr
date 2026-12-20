package demoline

// The whole replay, in a yard with a herdr server of its own and a daemon: the
// stand-in agent plays the four beads, and what a person picks lands. It takes
// minutes, which the beads' own pace and the daemon's start of a session are
// most of, so it runs in the quiet run only (docs/testing.md R6).

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"yardr.dev/yardr/internal/scripttest"
	"yardr.dev/yardr/internal/testload"
)

// waitFor polls cond until it holds. The deadline is a fuse against a hang;
// the test waits for the effect, and a replay is as long as the daemon takes
// to start ten sessions two at a time.
func waitFor(t *testing.T, y *yard, what string, cond func() bool) {
	t.Helper()
	now := time.Now()
	deadline := now.Add(testload.Scale(10 * time.Minute))
	if testDeadline, ok := t.Deadline(); ok {
		testDeadline = testDeadline.Add(-30 * time.Second)
		if testDeadline.Before(deadline) {
			deadline = testDeadline
		}
	}
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("never saw %s%s", what, y.replayDump(y.openBeads("demo")...))
		}
		time.Sleep(500 * time.Millisecond)
	}
}

// replayDump keeps the evidence from the isolated yard before cleanup.
// The JSON session list includes the error and end time. An act killed
// mid-command leaves a start in run.out without a matching exit.
func (y *yard) replayDump(ids ...string) string {
	var detail strings.Builder
	dump := func(label string, args ...string) {
		out, status := y.run(nil, "yardr", args...)
		fmt.Fprintf(&detail, "\n%s (exit %d):\n%s", label, status, out)
	}
	for _, id := range ids {
		dump("Bead "+id, "bead", "show", id)
		dump("Sessions "+id, "--json", "session", "list", "--bead", id, "--all")
		dump("Events "+id, "events", "--bead", id, "--since", "1d")
	}
	if len(ids) == 0 {
		dump("Sessions", "session", "list", "--all")
		dump("Events", "events", "--since", "15m", "-n", "80")
	}
	if log, err := os.ReadFile(filepath.Join(y.home(), "demo", "stand-in", "run.out")); err == nil {
		fmt.Fprintf(&detail, "\nActs:\n%s", log)
	}
	if log, err := os.ReadFile(filepath.Join(y.dir, "herdr.log")); err == nil {
		lines := strings.Split(strings.TrimRight(string(log), "\n"), "\n")
		if len(lines) > 40 {
			lines = lines[len(lines)-40:]
		}
		fmt.Fprintf(&detail, "\nHerdr log:\n%s", strings.Join(lines, "\n"))
	}
	return detail.String()
}

// atStage says whether the demo's open beads are four, all at stage.
func (y *yard) atStage(stage string) bool {
	beads := y.beads("demo", false)
	if len(beads) != 4 {
		return false
	}
	for _, b := range beads {
		if b.Stage != stage || b.Status != "open" {
			return false
		}
	}
	return true
}

// ranOnce is how many acts the stand-in has played in the yard, and how many
// ended otherwise than with status 0, read from the log the stand-in keeps of
// the lines it ran.
func (y *yard) ranOnce(t *testing.T) (ran, failed int) {
	t.Helper()
	log := readFile(t, filepath.Join(y.home(), "demo", "stand-in", "run.out"))
	ran = strings.Count(log, " $ sh ")
	for _, m := range regexp.MustCompile(` exit (-?[0-9]+)\n`).FindAllStringSubmatch(log, -1) {
		if m[1] != "0" {
			failed++
		}
	}
	return ran, failed
}

// The demo's replay, from `up` to the landings: `reset --replayed && go` and a
// move of the four beads to new bring each of them to approve, the third sent
// back once, with the stand-in agent playing each stage as a builder and a
// reviewer, and a pick lands all four, whose project then passes its own test
// command. The daemon's PATH need not hold a go, and an isolated yard's does
// not on a Mac: the landing finds it by the env_file that `up` gave the
// assembly, and with a file whose PATH has none the landing is held, with a
// note that says go is not on PATH, and goes through once the file is back.
func TestReplayedRunLandsAllFour(t *testing.T) {
	y := herdrYard(t)
	stand := filepath.Join(y.home(), "demo", "stand-in")
	godir := goDir(t)

	// The proof is made in a pane of the yard's own herdr, a shell that
	// keeps the PATH it is given.
	out := y.mustLine([]string{"DEMO_LINE_MACHINE="}, "up")
	for _, want := range []string{"a replay can be played here", "claude: " + stand + "/bin/claude", "go: " + godir + "/go", "gofmt: " + godir + "/gofmt"} {
		if !strings.Contains(out, want) {
			t.Fatalf("demo-line up did not say %q:\n%s", want, out)
		}
	}

	play := func() {
		t.Helper()
		y.mustLine(nil, "reset", "--replayed")
		y.mustLine(nil, "go")
		y.mustLine(nil, "send")
		waitFor(t, y, "all four beads at approve", func() bool { return y.atStage("approve") })
	}
	pick := func() {
		t.Helper()
		for _, id := range y.openBeads("demo") {
			y.must("yardr", "bead", "done", id)
		}
	}
	merged := func() bool {
		n := 0
		for _, b := range y.beads("demo", true) {
			if b.Stage == "merged" && b.Status == "closed" {
				n++
			}
		}
		return n == 4
	}

	// The replay itself.
	play()
	notes := map[string]string{}
	for _, b := range y.beads("demo", false) {
		if !strings.HasPrefix(b.Title, replayedMark) || !slices.Contains(b.Labels, "replayed") {
			t.Errorf("bead %s is %q with the labels %q, want a replay's title and label", b.ID, b.Title, b.Labels)
		}
		notes[b.Title] = y.must("yardr", "bead", "show", b.ID)
		var sessions []sessionJSON
		y.json(&sessions, "session", "list", "--bead", b.ID, "--all")
		// A builder and a reviewer of the stand-in's, and the third bead's
		// pair a second time; the person's stages have sessions of their own.
		want := 2
		if strings.HasSuffix(b.Title, "--top") {
			want = 4
		}
		played := 0
		for _, s := range sessions {
			if s.Group == "demo-replay" {
				played++
			}
		}
		if played != want {
			t.Errorf("bead %s had %d sessions of the stand-in's group, want %d%s", b.Title, played, want, y.replayDump(b.ID))
		}
	}
	top := notes[replayedMark+"Print the most common words with --top"]
	for _, want := range []string{"Not finished: `--top` is not in the README.", "Named `--top` in the README, as the review asked.", "Looks right: the README names `--top` now."} {
		if !strings.Contains(top, want) {
			t.Errorf("the third bead's notes do not hold %q:\n%s", want, top)
		}
	}
	if lines := notes[replayedMark+"Count lines with -l"]; strings.Contains(lines, "Not finished") {
		t.Errorf("the first bead was sent back:\n%s", lines)
	}
	if ran, failed := y.ranOnce(t); ran != 10 || failed != 0 {
		t.Errorf("the stand-in played %d acts, %d of them failed, want 10 and none", ran, failed)
	}

	// The pick lands all four.
	pick()
	waitFor(t, y, "all four beads merged", merged)
	repo := y.repo()
	log := git(t, repo, "log", "--format=%B", "demo-start..main")
	if n := strings.Count(git(t, repo, "rev-list", "demo-start..main"), "\n") + 1; n != 4 {
		t.Errorf("main has %d commits past demo-start, want 4:\n%s", n, log)
	}
	if got := strings.Count(log, "Yardr-Agent: demo-replay (claude)"); got != 4 {
		t.Errorf("%d commits name the replay's group and the kind of agent, want 4:\n%s", got, log)
	}
	// A replay's commits name no model, which a real run's do.
	if model := regexp.MustCompile(`(?i)claude-|haiku|sonnet|opus|fable`).FindString(log); model != "" {
		t.Errorf("the landed commits name %q:\n%s", model, log)
	}
	// What landed is what the base holds: a clone of it passes the project's
	// own test command, and not whatever its checkout was left as.
	clone := filepath.Join(t.TempDir(), "main")
	scripttest.Git(t, filepath.Dir(clone), "clone", "-q", "--branch", "main", repo, clone)
	test := exec.Command("sh", "./test")
	test.Dir = clone
	if out, err := test.CombinedOutput(); err != nil {
		t.Errorf("./test on the four beads landed: %v\n%s", err, out)
	}

	// Again, with go left off the landing's environment: no bead lands, each
	// is held, and the note of each says what is missing. The file's PATH is
	// the yard's with no go in it: the daemon's own finds one on a machine whose
	// system directories hold a go.
	play()
	nogo := filepath.Join(t.TempDir(), "nogo.env")
	if err := os.WriteFile(nogo, []byte("PATH="+y.pathWithoutGo()+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	y.must("yardr", "group", "set", "demo-assembly", "env_file="+nogo)
	ids := y.openBeads("demo")
	pick()
	waitFor(t, y, "all four landings held for the want of go", func() bool {
		for _, id := range ids {
			shown := y.must("yardr", "bead", "show", id)
			if !strings.Contains(shown, "HELD") || !strings.Contains(shown, "go is not on PATH") {
				return false
			}
		}
		return true
	})
	// With the file back, the beads go on and land.
	y.must("yardr", "group", "set", "demo-assembly", "env_file="+filepath.Join(y.home(), "demo", "assembly.env"))
	for _, id := range ids {
		y.must("yardr", "bead", "unhold", id)
	}
	waitFor(t, y, "all four beads merged after the file was back", func() bool {
		n := 0
		for _, b := range y.beads("demo", true) {
			if b.Stage == "merged" && b.Status == "closed" && slices.Contains(ids, b.ID) {
				n++
			}
		}
		return n == 4
	})
	if ran, failed := y.ranOnce(t); ran != 20 || failed != 0 {
		t.Errorf("the stand-in played %d acts in the two replays, %d of them failed, want 20 and none", ran, failed)
	}
}

// In a pane whose shell does not keep the PATH, up says so: herdr's own login
// shell on a Mac is one, and a wrapper for the yard's shell is the same
// thing here. The proof is made in the yard's real herdr, and what it read is
// what the shell told it.
func TestUpStopsWhereTheRealShellDoesNotKeepThePath(t *testing.T) {
	y := herdrYard(t)
	stand := filepath.Join(y.home(), "demo", "stand-in")

	// A shell for the panes that puts another claude ahead of whatever
	// the pane was given, as a login shell's startup files do.
	other := t.TempDir()
	write(t, filepath.Join(other, "claude"), "#!/bin/sh\n")
	if err := os.Chmod(filepath.Join(other, "claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	shell := filepath.Join(t.TempDir(), "shell")
	write(t, shell, "#!/bin/sh\nPATH="+other+":$PATH\nexport PATH\nexec /bin/sh \"$@\"\n")
	if err := os.Chmod(shell, 0o755); err != nil {
		t.Fatal(err)
	}
	conf := filepath.Join(y.dir, "c", "herdr", "config.toml")
	write(t, conf, "onboarding = false\n[terminal]\ndefault_shell = \""+shell+"\"\nshell_mode = \"non_login\"\n")
	y.must("herdr", "server", "reload-config")

	out, status := y.line([]string{"DEMO_LINE_MACHINE="}, "up")
	if status != 2 || !strings.Contains(out, "claude: read "+other+"/claude, wanted "+stand+"/bin/claude") {
		t.Errorf("demo-line up with a shell that puts another claude first: exit status %d, want 2 and what the shell read\n%s", status, out)
	}
	if exists(filepath.Join(stand, "run")) {
		t.Error("a file run is left where the replay cannot be played")
	}
}
