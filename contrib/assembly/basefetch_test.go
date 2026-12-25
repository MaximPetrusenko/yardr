package assembly

// These tests cover what merge-local does with YARDR_PUSH: it fetches the
// remote and fast-forwards the local base to the remote's branch before it
// rebases, so the bead is tested against and lands on the remote's commits,
// and it pushes the tested commit before it moves the base, so that a commit
// that reached a base meanwhile starts the landing over and leaves neither
// base diverged. A base that has diverged holds the bead; anything less (a
// fetch that fails, a remote with no such branch, a base that is simply not
// pushed yet) lands on the base as it is.

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"

	"yardr.dev/yardr/internal/testload"
)

// pushYard is newYard with a bare origin that has main, pushed from the
// depot, and YARDR_PUSH naming it.
func pushYard(t *testing.T) (*yard, string) {
	t.Helper()
	y := newYard(t)
	remote := filepath.Join(t.TempDir(), "origin.git")
	y.git(".", "init", "-q", "--bare", remote)
	y.git(y.repo, "remote", "add", "origin", remote)
	y.git(y.repo, "push", "-q", "origin", "main")
	y.git(remote, "symbolic-ref", "HEAD", "refs/heads/main")
	y.push = "origin"
	return y, remote
}

// pushRemote commits file in a fresh clone of remote and pushes it, as a
// commit that reached the remote without the yard would.
func pushRemote(t *testing.T, y *yard, remote, file, content string) string {
	t.Helper()
	other := filepath.Join(t.TempDir(), "other")
	y.git(".", "clone", "-q", remote, other)
	y.commit(other, file, content)
	y.git(other, "push", "-q", "origin", "main")
	return y.git(other, "rev-parse", "main")
}

// When the remote's branch moved, the landing brings the base up to it
// before the rebase, and the bead lands on the remote's commits.
func TestMergeLocalBringsBaseUpToPush(t *testing.T) {
	y, remote := pushYard(t)
	y.commit(y.wt, "b.txt", "bead\n")
	pushed := pushRemote(t, y, remote, "m.txt", "laptop\n")

	y.assembly()

	b := y.bead()
	if b.Stage != "merged" || b.Status != "closed" {
		t.Fatalf("bead %s/%s, want merged and closed", b.Stage, b.Status)
	}
	main := y.git(y.repo, "rev-parse", "main")
	if tip := y.git(y.wt, "rev-parse", "HEAD"); tip != main {
		t.Fatalf("main %s is not the rebased branch %s", main, tip)
	}
	// The rebase stood on the fresh base: the remote's commit is in.
	y.git(y.repo, "merge-base", "--is-ancestor", pushed, "main")
	for _, f := range []string{"b.txt", "m.txt"} {
		if _, err := os.Stat(filepath.Join(y.repo, f)); err != nil {
			t.Fatalf("checkout of main lacks %s: %v", f, err)
		}
	}
	if got := y.git(remote, "rev-parse", "main"); got != main {
		t.Fatalf("origin main %s, want %s", got, main)
	}
	if !strings.Contains(y.log, "bringing main up to origin/main") {
		t.Fatalf("the log does not say the base was brought up:\n%s", y.log)
	}
}

// The same with the base checked out nowhere: the ref alone moves.
func TestMergeLocalBringsUpABaseThatIsCheckedOutNowhere(t *testing.T) {
	y, remote := pushYard(t)
	y.commit(y.wt, "b.txt", "bead\n")
	pushed := pushRemote(t, y, remote, "m.txt", "laptop\n")
	y.git(y.repo, "checkout", "-q", "--detach")

	y.assembly()

	b := y.bead()
	if b.Stage != "merged" || b.Status != "closed" {
		t.Fatalf("bead %s/%s, want merged and closed", b.Stage, b.Status)
	}
	y.git(y.repo, "merge-base", "--is-ancestor", pushed, "main")
	if !strings.Contains(y.log, "bringing main up to origin/main") {
		t.Fatalf("the log does not say the base was brought up:\n%s", y.log)
	}
}

// A base that diverged from the remote's branch holds the bead, with a note
// saying so: joining the two is a person's, never merged or forced here, and
// no builder could. Nothing is rebased or landed.
func TestMergeLocalDivergedBaseHolds(t *testing.T) {
	y, remote := pushYard(t)
	y.commit(y.wt, "b.txt", "bead\n")
	y.commit(y.repo, "c.txt", "local\n")
	local := y.git(y.repo, "rev-parse", "main")
	branch := y.git(y.repo, "rev-parse", "yard/r-1")
	pushed := pushRemote(t, y, remote, "m.txt", "laptop\n")

	y.assembly()

	b := y.bead()
	if b.Stage != "approved" || b.Status != "open" || !b.Hold {
		t.Fatalf("bead %s/%s hold=%v, want it held in approved", b.Stage, b.Status, b.Hold)
	}
	notes := y.notes()
	for _, want := range []string{"diverged from origin/main", "Join them, then unhold."} {
		if !strings.Contains(notes, want) {
			t.Fatalf("note lacks %q:\n%s", want, notes)
		}
	}
	if got := y.git(y.repo, "rev-parse", "main"); got != local {
		t.Fatalf("main moved to %s, want it left at %s", got, local)
	}
	if got := y.git(y.repo, "rev-parse", "yard/r-1"); got != branch {
		t.Fatalf("the branch moved to %s, want it left at %s", got, branch)
	}
	if got := y.git(remote, "rev-parse", "main"); got != pushed {
		t.Fatalf("origin main moved to %s", got)
	}
}

// pushMoved is a shell command that commits in a clone of remote and pushes it,
// as a commit that reached the remote without the yard would. A test command
// runs it while a landing runs.
func pushMoved(t *testing.T, y *yard, remote string) string {
	t.Helper()
	other := filepath.Join(t.TempDir(), "other")
	y.git(".", "clone", "-q", remote, other)
	git := "git -C " + shellQuote(other)
	return git + " commit -q --allow-empty -m moved && " + git + " push -q origin main"
}

// remoteHook has remote run the script body at the hook name.
func remoteHook(t *testing.T, remote, name, body string) {
	t.Helper()
	dir := filepath.Join(remote, "hooks")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeScript(t, dir, name, body)
}

// A commit that reaches a base while the tests run starts the landing over on
// it, in the same session and with no round spent: the bead lands on top of
// that commit, tested again, and neither base is left diverged from the other.
func TestMergeLocalStartsOverWhenABaseMoves(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, base string
		move       func(t *testing.T, y *yard, remote string) string
		reviewed   bool // the bead has a tip, and lands by squash
	}{
		{"the remote's", "origin/main", pushMoved, false},
		// The second run takes the first one's rewrite of the branch, kept
		// as the tip, for the reviewed commit.
		{"the remote's, a reviewed bead landing by squash", "origin/main", pushMoved, true},
		// Pushed first, the tested commit would be at the remote and not
		// over the local base, which the fast-forward would then refuse.
		{"the depot's own", "main", func(_ *testing.T, y *yard, _ string) string {
			return "git -C " + shellQuote(y.repo) + " commit -q --allow-empty -m moved"
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			y, remote := pushYard(t)
			y.commit(y.wt, "b.txt", "bead\n")
			if tc.reviewed {
				y.opts = "YARDR_LAND=squash"
				y.reportDone()
			}
			ran := filepath.Join(y.home, "ran")
			y.tests("echo ran >>" + ran + `; [ "$(wc -l <` + ran + `)" -gt 1 ] || { ` + tc.move(t, y, remote) + `; }`)
			// reportDone takes the bead through new; the landing must not.
			sentBack := func() int {
				return strings.Count(y.yardr("bead", "history", "r-1", "--json"), "moved from approved to new")
			}
			before := sentBack()

			y.assembly()

			if b := y.bead(); b.Stage != "merged" || b.Status != "closed" || b.Hold {
				t.Fatalf("bead %s/%s hold=%v, want merged and closed:\n%s", b.Stage, b.Status, b.Hold, y.notes())
			}
			if n := runs(t, ran); n != 2 {
				t.Fatalf("the test command ran %d times, want 2", n)
			}
			if n := sentBack() - before; n != 0 {
				t.Fatalf("the bead went back to a builder %d times:\n%s", n, y.notes())
			}
			main := y.git(y.repo, "rev-parse", "main")
			if got := y.git(remote, "rev-parse", "main"); got != main {
				t.Fatalf("origin main %s, want the landed %s", got, main)
			}
			y.git(y.repo, "cat-file", "-e", "main:b.txt")
			if got := y.git(y.repo, "log", "--format=%s", "-1", "main~1"); got != "moved" {
				t.Fatalf("the bead landed on %q, want the commit that moved the base", got)
			}
			want := "== r-1: " + tc.base + " moved while the landing ran, so nothing landed: starting over"
			if !strings.Contains(y.log, want) {
				t.Fatalf("the log lacks %q:\n%s", want, y.log)
			}
		})
	}
}

// A landing started over finds the file size table lowered already and amends
// nothing, so the branch's reflog holds no entry of this run for that step. The
// amend of the run before, made by the same process, must not be taken for it:
// the reviewed bead would be refused over a commit its branch no longer is.
func TestMergeLocalStartsOverOnALoweredFileSizeTable(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"rebase", "squash"} {
		t.Run(mode, func(t *testing.T) {
			y, remote := pushYard(t)
			ran := filepath.Join(y.home, "ran")
			// The table script, its test run moving the remote the first time.
			check := strings.Replace(strings.ReplaceAll(rowsScript, "ROW", "12"), "test ! -e RED\n",
				"echo ran >>"+shellQuote(ran)+`; [ "$(wc -l <`+shellQuote(ran)+`)" -gt 1 ] || sh `+
					shellQuote(filepath.Join(y.home, "move"))+"\n", 1)
			y.commit(y.repo, "check.sh", check)
			y.commit(y.repo, "big.go", strings.Repeat("x\n", 12))
			y.git(y.repo, "push", "-q", "origin", "main")
			writeScript(t, y.home, "move", "#!/bin/sh\n"+pushMoved(t, y, remote)+"\n")
			y.tests("check.sh")
			y.git(y.wt, "merge", "-q", "--ff-only", "main")
			y.commit(y.wt, "big.go", strings.Repeat("x\n", 9))
			y.opts = "YARDR_LAND=" + mode
			y.reportDone()

			y.assembly()

			if b := y.bead(); b.Stage != "merged" || b.Status != "closed" || b.Hold {
				t.Fatalf("bead %s/%s hold=%v, want merged and closed:\n%s", b.Stage, b.Status, b.Hold, y.notes())
			}
			if n := runs(t, ran); n != 2 {
				t.Fatalf("the test command ran %d times, want 2", n)
			}
			if got := y.git(y.repo, "show", "main:check.sh"); !strings.Contains(got, "\nbig.go 9 the one listed file\n") {
				t.Fatalf("main's table:\n%s\nwant big.go at 9", got)
			}
			main := y.git(y.repo, "rev-parse", "main")
			if got := y.git(remote, "rev-parse", "main"); got != main {
				t.Fatalf("origin main %s, want the landed %s", got, main)
			}
			// The second run squashes the first one's squash.
			msg := y.git(y.repo, "log", "-1", "--format=%B", "main")
			if subject, rest, _ := strings.Cut(msg, "\n"); mode == "squash" &&
				(strings.Contains(rest, subject) || strings.Count(msg, "Yardr-Bead: r-1") != 1) {
				t.Fatalf("the landed commit repeats itself:\n%s", msg)
			}
		})
	}
}

// A base that moves under every try holds the bead at the third: nothing of it
// reaches either base, and neither is left diverged from the other.
func TestMergeLocalHoldsWhenTheRemoteKeepsMoving(t *testing.T) {
	y, remote := pushYard(t)
	y.commit(y.wt, "b.txt", "bead\n")
	ran := filepath.Join(y.home, "ran")
	// The count of fresh starts stays the script's own: a test command that
	// saw it, this package's among them, would be held a start early.
	y.tests(`[ -z "${MERGE_LOCAL_RESTARTS+x}" ] || exit 1; echo ran >>` + ran + "; " + pushMoved(t, y, remote))

	y.assembly()

	if b := y.bead(); b.Stage != "approved" || !b.Hold {
		t.Fatalf("bead %s hold=%v, want it held in approved:\n%s", b.Stage, b.Hold, y.notes())
	}
	if n := runs(t, ran); n != 3 {
		t.Fatalf("the test command ran %d times, want 3", n)
	}
	notes := y.notes()
	for _, want := range []string{"origin/main moved while the landing ran", "nothing landed"} {
		if !strings.Contains(notes, want) {
			t.Fatalf("note lacks %q:\n%s", want, notes)
		}
	}
	for _, dir := range []string{y.repo, remote} {
		if got := y.git(dir, "ls-tree", "--name-only", "main", "b.txt"); got != "" {
			t.Fatalf("main of %s holds the bead's commit", dir)
		}
	}
	// The local base is behind the remote's, not diverged from it.
	y.git(remote, "merge-base", "--is-ancestor", y.git(y.repo, "rev-parse", "main"), "main")
}

// A push the remote refuses, with its base where the fetch left it, has moved
// nothing: the bead lands here as it does offline, with no fresh start.
func TestMergeLocalRefusedPushLandsHere(t *testing.T) {
	y, remote := pushYard(t)
	remoteHook(t, remote, "pre-receive", "#!/bin/sh\necho refused >&2\nexit 1\n")
	y.commit(y.wt, "b.txt", "bead\n")
	ran := filepath.Join(y.home, "ran")
	y.tests("echo ran >>" + ran)
	base := y.git(remote, "rev-parse", "main")

	y.assembly()

	if b := y.bead(); b.Stage != "merged" || b.Status != "closed" {
		t.Fatalf("bead %s/%s, want merged and closed:\n%s", b.Stage, b.Status, y.notes())
	}
	if n := runs(t, ran); n != 1 {
		t.Fatalf("the test command ran %d times, want 1", n)
	}
	if got := y.git(remote, "rev-parse", "main"); got != base {
		t.Fatalf("origin main moved to %s", got)
	}
	y.git(y.repo, "cat-file", "-e", "main:b.txt")
	if want := "pushing main to origin failed (not forced)"; !strings.Contains(y.notes(), want) {
		t.Fatalf("note lacks %q:\n%s", want, y.notes())
	}
}

// Once the commit is at the remote, a local base that will not move is a
// person's to mend: the bead is held, not sent back to a builder, and so is the
// next run while the base still will not move. Once it does, the run finds the
// commit at the remote and finishes on it, as it does where the first was
// killed between the two.
func TestMergeLocalHoldsWhenTheBaseWillNotMoveAfterThePush(t *testing.T) {
	y, remote := pushYard(t)
	// A lock on the checkout's index, taken once the remote has the commit,
	// fails the fast-forward that follows.
	lock := filepath.Join(y.repo, ".git", "index.lock")
	remoteHook(t, remote, "post-receive", "#!/bin/sh\n: >"+shellQuote(lock)+"\n")
	y.commit(y.wt, "b.txt", "bead\n")
	main := y.git(y.repo, "rev-parse", "main")

	y.assembly()

	if b := y.bead(); b.Stage != "approved" || !b.Hold {
		t.Fatalf("bead %s hold=%v, want it held in approved:\n%s", b.Stage, b.Hold, y.notes())
	}
	if want := "already on origin/main"; !strings.Contains(y.notes(), want) {
		t.Fatalf("note lacks %q:\n%s", want, y.notes())
	}
	tested := y.git(y.wt, "rev-parse", "HEAD")
	if got := y.git(remote, "rev-parse", "main"); got != tested {
		t.Fatalf("origin main %s, want the tested %s", got, tested)
	}
	if got := y.git(y.repo, "rev-parse", "main"); got != main {
		t.Fatalf("main moved to %s", got)
	}

	y.yardr("bead", "unhold", "r-1")
	y.assembly()

	if b := y.bead(); b.Stage != "approved" || !b.Hold {
		t.Fatalf("bead %s hold=%v with the lock still there, want it held in approved:\n%s", b.Stage, b.Hold, y.notes())
	}

	if err := os.Remove(lock); err != nil {
		t.Fatal(err)
	}
	y.yardr("bead", "unhold", "r-1")
	y.assembly()

	if b := y.bead(); b.Stage != "merged" || b.Status != "closed" {
		t.Fatalf("bead %s/%s after the last run, want merged and closed:\n%s", b.Stage, b.Status, y.notes())
	}
	for _, dir := range []string{y.repo, remote} {
		if got := y.git(dir, "rev-parse", "main"); got != tested {
			t.Fatalf("main of %s is %s after the last run, want the one landed commit %s", dir, got, tested)
		}
	}
}

// The restarted script takes TERM as the first one did: bye ignores it on the
// way out, and a shell that inherits it ignored can neither trap nor reset it,
// which would leave the daemon nothing to stop the landing with.
func TestMergeLocalStartedOverStopsOnTerm(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	remote, other := filepath.Join(dir, "origin.git"), filepath.Join(dir, "other")
	first, pidFile := filepath.Join(dir, "first"), filepath.Join(dir, "testpid")
	git := "git -C " + shellQuote(other)
	// The first run moves the remote; the second, after the restart, hangs.
	w := newWatcherRun(t, "if [ -e "+shellQuote(first)+" ]; then sleep 300 & echo $! >"+shellQuote(pidFile)+"; wait; "+
		"else : >"+shellQuote(first)+"; "+git+" commit -q --allow-empty -m moved && "+git+" push -q origin main; fi", "1786", 0)
	// None of the rig's descriptors 3 to 9, which the daemon hands no script:
	// with all of them taken, dash opens the script at 10 and keeps that open
	// across the restart, and the second run refuses to start tests beside it.
	w.extra = nil
	watcherGit(t, dir, "init", "-q", "--bare", remote)
	watcherGit(t, w.repo, "remote", "add", "origin", remote)
	watcherGit(t, w.repo, "push", "-q", "origin", "main")
	watcherGit(t, dir, "clone", "-q", "-b", "main", remote, other)
	w.env = append(w.env, "YARDR_PUSH=origin")
	out, err := os.Create(filepath.Join(dir, "out"))
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	cmd := w.cmd()
	cmd.Stdout, cmd.Stderr = out, out
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	group := cmd.Process.Pid
	t.Cleanup(func() {
		_ = syscall.Kill(-group, syscall.SIGKILL)
		killWatcherSleepers(t, w.record, "1786")
	})
	child := awaitTestChild(t, pidFile)
	// The daemon stops a script by signalling its process group.
	if err := syscall.Kill(-group, syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 143 {
			t.Errorf("merge-local stopped with TERM after a restart ends %v, want exit status 143", err)
		}
	case <-time.After(testload.Scale(time.Minute)):
		log, _ := os.ReadFile(out.Name())
		t.Fatalf("merge-local did not stop on TERM after a restart:\n%s", log)
	}
	assertGone(t, child, "the test command's sleep")
	log, err := os.ReadFile(out.Name())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(log), "starting over") {
		t.Fatalf("the script did not start over:\n%s", log)
	}
}

// A base holding commits the remote lacks is simply not pushed yet, from a
// landing whose push failed: the bead lands, and the push carries them.
func TestMergeLocalUnpushedBaseStillLands(t *testing.T) {
	y, remote := pushYard(t)
	y.commit(y.wt, "b.txt", "bead\n")
	y.commit(y.repo, "c.txt", "landed but not pushed\n")

	y.assembly()

	b := y.bead()
	if b.Stage != "merged" || b.Status != "closed" {
		t.Fatalf("bead %s/%s, want merged and closed", b.Stage, b.Status)
	}
	main := y.git(y.repo, "rev-parse", "main")
	if got := y.git(remote, "rev-parse", "main"); got != main {
		t.Fatalf("origin main %s, want the landed %s", got, main)
	}
	if !strings.Contains(y.log, "holds commits origin lacks; the push below carries them") {
		t.Fatalf("the log does not say the base was ahead:\n%s", y.log)
	}
}

// A fetch that fails lands on the base as it is: the bead still merges,
// and the push fails as it would have. A failed push is recorded before the
// landing note's trailing test time, and the log times it.
func TestMergeLocalFailedFetchLandsOnBaseAsIs(t *testing.T) {
	y := newYard(t)
	y.tests("true")
	y.push = "missing-remote"
	y.commit(y.wt, "b.txt", "bead\n")

	y.assembly()

	b := y.bead()
	if b.Stage != "merged" || b.Status != "closed" {
		t.Fatalf("bead %s/%s, want merged and closed", b.Stage, b.Status)
	}
	if !strings.Contains(y.log, "could not fetch missing-remote, landing on main as it is") {
		t.Fatalf("the log does not say the fetch failed:\n%s", y.log)
	}
	notes := y.notes()
	if !regexp.MustCompile(`(?m)^.*merged .*, tested with the command true; pushing main to missing-remote failed \(not forced\) in \d+ s$`).MatchString(notes) {
		t.Fatalf("the failed push note does not end with the seconds the tests took:\n%s", notes)
	}
	if !regexp.MustCompile(`(?m)^== r-1 took: the tests \d+ s, push \d+ s$`).MatchString(y.log) {
		t.Fatalf("the log does not time the failed push:\n%s", y.log)
	}
}

// An empty branch over a base the fetch left up to date has nothing of
// its own to certify: the suite never runs, and the landing still merges
// with the skip note, pushes and installs as any other landing does.
func TestMergeLocalEmptyBranchUpToDateSkipsSuite(t *testing.T) {
	y, remote := pushYard(t)
	ran := filepath.Join(y.home, "ran")
	y.tests("echo ran >>" + ran)
	y.upgradeFrom("r")
	upgraded := filepath.Join(y.home, "upgraded")
	y.bin = writeScript(t, t.TempDir(), "yardr", `#!/bin/sh
if [ "$1" = "upgrade" ] && [ "$2" = "--help" ]; then
  printf '%s\n' 'Usage:' '  yardr upgrade [flags]'
  exit 0
fi
if [ "$1" = "upgrade" ]; then
  echo upgraded >>`+upgraded+`
  printf '%s\n' 'install    /usr/local/bin/yardr at deadbeefcd12' 'health     ok in 1 s'
  exit 0
fi
exec `+shellQuote(yardrBin)+` "$@"
`)
	base := y.git(y.repo, "rev-parse", "main")
	short := y.git(y.repo, "rev-parse", "--short", "main")

	y.assembly()

	if b := y.bead(); b.Stage != "merged" || b.Status != "closed" {
		t.Fatalf("bead %s/%s, want merged and closed:\n%s", b.Stage, b.Status, y.notes())
	}
	if _, err := os.Stat(ran); !os.IsNotExist(err) {
		t.Fatalf("the test command ran on an empty branch over an up-to-date base (stat ran: %v)", err)
	}
	wantNote := "no commits over base " + short + " (fetch: up to date), suite skipped; install ok in "
	if !strings.Contains(y.notes(), wantNote) {
		t.Fatalf("note lacks %q:\n%s", wantNote, y.notes())
	}
	if _, err := os.Stat(upgraded); err != nil {
		t.Fatalf("the install did not run on the skip path: %v", err)
	}
	for _, want := range []string{"is up to date with origin", "suite skipped", "pushed main to origin"} {
		if !strings.Contains(y.log, want) {
			t.Fatalf("the log lacks %q:\n%s", want, y.log)
		}
	}
	if got := y.git(y.repo, "rev-parse", "main"); got != base {
		t.Fatalf("main moved to %s, want it left at %s", got, base)
	}
	if got := y.git(remote, "rev-parse", "main"); got != base {
		t.Fatalf("origin main %s, want %s", got, base)
	}
}

// Every empty landing whose fetch did not confirm the base was already up
// to date tests exactly as before: a base brought up by the fetch, a base
// ahead of the remote, a missing remote branch, a failed fetch, or no
// remote at all.
func TestMergeLocalEmptyBranchWithoutUpToDateFetchStillTests(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		setup func(t *testing.T) (*yard, string)
	}{
		{
			name: "moved_base",
			setup: func(t *testing.T) (*yard, string) {
				y, remote := pushYard(t)
				pushed := pushRemote(t, y, remote, "m.txt", "laptop\n")
				return y, pushed
			},
		},
		{
			name: "base_ahead",
			setup: func(t *testing.T) (*yard, string) {
				y, _ := pushYard(t)
				y.commit(y.repo, "c.txt", "landed but not pushed\n")
				return y, y.git(y.repo, "rev-parse", "main")
			},
		},
		{
			name: "train_branch_matches_origin",
			setup: func(t *testing.T) (*yard, string) {
				y := newTrainYard(t, "true")
				y.git(y.repo, "push", "-q", "origin", "yard/r-e")
				y.git(filepath.Join(y.home, "worktrees", "r", "r-1"), "reset", "-q", "--hard", "yard/r-e")
				return y, y.git(y.repo, "rev-parse", "main")
			},
		},
		{
			name: "no_remote_branch",
			setup: func(t *testing.T) (*yard, string) {
				y, remote := pushYard(t)
				y.git(remote, "update-ref", "-d", "refs/heads/main")
				return y, y.git(y.repo, "rev-parse", "main")
			},
		},
		{
			name: "failed_fetch",
			setup: func(t *testing.T) (*yard, string) {
				y := newYard(t)
				y.push = "missing-remote"
				return y, y.git(y.repo, "rev-parse", "main")
			},
		},
		{
			name: "no_push",
			setup: func(t *testing.T) (*yard, string) {
				y := newYard(t)
				return y, y.git(y.repo, "rev-parse", "main")
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			y, wantMain := tc.setup(t)
			ran := filepath.Join(y.home, "ran")
			y.tests("echo ran >>" + ran)

			y.assembly()

			if b := y.bead(); b.Stage != "merged" || b.Status != "closed" {
				t.Fatalf("bead %s/%s, want merged and closed:\n%s", b.Stage, b.Status, y.notes())
			}
			if n := runs(t, ran); n != 1 {
				t.Fatalf("the test command ran %d times on an empty branch (%s), want 1", n, tc.name)
			}
			if strings.Contains(y.notes(), "suite skipped") {
				t.Fatalf("the note says the suite was skipped (%s):\n%s", tc.name, y.notes())
			}
			if !strings.Contains(y.notes(), "tested with the command") {
				t.Fatalf("the note does not say the base was tested (%s):\n%s", tc.name, y.notes())
			}
			if got := y.git(y.repo, "rev-parse", "main"); got != wantMain {
				t.Fatalf("main %s, want %s", got, wantMain)
			}
		})
	}
}

// The skip is for empty branches alone: a bead's own commit over an
// up-to-date base is tested as before.
func TestMergeLocalNonEmptyBranchUpToDateStillTests(t *testing.T) {
	y, _ := pushYard(t)
	ran := filepath.Join(y.home, "ran")
	y.tests("echo ran >>" + ran)
	y.commit(y.wt, "b.txt", "bead\n")

	y.assembly()

	if b := y.bead(); b.Stage != "merged" || b.Status != "closed" {
		t.Fatalf("bead %s/%s, want merged and closed:\n%s", b.Stage, b.Status, y.notes())
	}
	if n := runs(t, ran); n != 1 {
		t.Fatalf("the test command ran %d times on a non-empty branch, want 1", n)
	}
	if strings.Contains(y.notes(), "suite skipped") {
		t.Fatalf("the note says the suite was skipped on a non-empty branch:\n%s", y.notes())
	}
}

// A deleted remote branch must not be mistaken for its stale
// remote-tracking ref: landing starts from the local base as it is.
func TestMergeLocalDeletedRemoteBranchLandsOnBaseAsIs(t *testing.T) {
	y, remote := pushYard(t)
	base := y.git(y.repo, "rev-parse", "main")
	y.commit(y.wt, "b.txt", "bead\n")
	pushed := pushRemote(t, y, remote, "m.txt", "laptop\n")
	y.git(y.repo, "fetch", "origin")
	y.git(y.repo, "reset", "--hard", base)
	y.git(remote, "update-ref", "-d", "refs/heads/main")

	y.assembly()

	b := y.bead()
	if b.Stage != "merged" || b.Status != "closed" {
		t.Fatalf("bead %s/%s, want merged and closed", b.Stage, b.Status)
	}
	main := y.git(y.repo, "rev-parse", "main")
	if tip := y.git(y.wt, "rev-parse", "HEAD"); tip != main {
		t.Fatalf("main %s is not the rebased branch %s", main, tip)
	}
	if err := exec.Command("git", "-C", y.repo, "merge-base", "--is-ancestor", pushed, "main").Run(); err == nil {
		t.Fatalf("deleted remote commit %s unexpectedly reached main %s", pushed, main)
	}
	if !strings.Contains(y.log, "has no branch main") {
		t.Fatalf("the log does not say the remote branch is missing:\n%s", y.log)
	}
}
