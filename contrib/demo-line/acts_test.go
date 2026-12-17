package demoline

// The tests of the acts (acts/, README.md says what they are): what a replayed
// run plays in place of a builder and a reviewer. They need no yard: the acts
// run in worktrees of a repository made from seed/, with a stand-in for the
// yardr they call that records what it was asked, so each test is a few git
// calls and a few runs of the project's test command.

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"yardr.dev/yardr/internal/scripttest"
)

// actBeads are the demo's four beads as the acts know them: the directory of
// acts/ and the file of beads/ share the name, and the id is the bead's in
// these tests.
var actBeads = []struct{ id, name string }{
	{"demo-t1", "1-lines"},
	{"demo-t2", "2-files"},
	{"demo-t3", "3-top"},
	{"demo-t4", "4-no-input"},
}

// actsYard is a repository made from seed/ as `up` makes it, one worktree for
// each bead as the herdr runner makes them, and the directory the acts find
// the yard in: the map of beads to acts, and a yardr that records its calls.
type actsYard struct {
	t     *testing.T
	repo  string
	home  string
	log   string
	stub  string
	acts  string // the directory of the act dispatcher
	trees map[string]string
}

func newActsYard(t *testing.T) *actsYard {
	t.Helper()
	root := t.TempDir()
	acts, err := filepath.Abs("acts")
	if err != nil {
		t.Fatal(err)
	}
	a := &actsYard{t: t, repo: filepath.Join(root, "repo"), home: filepath.Join(root, "home"), log: filepath.Join(root, "calls.log"), stub: filepath.Join(root, "yardr"), acts: acts, trees: map[string]string{}}
	if err := os.MkdirAll(a.repo, 0o755); err != nil {
		t.Fatal(err)
	}
	// seed/. and not seed: filepath.Join would clean the dot away, and cp
	// would then copy the directory itself into the repository.
	if out, err := exec.Command("cp", "-R", "seed/.", a.repo).CombinedOutput(); err != nil {
		t.Fatalf("copying seed/: %v\n%s", err, out)
	}
	scripttest.Git(t, a.repo, "init", "-q", "-b", "main")
	scripttest.Git(t, a.repo, "add", "-A")
	scripttest.Git(t, a.repo, "-c", "user.name=demo", "-c", "user.email=demo@example.invalid", "-c", "commit.gpgsign=false", "commit", "-q", "-m", "Start the demo project")
	scripttest.Git(t, a.repo, "tag", "demo-start")

	var mapped strings.Builder
	for _, b := range actBeads {
		fmt.Fprintf(&mapped, "%s %s\n", b.id, b.name)
		tree := filepath.Join(root, "trees", b.id)
		scripttest.Git(t, a.repo, "worktree", "add", "-q", "-b", "yard/"+b.id, tree, "demo-start")
		a.trees[b.id] = tree
	}
	write(t, filepath.Join(a.home, "demo", "acts.map"), mapped.String())
	// A yardr that answers nothing and writes down what it was asked, and what
	// it was given on its standard input where its last word is the - that says so.
	write(t, a.stub, "#!/bin/sh\n{\n  printf 'CALL %s\\n' \"$*\"\n  case \"$*\" in *' -') sed 's/^/  | /' ;; esac\n} >>\"$STUBLOG\"\n")
	if err := os.Chmod(a.stub, 0o755); err != nil {
		t.Fatal(err)
	}
	return a
}

// play runs the act dispatcher as the stand-in agent runs it: from the bead's
// worktree, in the session's environment, in a stage. It returns what the
// act's yardr was asked, call by call (the words it was given are in the call,
// after a line break), and how the act ended.
func (a *actsYard) play(bead, stage string) ([]string, error) {
	a.t.Helper()
	if err := os.Remove(a.log); err != nil && !os.IsNotExist(err) {
		a.t.Fatal(err)
	}
	cmd := exec.Command("sh", filepath.Join(a.acts, "act"))
	cmd.Dir = a.trees[bead]
	cmd.Env = append(scripttest.GitEnv(),
		"STUBLOG="+a.log, "YARDR_BIN="+a.stub, "YARDR_BEAD="+bead, "YARDR_STAGE="+stage,
		"YARDR_HOME="+a.home, "YARDR_BASE=main", "DEMO_LINE_PACE=0")
	out, err := cmd.CombinedOutput()
	if err != nil {
		err = fmt.Errorf("%w\n%s", err, out)
	}
	raw, rerr := os.ReadFile(a.log)
	if rerr != nil && !os.IsNotExist(rerr) {
		a.t.Fatal(rerr)
	}
	var calls []string
	for _, line := range strings.Split(string(raw), "\n") {
		if rest, ok := strings.CutPrefix(line, "CALL "); ok {
			calls = append(calls, rest)
		} else if len(calls) > 0 && line != "" {
			calls[len(calls)-1] += "\n" + strings.TrimPrefix(line, "  | ")
		}
	}
	return calls, err
}

// Each of the four beads goes through its acts, and the beads then land in any
// order. A builder's round is a note and a report, and a reviewer's is the same;
// a review that sends the change back reports it with the words in the report's
// own note. The note of each ends with the line the roles ask for, which names
// the commit the branch is at.
func TestActsPlayTheFourBeads(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("go"); err != nil {
		t.Fatal("the acts run the project's test command, which needs go, and go is not on PATH")
	}
	a := newActsYard(t)

	type round struct {
		stage string
		// done, or changes: how the stage ends.
		ends string
		// The subject of the commit the round makes, "" for a review.
		commit string
	}
	titles := map[string]string{}
	for _, b := range actBeads {
		raw, err := os.ReadFile(filepath.Join("beads", b.name+".md"))
		if err != nil {
			t.Fatal(err)
		}
		titles[b.id], _, _ = strings.Cut(string(raw), "\n")
	}
	rounds := map[string][]round{
		"demo-t1": {{"new", "done", titles["demo-t1"]}, {"review", "done", ""}},
		"demo-t2": {{"new", "done", titles["demo-t2"]}, {"review", "done", ""}},
		// The first review finds the flag missing from the README, and the
		// builder's second round makes a commit of its own for it.
		"demo-t3": {{"new", "done", titles["demo-t3"]}, {"review", "changes", ""}, {"new", "done", "Name --top in the README"}, {"review", "done", ""}},
		"demo-t4": {{"new", "done", titles["demo-t4"]}, {"review", "done", ""}},
	}
	noted := regexp.MustCompile(`(?s)^bead note (\S+) -\n(.+)\n\ntest: \./test @ ([0-9a-f]{7,}): pass$`)
	sent := regexp.MustCompile(`(?s)^bead done (\S+) --outcome changes --note -\n(.+)\n\ntest: \./test @ ([0-9a-f]{7,}): pass$`)
	var said []string
	for _, b := range actBeads {
		tree := a.trees[b.id]
		var commits []string
		for n, r := range rounds[b.id] {
			calls, err := a.play(b.id, r.stage)
			if err != nil {
				t.Fatalf("bead %s, %s round %d: %v", b.name, r.stage, n+1, err)
			}
			if r.commit != "" {
				commits = append(commits, r.commit)
			}
			// What the round asked of the yard: a note, then its report.
			want := []string{"bead note " + b.id + " -", "bead done " + b.id}
			if r.ends == "changes" {
				want = []string{"bead done " + b.id + " --outcome changes --note -"}
			}
			var verbs []string
			for _, c := range calls {
				verbs = append(verbs, strings.SplitN(c, "\n", 2)[0])
			}
			if !slices.Equal(verbs, want) {
				t.Errorf("bead %s, %s round %d asked the yard %q, want %q", b.name, r.stage, n+1, verbs, want)
				continue
			}
			// The note carries the words, and ends in the line that names
			// the commit the branch is at.
			re := noted
			if r.ends == "changes" {
				re = sent
			}
			m := re.FindStringSubmatch(calls[0])
			if m == nil {
				t.Errorf("bead %s, %s round %d: its note is not words and the test line:\n%s", b.name, r.stage, n+1, calls[0])
				continue
			}
			if head := git(t, tree, "rev-parse", "--short", "HEAD"); m[1] != b.id || m[3] != head {
				t.Errorf("bead %s, %s round %d: its note names bead %s at %s, want %s at %s", b.name, r.stage, n+1, m[1], m[3], b.id, head)
			}
			// A card that shows the bead shows a note's first line, so it is
			// one whole sentence.
			if first, _, _ := strings.Cut(m[2], "\n"); first == "" || len(first) > 100 || !strings.HasSuffix(first, ".") {
				t.Errorf("bead %s, %s round %d: the note's first line is %q, want one short sentence", b.name, r.stage, n+1, first)
			}
			said = append(said, calls[0])
			if status := git(t, tree, "status", "--porcelain"); status != "" {
				t.Errorf("bead %s, %s round %d left the worktree dirty:\n%s", b.name, r.stage, n+1, status)
			}
		}
		if got := strings.Split(git(t, tree, "log", "--reverse", "--format=%s", "demo-start..HEAD"), "\n"); !slices.Equal(got, commits) {
			t.Errorf("bead %s has the commits %q, want %q", b.name, got, commits)
		}
		// Neither the person who runs the demo nor a model is named.
		for _, who := range strings.Split(git(t, tree, "log", "--format=%an <%ae>, %cn <%ce>", "demo-start..HEAD"), "\n") {
			if who != "demo <demo@example.invalid>, demo <demo@example.invalid>" {
				t.Errorf("bead %s has a commit by %q, want the demo's own author", b.name, who)
			}
		}
	}
	// What the acts say is as public as the beads are.
	names := regexp.MustCompile(`(?i)yardmaster|signalbox|footplate|herdr|mckean|\byardr-[0-9a-z]{4}\b|\bmem-[0-9a-z]{4}\b|\b(claude|haiku|sonnet|opus|fable)\b`)
	for _, words := range said {
		if name := names.FindString(words); name != "" {
			t.Errorf("a note names %q, which belongs to the yard that runs the demo:\n%s", name, words)
		}
	}

	t.Run("the four land in any order", func(t *testing.T) { landInAnyOrder(t, a) })
}

// landInAnyOrder lands the four beads' branches in each of the 24 orders: each
// branch is rebased onto the base as the landing does and fast-forwarded in,
// and all the orders end in the same tree, which passes the project's test
// command.
func landInAnyOrder(t *testing.T, a *actsYard) {
	t.Helper()
	ids := make([]string, len(actBeads))
	for i, b := range actBeads {
		ids[i] = b.id
	}
	var orders [][]string
	var permute func(rest, done []string)
	permute = func(rest, done []string) {
		if len(rest) == 0 {
			orders = append(orders, slices.Clone(done))
			return
		}
		for i := range rest {
			permute(slices.Concat(rest[:i:i], rest[i+1:]), append(slices.Clone(done), rest[i]))
		}
	}
	permute(ids, nil)
	if len(orders) != 24 {
		t.Fatalf("%d orders of four beads, want 24", len(orders))
	}

	dir := t.TempDir()
	var tree, last string
	for i, order := range orders {
		clone := filepath.Join(dir, fmt.Sprint(i))
		scripttest.Git(t, dir, "clone", "-q", a.repo, clone)
		landed := true
		for _, id := range order {
			scripttest.Git(t, clone, "checkout", "-q", "-B", "work", "origin/yard/"+id)
			rebase := exec.Command("git", "-C", clone, "rebase", "-q", "main")
			rebase.Env = scripttest.GitEnv()
			if out, err := rebase.CombinedOutput(); err != nil {
				t.Errorf("landing %v: %s does not land after the beads before it: %v\n%s", order, id, err, out)
				landed = false
				break
			}
			scripttest.Git(t, clone, "checkout", "-q", "main")
			scripttest.Git(t, clone, "merge", "-q", "--ff-only", "work")
		}
		if !landed {
			continue
		}
		got := git(t, clone, "rev-parse", "main^{tree}")
		if tree == "" {
			tree, last = got, clone
		} else if got != tree {
			t.Errorf("landing %v ends in tree %s, the first order's was %s", order, got, tree)
		}
	}
	if last == "" {
		return
	}
	// Every change, and every test the four bring, together.
	cmd := exec.Command("sh", "./test")
	cmd.Dir = last
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Errorf("./test on the four beads landed: %v\n%s", err, out)
	}
}

// With both 1-lines and 2-files landed, in either order, tally -l and plain
// tally on files print the same totals as wc -l and wc -w over those files:
// joining two files never adds a newline, and adds a single space only where
// the first does not end in white space.
func TestActsLinesAndFilesMatchWC(t *testing.T) {
	t.Parallel()
	for _, tool := range []string{"go", "wc"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Fatalf("%s is not on PATH", tool)
		}
	}
	a := newActsYard(t)
	for _, id := range []string{"demo-t1", "demo-t2"} {
		if _, err := a.play(id, "new"); err != nil {
			t.Fatalf("play %s: %v", id, err)
		}
	}

	filesDir := t.TempDir()
	mk := func(name, body string) string {
		path := filepath.Join(filesDir, name)
		write(t, path, body)
		return path
	}
	one := mk("one.txt", "x\n")
	noNL := mk("a.txt", "one two")
	withNL := mk("b.txt", "three\n")
	multi := mk("multi.txt", "alpha\nbeta gamma\n")
	tail := mk("tail.txt", "delta\nepsilon")
	space := mk("space.txt", "end ")
	empty := mk("empty.txt", "")

	cases := []struct {
		name  string
		files []string
	}{
		{"one file with newline", []string{one}},
		{"no newline then newline", []string{noNL, withNL}},
		{"newline then no newline", []string{withNL, noNL}},
		{"two files without newlines", []string{noNL, tail}},
		{"trailing space then newline", []string{space, withNL}},
		{"empty file between words", []string{noNL, empty, withNL}},
		{"several files", []string{one, noNL, multi, tail, withNL}},
	}

	wcTotal := func(flag string, files []string) string {
		t.Helper()
		out, err := exec.Command("wc", append([]string{flag}, files...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("wc %s %v: %v\n%s", flag, files, err, out)
		}
		lines := strings.Split(strings.TrimSpace(string(out)), "\n")
		fields := strings.Fields(lines[len(lines)-1])
		if len(fields) == 0 {
			t.Fatalf("wc %s %v printed %q", flag, files, out)
		}
		return fields[0]
	}

	orders := [][]string{
		{"demo-t1", "demo-t2"},
		{"demo-t2", "demo-t1"},
	}
	for _, order := range orders {
		t.Run(strings.Join(order, "_then_"), func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			clone := filepath.Join(dir, "repo")
			scripttest.Git(t, dir, "clone", "-q", a.repo, clone)
			for _, id := range order {
				scripttest.Git(t, clone, "checkout", "-q", "-B", "work", "origin/yard/"+id)
				scripttest.Git(t, clone, "rebase", "-q", "main")
				scripttest.Git(t, clone, "checkout", "-q", "main")
				scripttest.Git(t, clone, "merge", "-q", "--ff-only", "work")
			}
			bin := filepath.Join(dir, "tally")
			build := exec.Command("go", "build", "-o", bin, ".")
			build.Dir = clone
			if out, err := build.CombinedOutput(); err != nil {
				t.Fatalf("go build tally: %v\n%s", err, out)
			}

			for _, c := range cases {
				for _, mode := range []struct {
					name      string
					tallyArgs []string
					wcFlag    string
				}{
					{"lines", append([]string{"-l"}, c.files...), "-l"},
					{"words", c.files, "-w"},
				} {
					gotOut, err := exec.Command(bin, mode.tallyArgs...).CombinedOutput()
					if err != nil {
						t.Fatalf("%s (%s): tally %v: %v\n%s", c.name, mode.name, mode.tallyArgs, err, gotOut)
					}
					got := strings.TrimSpace(string(gotOut))
					want := wcTotal(mode.wcFlag, c.files)
					if got != want {
						t.Errorf("%s (%s): tally printed %q, wc %s printed %q", c.name, mode.name, got, mode.wcFlag, want)
					}
				}
			}
		})
	}
}

// Where an act cannot play its stage the bead is held, with a note that says so:
// a session that does nothing is what the yard takes for an agent that stalled.
func TestActsHoldWhatTheyCannotPlay(t *testing.T) {
	t.Parallel()
	a := newActsYard(t)
	// A copy of the acts with one that fails, as a patch that no longer
	// applies would.
	copied := filepath.Join(t.TempDir(), "acts")
	if out, err := exec.Command("cp", "-R", "acts", copied).CombinedOutput(); err != nil {
		t.Fatalf("copying acts/: %v\n%s", err, out)
	}
	a.acts = copied
	write(t, filepath.Join(copied, "9-broken", "new.sh"), "exit 3\n")
	write(t, filepath.Join(a.home, "demo", "acts.map"), "demo-t1 1-lines\ndemo-t2 9-broken\ndemo-t3 no-such-acts\n")
	a.trees["demo-nobody"] = a.trees["demo-t1"]

	for _, c := range []struct{ bead, stage, why string }{
		{"demo-t1", "approve", "a stage that has no act"},
		{"demo-nobody", "new", "a bead that is not in the map"},
		{"demo-t3", "new", "a bead whose acts are not there"},
		{"demo-t2", "new", "an act that fails"},
	} {
		calls, err := a.play(c.bead, c.stage)
		if err != nil {
			t.Errorf("%s: the act ended with an error, where it holds the bead and ends: %v", c.why, err)
		}
		if len(calls) != 2 || !strings.HasPrefix(calls[0], "bead note "+c.bead+" ") || calls[1] != "bead hold "+c.bead {
			t.Errorf("%s asked the yard %q, want a note and a hold", c.why, calls)
		}
	}
}

// A builder whose second round has no act, a bead a person sent back that
// nothing more was prepared for, says so and reports the stage done, so that
// the review that follows reads the branch as it stands.
func TestActsWithNothingMorePrepared(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("go"); err != nil {
		t.Fatal("the acts run the project's test command, which needs go, and go is not on PATH")
	}
	a := newActsYard(t)
	if _, err := a.play("demo-t4", "new"); err != nil {
		t.Fatal(err)
	}
	calls, err := a.play("demo-t4", "new")
	if err != nil {
		t.Fatal(err)
	}
	if len(calls) != 2 || !strings.HasPrefix(calls[0], "bead note demo-t4 -\nNothing more is prepared") || calls[1] != "bead done demo-t4" {
		t.Errorf("a second round with no act asked the yard %q, want a note that says so and the report", calls)
	}
	if n := git(t, a.trees["demo-t4"], "rev-list", "--count", "demo-start..HEAD"); n != "1" {
		t.Errorf("the branch has %s commits, want the first round's one", n)
	}
}
