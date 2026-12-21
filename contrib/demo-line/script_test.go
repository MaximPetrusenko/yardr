package demoline

// The tests of the demo-line script. It is driven in isolated yards
// (contrib/isolated-yard), never in the yard of whoever runs the tests: a bare
// one, with no herdr server, for what starts no agent, and for the one test
// that keeps an agent in its turn, a yard with a herdr server and a daemon
// and the stand-in agent that yard has in place of a model.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"yardr.dev/yardr/internal/scripttest"
	"yardr.dev/yardr/internal/storetest"
	"yardr.dev/yardr/internal/testload"
)

func TestMain(m *testing.M) {
	// The tests and scripts make hundreds of git calls, so on macOS use git
	// itself instead of the system shim. Inherited Git settings can make the
	// shim point somewhere else, so none reaches a call made by this suite.
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(name, "GIT_") {
			os.Unsetenv(name)
		}
	}
	testload.PreferRealGit()
	// The yards these tests make start servers of their own, and a daemon in
	// one. Naming this binary to them ends them with it, should it be killed
	// before its cleanup runs.
	storetest.NameTestBinary()
	os.Exit(m.Run())
}

// operator is the person of every yard here: the one who runs the script, and
// who decides in the line's people group.
const operator = "ada"

// defaultMachine is the condition the real groups' routes carry when the
// script is not told otherwise (DEMO_LINE_MACHINE, see its header).
const defaultMachine = "machine.load<80,machine.mem<90,machine.pressure<50"

// yard is an isolated yard the script runs against.
type yard struct {
	t   *testing.T
	dir string // D: D/e runs a command in the yard, and D/y is its home
}

func (y *yard) home() string { return filepath.Join(y.dir, "y") }

// repo is where the script makes the demo's repository.
func (y *yard) repo() string { return filepath.Join(y.home(), "demo", "repo") }

// isolatedYard runs contrib/isolated-yard/isolated-yard from the repository's
// root, where it builds yardr from.
func isolatedYard(t *testing.T, args ...string) (string, error) {
	t.Helper()
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(filepath.Join(root, "contrib", "isolated-yard", "isolated-yard"), args...)
	cmd.Dir = root
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

// newYard finishes a yard the script runs in: the script finds jq on the
// yard's PATH (which is its own bin and the system's directories only, and a
// machine's jq is not always in the latter), the yard is taken down when the
// test ends, should it fail before its own end, and the yard has its operator.
func newYard(t *testing.T, d string) *yard {
	t.Helper()
	t.Cleanup(func() {
		// The yard's watchdog may have removed it already, which the script
		// answers with "no yard at" (status 2): that is the end wanted.
		if _, err := os.Stat(d); err != nil {
			return
		}
		if out, err := isolatedYard(t, "down", d); err != nil && !strings.Contains(out, "isolated-yard: no yard at "+d) {
			t.Errorf("cleanup: isolated-yard down %s: %v\n%s", d, err, out)
		}
	})
	jq, err := exec.LookPath("jq")
	if err != nil {
		t.Fatal("the demo-line script needs jq, which is not on PATH: install it from its own page, https://jqlang.org/download/")
	}
	if err := os.Symlink(jq, filepath.Join(d, "bin", "jq")); err != nil {
		t.Fatal(err)
	}
	y := &yard{t: t, dir: d}
	y.must("yardr", "init", "--harness", "claude", "--operator", operator, "--no-chat")
	return y
}

// bareYard makes a yard with no herdr server: nothing in it can open a pane,
// so nothing the script does there starts an agent. It has a stand-in for the
// herdr program (herdrstub_test.go), which is what `up` proves a replay in.
func bareYard(t *testing.T) *yard {
	t.Helper()
	if testing.Short() {
		t.Skip("the test builds the tree's binary and drives it in a yard of its own, which a short run omits (docs/testing.md, A short run)")
	}
	t.Parallel()
	out, err := isolatedYard(t, "bare")
	if err != nil {
		t.Fatalf("isolated-yard bare: %v\n%s", err, out)
	}
	lines := strings.Split(out, "\n")
	d := lines[len(lines)-1]
	if !strings.HasPrefix(d, "/tmp/iy.") {
		t.Fatalf("isolated-yard bare printed %q", out)
	}
	y := newYard(t, d)
	installStubHerdr(t, y)
	return y
}

// herdrYard makes a yard with a herdr server of its own and its daemon, in
// which a group at limit 1 starts the stand-in agent for a bead in its stage.
// It has no yardmaster: the crew member is stopped before the daemon starts,
// so the stand-in that takes the first prompt of a yard is not there to wait
// for, and the only agents are the ones a test asks for. The yard is
// isolated: a pane of its herdr finds the stand-in as `claude`, and its agent
// list is empty, which isolated-yard up proves and this test checks for.
func herdrYard(t *testing.T) *yard {
	t.Helper()
	// The yard needs herdr, and the test with it takes about 40 s, so the
	// test runs in the quiet run only, as the isolated-yard suite's herdr
	// tests do (docs/testing.md R6).
	if os.Getenv("YARDR_QUIET_RUN") == "" {
		t.Skip("the test's yard needs herdr and the test takes about 40 s, so it runs in the quiet run only, which sets YARDR_QUIET_RUN=1 (docs/testing.md R6)")
	}
	if testing.Short() {
		t.Skip("the test builds the tree's binary and drives it in a yard of its own, which a short run omits (docs/testing.md, A short run)")
	}
	t.Parallel()
	out, err := isolatedYard(t, "up")
	if err != nil {
		t.Fatalf("isolated-yard up: %v\n%s", err, out)
	}
	m := regexp.MustCompile(`(?m)^isolated yard: (/tmp/iy\.\S+)\s`).FindStringSubmatch(out)
	if m == nil {
		t.Fatalf("isolated-yard up named no yard:\n%s", out)
	}
	d := m[1]
	y := newYard(t, d)
	for _, proof := range []string{"command -v claude, in a pane: " + d + "/bin/claude", `"agents":[]`} {
		if !strings.Contains(out, proof) {
			t.Fatalf("isolated-yard up did not show the yard isolated: no %q in\n%s", proof, out)
		}
	}
	y.must("yardr", "crew", "stop", "yardmaster")
	y.must("yardr", "daemon", "start")
	return y
}

// run runs a command inside the yard through its wrapper, as its operator,
// with the environment given added, and returns what it printed (its two
// streams together) and its exit status. The wrapper is `env -i`: the command
// has nothing of this test's own environment, so the yard is the only one it
// can reach.
func (y *yard) run(env []string, name string, args ...string) (string, int) {
	y.t.Helper()
	// The fuse is against a hang. The program has its own deadlines (the
	// script's wait is its input, set where a test needs it short).
	ctx, cancel := context.WithTimeout(context.Background(), testload.Scale(5*time.Minute))
	defer cancel()
	argv := append([]string{"env", "YARDR_ACTOR=" + operator}, env...)
	argv = append(argv, name)
	argv = append(argv, args...)
	cmd := exec.CommandContext(ctx, filepath.Join(y.dir, "e"), argv...)
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	switch {
	case err == nil:
		return string(out), 0
	case ctx.Err() != nil:
		y.t.Fatalf("%s %s did not end in time:\n%s", name, strings.Join(args, " "), out)
	case errors.As(err, &exit):
		return string(out), exit.ExitCode()
	}
	y.t.Fatalf("%s %s: %v\n%s", name, strings.Join(args, " "), err, out)
	return "", 0
}

// must is run for a command that has to succeed.
func (y *yard) must(name string, args ...string) string {
	y.t.Helper()
	out, status := y.run(nil, name, args...)
	if status != 0 {
		y.t.Fatalf("%s %s: exit status %d\n%s", name, strings.Join(args, " "), status, out)
	}
	return out
}

// jsonText is what `yardr --json args` prints on its standard output.
func (y *yard) jsonText(args ...string) string {
	y.t.Helper()
	cmd := exec.Command(filepath.Join(y.dir, "e"), append([]string{"env", "YARDR_ACTOR=" + operator, "yardr", "--json"}, args...)...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		y.t.Fatalf("yardr --json %s: %v\n%s%s", strings.Join(args, " "), err, out, stderr.Bytes())
	}
	return string(out)
}

// json decodes what `yardr --json args` prints.
func (y *yard) json(v any, args ...string) {
	y.t.Helper()
	out := y.jsonText(args...)
	if err := json.Unmarshal([]byte(out), v); err != nil {
		y.t.Fatalf("yardr --json %s: %v\n%s", strings.Join(args, " "), err, out)
	}
}

// line runs the script, with the environment given added to what lineEnv has.
func (y *yard) line(env []string, args ...string) (string, int) {
	y.t.Helper()
	script, err := filepath.Abs("demo-line")
	if err != nil {
		y.t.Fatal(err)
	}
	return y.run(append(y.lineEnv(), env...), script, args...)
}

// mustLine is line for a command that has to succeed.
func (y *yard) mustLine(env []string, args ...string) string {
	y.t.Helper()
	out, status := y.line(env, args...)
	if status != 0 {
		y.t.Fatalf("demo-line %s: exit status %d\n%s", strings.Join(args, " "), status, out)
	}
	return out
}

// What yardr --json prints of the things the tests read.
type (
	groupJSON struct {
		Name    string         `json:"name"`
		Runner  string         `json:"runner"`
		Limit   int            `json:"limit"`
		Members []string       `json:"members"`
		Config  map[string]any `json:"config"`
	}
	routeJSON struct {
		ID    string `json:"id"`
		Stage string `json:"stage"`
		Depot string `json:"depot"`
		Label string `json:"label"`
		Group string `json:"group"`
		When  string `json:"when"`
		Else  []struct {
			Name string `json:"name"`
		} `json:"else"`
	}
	beadJSON struct {
		ID          string   `json:"id"`
		Title       string   `json:"title"`
		Stage       string   `json:"stage"`
		Status      string   `json:"status"`
		Depot       string   `json:"depot"`
		CloseReason string   `json:"close_reason"`
		Labels      []string `json:"labels"`
	}
	sessionJSON struct {
		ID     string `json:"id"`
		Bead   string `json:"bead"`
		Group  string `json:"group"`
		Runner string `json:"runner"`
	}
)

// groups is the yard's groups by name.
func (y *yard) groups() map[string]groupJSON {
	y.t.Helper()
	var list []groupJSON
	y.json(&list, "group", "list")
	byName := map[string]groupJSON{}
	for _, g := range list {
		byName[g.Name] = g
	}
	return byName
}

// routes is the routes the yard holds for a depot.
func (y *yard) routes(depot string) []routeJSON {
	y.t.Helper()
	var list struct {
		Routes []routeJSON `json:"routes"`
	}
	y.json(&list, "route", "list", "--depot", depot)
	return list.Routes
}

// beads is a depot's beads, the closed ones too where all is set.
func (y *yard) beads(depot string, all bool) []beadJSON {
	y.t.Helper()
	args := []string{"bead", "list", "--depot", depot}
	if all {
		args = append(args, "--all")
	}
	var list []beadJSON
	y.json(&list, args...)
	return list
}

// openBeads is the ids of a depot's open beads, in the order the yard lists.
func (y *yard) openBeads(depot string) []string {
	y.t.Helper()
	var ids []string
	for _, b := range y.beads(depot, false) {
		if b.Status == "open" {
			ids = append(ids, b.ID)
		}
	}
	return ids
}

// git runs git in dir, in a hermetic environment, and returns what it printed.
func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = scripttest.GitEnv()
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s in %s: %v\n%s", strings.Join(args, " "), dir, err, out)
	}
	return strings.TrimSpace(string(out))
}

// write makes a file, and the directories above it.
func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// exists says whether a path stands.
func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// samePlace says whether two paths name one directory, links resolved: a yard
// in /tmp is in /private/tmp on macOS.
func samePlace(t *testing.T, a, b string) bool {
	t.Helper()
	ra, err := filepath.EvalSymlinks(a)
	if err != nil {
		t.Fatal(err)
	}
	rb, err := filepath.EvalSymlinks(b)
	if err != nil {
		t.Fatal(err)
	}
	return ra == rb
}

// wait polls cond until it holds. The deadline is a fuse against a hang; the
// test waits for the effect.
func wait(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(testload.Scale(90 * time.Second))
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("never saw %s", what)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// beadTitles is the title of each of the four beads the script makes: the
// first line of each file in beads/.
func beadTitles(t *testing.T) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join("beads", "*.md"))
	if err != nil || len(files) != 4 {
		t.Fatalf("beads/ holds %d files (%v), want 4", len(files), err)
	}
	var titles []string
	for _, file := range files {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		title, _, _ := strings.Cut(string(raw), "\n")
		titles = append(titles, title)
	}
	return titles
}

// replayedMark starts the title of a bead made for a replay.
const replayedMark = "Replayed · "

// atStart checks the demo as `reset` leaves it: the four beads open in
// backlog and nothing else open, every bead it closed closed for the reason
// reset, and the repository at the tag demo-start with nothing of an earlier
// run left in it, in a branch, a worktree or a file of the checkout, the
// ignored ones too.
func atStart(t *testing.T, y *yard, closed int) {
	t.Helper()
	atStartOf(t, y, closed, false)
}

// atStartOf is atStart for a reset that made replayed beads, or not: a
// replayed bead carries the label replayed and a title that starts with the
// mark, and another has neither.
func atStartOf(t *testing.T, y *yard, closed int, replayed bool) {
	t.Helper()
	var titles []string
	var nclosed int
	for _, b := range y.beads("demo", true) {
		switch b.Status {
		case "open":
			if b.Stage != "backlog" {
				t.Errorf("bead %s is open in %s, want backlog", b.ID, b.Stage)
			}
			if has := slices.Contains(b.Labels, "replayed"); has != replayed {
				t.Errorf("bead %s has the labels %q, want the label replayed: %v", b.ID, b.Labels, replayed)
			}
			titles = append(titles, b.Title)
		case "closed":
			nclosed++
			if b.CloseReason != "reset" {
				t.Errorf("bead %s is closed with reason %q, want reset", b.ID, b.CloseReason)
			}
		default:
			t.Errorf("bead %s is %s", b.ID, b.Status)
		}
	}
	slices.Sort(titles)
	want := beadTitles(t)
	if replayed {
		for i := range want {
			want[i] = replayedMark + want[i]
		}
	}
	slices.Sort(want)
	if !slices.Equal(titles, want) {
		t.Errorf("the open beads are\n%q\nwant the four of beads/\n%q", titles, want)
	}
	if nclosed != closed {
		t.Errorf("%d beads are closed, want %d", nclosed, closed)
	}

	repo := y.repo()
	if tip, start := git(t, repo, "rev-parse", "main"), git(t, repo, "rev-parse", "demo-start^{commit}"); tip != start {
		t.Errorf("main is at %s, want demo-start at %s", tip, start)
	}
	if head := git(t, repo, "rev-parse", "--abbrev-ref", "HEAD"); head != "main" {
		t.Errorf("the repository is on %s, want main", head)
	}
	if left := git(t, repo, "status", "--porcelain", "--ignored"); left != "" {
		t.Errorf("the checkout is not clean:\n%s", left)
	}
	if left := git(t, repo, "branch", "--list", "yard/*"); left != "" {
		t.Errorf("a branch of a bead is left:\n%s", left)
	}
	if trees := git(t, repo, "worktree", "list", "--porcelain"); strings.Count(trees, "worktree ") != 1 {
		t.Errorf("a worktree is left:\n%s", trees)
	}
}

// wantRoutes is the depot's own routes the script makes: where each stage of
// the line goes, and where a replayed run goes in place of the real groups.
// real marks the groups that start a model, whose routes carry the machine's
// condition.
var wantRoutes = []struct {
	stage, label, group string
	real                bool
}{
	{"backlog", "", "demo-decisions", false},
	{"new", "", "demo-builders", true},
	{"review", "", "demo-reviewers", true},
	{"approve", "", "demo-decisions", false},
	{"approved", "", "demo-assembly", false},
	{"new", "replayed", "demo-replay", false},
	{"review", "replayed", "demo-replay", false},
}

// checkRoutes checks the depot's routes against wantRoutes, the real groups'
// under the condition when, and returns the id of each by stage and label.
func checkRoutes(t *testing.T, routes []routeJSON, when string) map[string]string {
	t.Helper()
	ids := map[string]string{}
	for _, want := range wantRoutes {
		key := want.stage + "/" + want.label
		var got []routeJSON
		for _, r := range routes {
			if r.Depot == "demo" && r.Stage == want.stage && r.Label == want.label {
				got = append(got, r)
			}
		}
		if len(got) != 1 {
			t.Errorf("the depot has %d routes for %s, want 1: %+v", len(got), key, got)
			continue
		}
		r := got[0]
		ids[key] = r.ID
		wantWhen := ""
		if want.real {
			wantWhen = when
		}
		var elses []string
		for _, e := range r.Else {
			elses = append(elses, e.Name)
		}
		var wantElse []string
		if wantWhen != "" {
			wantElse = []string{"wait"}
		}
		if r.Group != want.group || r.When != wantWhen || !slices.Equal(elses, wantElse) {
			t.Errorf("the route for %s sends to %s when %q else %q, want %s when %q else %q",
				key, r.Group, r.When, elses, want.group, wantWhen, wantElse)
		}
	}
	if len(routes) != len(wantRoutes) {
		t.Errorf("the depot has %d routes, want %d: %+v", len(routes), len(wantRoutes), routes)
	}
	return ids
}

// `up` makes the depot, the line's groups and the depot's own routes, with
// every group that starts an agent at limit 0, so that a demo takes no slot
// and no quota of real work until it is let go. It is made to run again: the
// second up leaves what the first made, the routes keeping their ids, and it
// puts back what the first left, which is where the machine's condition comes
// from or goes.
func TestUp(t *testing.T) {
	y := bareYard(t)

	// With no condition (the variable empty), the real groups' routes carry
	// none.
	out := y.mustLine([]string{"DEMO_LINE_MACHINE="}, "up")
	if !strings.Contains(out, "5 groups (all agent groups paused), 7 routes") {
		t.Errorf("demo-line up said:\n%s", out)
	}
	var depot struct{ Path, Base, Test string }
	y.json(&depot, "depot", "show", "demo")
	if !samePlace(t, depot.Path, y.repo()) || depot.Base != "main" || depot.Test != "./test" {
		t.Errorf("the depot is %+v, want %s on main with ./test", depot, y.repo())
	}
	if tip, start := git(t, y.repo(), "rev-parse", "HEAD"), git(t, y.repo(), "rev-parse", "demo-start^{commit}"); tip != start {
		t.Errorf("the repository is at %s, want demo-start at %s", tip, start)
	}

	groups := y.groups()
	for _, name := range []string{"demo-builders", "demo-reviewers", "demo-replay"} {
		g, ok := groups[name]
		if !ok || g.Runner != "herdr" || g.Limit != 0 {
			t.Errorf("group %s is %+v, want a herdr group at limit 0", name, g)
		}
	}
	for _, name := range []string{"demo-builders", "demo-reviewers"} {
		if model := groups[name].Config["model"]; model != "claude-haiku-5-5" {
			t.Errorf("group %s has model %v, want the cheapest the demo needs", name, model)
		}
	}
	if g := groups["demo-decisions"]; g.Runner != "manual" || !slices.Equal(g.Members, []string{operator}) {
		t.Errorf("group demo-decisions is %+v, want the operator alone", g)
	}
	if g := groups["demo-assembly"]; g.Runner != "exec" {
		t.Errorf("group demo-assembly is %+v, want an exec group", g)
	}
	ids := checkRoutes(t, y.routes("demo"), "")

	// The default condition, set on the routes that are there, which keep
	// their ids; and the same again, which changes nothing.
	for range 2 {
		y.mustLine(nil, "up")
		if again := checkRoutes(t, y.routes("demo"), defaultMachine); !maps.Equal(again, ids) {
			t.Errorf("the routes' ids are %v after a second up, were %v", again, ids)
		}
	}
	// None takes the place of the one that stands.
	y.mustLine([]string{"DEMO_LINE_MACHINE="}, "up")
	if again := checkRoutes(t, y.routes("demo"), ""); !maps.Equal(again, ids) {
		t.Errorf("the routes' ids are %v after the condition was dropped, were %v", again, ids)
	}
}

// oldSeedTest is the project's test command as the seed held it when the demo
// first had one, which a repository made then still holds: it looks only
// beside itself, so the landing, which runs a copy of it from a temporary
// directory, tested that directory.
const oldSeedTest = `#!/bin/sh
# The project's test command: no Go file is left unformatted, and the tests
# pass. It runs from any directory and prints nothing but go test's own
# summary when both hold.
#
# Without Go on PATH it exits 2 and says so, where the shell would exit 127
# with only its own words. Exit 2 is how a test command says it could not run
# at all, and 1 is how it says a test failed, so whatever runs it can tell a
# machine that lacks Go from a change that broke the project.
set -eu

for tool in go gofmt; do
	if ! command -v "$tool" >/dev/null 2>&1; then
		echo "test: cannot run: $tool is not on PATH" >&2
		exit 2
	fi
done

cd "$(dirname "$0")" || exit 1

unformatted=$(gofmt -l .)
if [ -n "$unformatted" ]; then
	echo "gofmt would change these files; run gofmt -w on them:" >&2
	echo "$unformatted" >&2
	exit 1
fi

go test ./...
`

// The repository is made once and kept, so one made before the seed changed
// holds the old project. `up` and `status` say so in one line that names the
// first path that differs, and change nothing: removing a person's repository
// is theirs to do. A repository from the seed as it is gets no such line, nor
// does one beside a binary that somebody built in the seed's directory, which
// the repository leaves out as well.
func TestUpAndStatusNameAnOlderSeed(t *testing.T) {
	y := bareYard(t)
	repo := y.repo()
	said := func(out string) []string {
		var lines []string
		for _, l := range strings.Split(out, "\n") {
			if strings.Contains(l, "was made from an older seed") {
				lines = append(lines, l)
			}
		}
		return lines
	}
	line := func(path string) []string {
		return []string{"demo: " + repo + " was made from an older seed (" + path + "); remove it and run demo-line up again"}
	}
	// state is everything of the repository that a run of the script could
	// change: where its refs are, what its tree holds and how many objects.
	state := func() string {
		return git(t, repo, "rev-parse", "HEAD", "demo-start", "main") + "\n" +
			git(t, repo, "status", "--porcelain") + "\n" + git(t, repo, "count-objects", "-v")
	}
	// remake puts the repository's one commit where an earlier `up` left it,
	// the seed's files with the changes asked for, and the tag on it.
	remake := func(change map[string]string, remove ...string) {
		t.Helper()
		entries, err := os.ReadDir(repo)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			if e.Name() != ".git" {
				if err := os.RemoveAll(filepath.Join(repo, e.Name())); err != nil {
					t.Fatal(err)
				}
			}
		}
		if out, err := exec.Command("cp", "-R", "seed/.", repo).CombinedOutput(); err != nil {
			t.Fatalf("cp seed: %v\n%s", err, out)
		}
		for name, text := range change {
			write(t, filepath.Join(repo, name), text)
			if err := os.Chmod(filepath.Join(repo, name), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		for _, name := range remove {
			if err := os.Remove(filepath.Join(repo, name)); err != nil {
				t.Fatal(err)
			}
		}
		git(t, repo, "add", "-A")
		git(t, repo, "-c", "user.name=demo", "-c", "user.email=demo@example.invalid", "-c", "commit.gpgsign=false",
			"commit", "-q", "--amend", "-m", "Start the demo project")
		git(t, repo, "tag", "-f", "demo-start")
	}

	// From the seed as it is.
	if out := y.mustLine(nil, "up"); len(said(out)) != 0 {
		t.Errorf("demo-line up of a new repository said it was from an older seed:\n%s", out)
	}
	if out := y.mustLine(nil, "status"); len(said(out)) != 0 {
		t.Errorf("demo-line status of a new repository said it was from an older seed:\n%s", out)
	}
	built := t.TempDir()
	if out, err := exec.Command("cp", "-R", ".", built).CombinedOutput(); err != nil {
		t.Fatalf("cp: %v\n%s", err, out)
	}
	write(t, filepath.Join(built, "seed", "tally"), "a binary somebody built\n")
	if out, status := y.run(y.lineEnv(), filepath.Join(built, "demo-line"), "status"); status != 0 || len(said(out)) != 0 {
		t.Errorf("demo-line status beside a built binary in seed/: exit status %d, said %q about an older seed", status, said(out))
	}

	// The repository of an earlier `up`: the old test command. Both say so, in
	// the same words and with the exit status they had, and leave it as it was.
	remake(map[string]string{"test": oldSeedTest})
	before := state()
	for _, cmd := range []string{"up", "status"} {
		if got := said(y.mustLine(nil, cmd)); !slices.Equal(got, line("test")) {
			t.Errorf("demo-line %s of a repository with the old test command said %q about the seed, want %q", cmd, got, line("test"))
		}
	}
	if after := state(); after != before {
		t.Errorf("the repository was changed:\n%s\nwas\n%s", after, before)
	}

	// A file the seed has and the repository lacks, and a file the repository
	// has and the seed lacks, are different too; and a repository made some
	// other way that holds the seed's files holds the seed, and is not named.
	remake(nil, "main.go")
	if got := said(y.mustLine(nil, "status")); !slices.Equal(got, line("main.go")) {
		t.Errorf("demo-line status of a repository with no main.go said %q, want %q", got, line("main.go"))
	}
	remake(map[string]string{"extra.txt": "not the seed's\n"})
	if got := said(y.mustLine(nil, "status")); !slices.Equal(got, line("extra.txt")) {
		t.Errorf("demo-line status of a repository with an extra file said %q, want %q", got, line("extra.txt"))
	}
	remake(nil)
	if got := said(y.mustLine(nil, "status")); len(got) != 0 {
		t.Errorf("demo-line status of a repository that holds the seed said %q", got)
	}
}

// `go` lets the real groups work (limit 1), `stop` pauses every agent group
// again, and `up` after either leaves the demo paused: a demo that was let go
// and forgotten does not go on taking a slot of the yard.
func TestGoStopAndStatus(t *testing.T) {
	y := bareYard(t)
	y.mustLine([]string{"DEMO_LINE_MACHINE="}, "up")
	limits := func() map[string]int {
		limits := map[string]int{}
		for name, g := range y.groups() {
			limits[name] = g.Limit
		}
		return limits
	}
	paused := func(want bool) {
		t.Helper()
		got := limits()
		for _, name := range []string{"demo-builders", "demo-reviewers"} {
			if (got[name] == 0) != want {
				t.Errorf("group %s is at limit %d, want paused: %v", name, got[name], want)
			}
		}
		if got["demo-replay"] != 0 {
			t.Errorf("the replay group is at limit %d, want 0 until a replay is asked for", got["demo-replay"])
		}
	}
	paused(true)
	if out := y.mustLine(nil, "status"); !strings.Contains(out, "group demo-builders: limit 0 (paused)") {
		t.Errorf("demo-line status after up:\n%s", out)
	}

	y.mustLine(nil, "go")
	paused(false)
	if out := y.mustLine(nil, "status"); !strings.Contains(out, "group demo-builders: limit 1\n") || !strings.Contains(out, "no agent at work") {
		t.Errorf("demo-line status after go:\n%s", out)
	}
	y.mustLine(nil, "stop")
	paused(true)
	y.mustLine(nil, "go")
	y.mustLine([]string{"DEMO_LINE_MACHINE="}, "up")
	paused(true)

	// What is not a command is refused, and nothing is changed by it.
	for _, args := range [][]string{nil, {"launch"}, {"up", "now"}, {"reset", "--force"}} {
		if out, status := y.line(nil, args...); status != 2 || !strings.Contains(out, "usage: demo-line") {
			t.Errorf("demo-line %v: exit status %d, want 2 and the usage\n%s", args, status, out)
		}
	}
}

// `reset` puts the depot back to its start whatever the last run left in it,
// as often as it is asked: its open beads closed with the reason reset, the
// branches of beads gone, the checkout at the tag demo-start, clean, and the
// four beads in backlog. A second reset in a row leaves the same.
func TestResetTwice(t *testing.T) {
	y := bareYard(t)
	y.mustLine([]string{"DEMO_LINE_MACHINE="}, "up")
	out := y.mustLine(nil, "reset")
	if !strings.Contains(out, "closed 0 beads") || !strings.Contains(out, "4 beads in backlog") {
		t.Errorf("the first reset, of a depot that has no bead, said:\n%s", out)
	}
	atStart(t, y, 0)

	// A run's leavings: a bead moved on, with a branch of its own, a commit
	// that landed on the base, and files in the checkout: one a build left
	// where the project's .gitignore does not list it, and one it does.
	repo := y.repo()
	id := y.openBeads("demo")[0]
	y.must("yardr", "bead", "advance", id, "--to", "new")
	git(t, repo, "branch", "yard/"+id)
	write(t, filepath.Join(repo, "landed.txt"), "a landing\n")
	git(t, repo, "add", "landed.txt")
	git(t, repo, "commit", "-q", "-m", "Land something")
	write(t, filepath.Join(repo, "scratch.txt"), "left behind\n")
	write(t, filepath.Join(repo, "tally"), "a binary the project ignores\n")
	// A branch of the demo that is not a bead's is not for the reset to
	// delete.
	git(t, repo, "branch", "keep-me", "demo-start")

	out = y.mustLine(nil, "reset")
	if !strings.Contains(out, "closed 4 beads") || !strings.Contains(out, "4 beads in backlog") {
		t.Errorf("the second reset said:\n%s", out)
	}
	atStart(t, y, 4)
	if branches := git(t, repo, "branch", "--list", "keep-me"); branches == "" {
		t.Error("reset deleted a branch that is not a bead's")
	}

	// And again at once.
	out = y.mustLine(nil, "reset")
	if !strings.Contains(out, "closed 4 beads") || !strings.Contains(out, "4 beads in backlog") {
		t.Errorf("the third reset said:\n%s", out)
	}
	atStart(t, y, 8)
}

// A reset reads and writes nothing of another depot: not its beads, whose ids
// may begin as the demo's do (demo-extra's begin with demo-, as a bead of any
// depot named for the demo would), not its repository's branches, worktrees
// and files, and not its worktrees' files.
func TestResetLeavesAnotherDepotAlone(t *testing.T) {
	y := bareYard(t)
	y.mustLine([]string{"DEMO_LINE_MACHINE="}, "up")
	y.mustLine(nil, "reset")

	other := scripttest.SeedRepo(t)
	y.must("yardr", "depot", "add", "demo-extra", other, "--base", "main")
	var made struct {
		ID string `json:"id"`
	}
	var ids []string
	for _, title := range []string{"Extra work", "More extra work"} {
		y.json(&made, "bead", "create", title, "--depot", "demo-extra")
		ids = append(ids, made.ID)
	}
	for _, id := range ids {
		if !strings.HasPrefix(id, "demo-") {
			t.Fatalf("a bead of depot demo-extra is %s, which does not begin as the demo's do, so the test would prove nothing", id)
		}
	}
	// One of them has its branch, and its worktree with a change in it that
	// no one committed, as a bead has in the middle of its work; the
	// repository has a file no one added.
	tree := filepath.Join(y.home(), "worktrees", "demo-extra", ids[0])
	git(t, other, "worktree", "add", "-q", "-b", "yard/"+ids[0], tree)
	write(t, filepath.Join(tree, "work.txt"), "in the middle of it\n")
	git(t, tree, "add", "work.txt")
	git(t, tree, "commit", "-q", "-m", "Part of the work")
	write(t, filepath.Join(tree, "unsaved.txt"), "not committed\n")
	write(t, filepath.Join(other, "scratch.txt"), "not added\n")

	state := func() []string {
		return []string{
			y.jsonText("bead", "list", "--depot", "demo-extra", "--all"),
			git(t, other, "for-each-ref"),
			git(t, other, "worktree", "list", "--porcelain"),
			git(t, other, "status", "--porcelain", "--ignored"),
			git(t, tree, "status", "--porcelain", "--ignored"),
			git(t, other, "rev-parse", "HEAD"),
		}
	}
	before := state()

	// The demo has a bead moved on and a branch of its own for the reset to
	// deal with, so that it is seen to run.
	demo := y.openBeads("demo")[0]
	y.must("yardr", "bead", "advance", demo, "--to", "new")
	git(t, y.repo(), "branch", "yard/"+demo)
	y.mustLine(nil, "reset")
	atStart(t, y, 4)

	after := state()
	for i := range before {
		if before[i] != after[i] {
			t.Errorf("a reset changed what is of depot demo-extra (item %d of its state):\nbefore\n%s\nafter\n%s", i, before[i], after[i])
		}
	}
	if !exists(filepath.Join(tree, "unsaved.txt")) || !exists(filepath.Join(other, "scratch.txt")) {
		t.Error("a reset removed a file of the other depot")
	}
	for _, b := range y.beads("demo-extra", false) {
		if b.Status != "open" {
			t.Errorf("bead %s of depot demo-extra is %s after a reset of the demo", b.ID, b.Status)
		}
	}
}

// A bead of the demo that has its agent's work to do is shown with the route
// that sends it there, and that route is the demo's own: what a viewer is
// shown of a bead in new says where the demo's line sends it, and not a
// default of the yard that happens to serve the stage.
func TestBeadShowNamesTheDemosRoute(t *testing.T) {
	y := bareYard(t)
	y.mustLine(nil, "up")
	y.mustLine(nil, "reset")
	id := y.openBeads("demo")[0]
	y.must("yardr", "bead", "advance", id, "--to", "new")

	routes := checkRoutes(t, y.routes("demo"), defaultMachine)
	shown := y.must("yardr", "bead", "show", id)
	// `up` leaves the agent groups paused, and a group's pause holds a bead
	// hard whichever route names the group, so the line says "hard." first.
	want := "waits: hard. for demo-builders (paused) by route " + routes["new/"] + " (depot demo)"
	if !strings.Contains(shown, want) {
		t.Errorf("yardr bead show %s does not say %q:\n%s", id, want, shown)
	}
}

// A depot called demo that is not the demo's (not at the demo's repository) is
// somebody's project: no command of the script touches it or the yard for it,
// and each says so and stops with the status 2 that is for what stopped it.
func TestADepotNamedDemoThatIsNotTheDemos(t *testing.T) {
	y := bareYard(t)
	other := scripttest.SeedRepo(t)
	y.must("yardr", "depot", "add", "demo", other, "--base", "main")
	var made struct {
		ID string `json:"id"`
	}
	y.json(&made, "bead", "create", "Somebody's work", "--depot", "demo")
	before := y.jsonText("bead", "list", "--depot", "demo", "--all")
	groups := len(y.groups())

	for _, command := range []string{"up", "reset", "send", "go", "stop", "status"} {
		out, status := y.line(nil, command)
		if status != 2 || !strings.Contains(out, "depot demo is") || !strings.Contains(out, "nothing was changed") {
			t.Errorf("demo-line %s: exit status %d, want 2 and the words that the depot is not the demo's and nothing was changed\n%s", command, status, out)
		}
	}
	if after := y.jsonText("bead", "list", "--depot", "demo", "--all"); after != before {
		t.Errorf("the beads of the depot changed:\nbefore %s\nafter %s", before, after)
	}
	if got := len(y.groups()); got != groups {
		t.Errorf("the yard has %d groups, had %d: a command of the script made some", got, groups)
	}
	if len(y.routes("demo")) != 0 {
		t.Error("a command of the script made routes for a depot that is not the demo's")
	}
	if exists(y.repo()) {
		t.Error("up made the demo's repository beside a depot that is not the demo's")
	}
	if left := git(t, other, "status", "--porcelain", "--ignored"); left != "" {
		t.Errorf("the repository of the depot is changed:\n%s", left)
	}
}

// stillThere is what a reset that gave up must leave as it found it: the base
// and the worktrees of the repository, and the branch of each bead named.
type stillThere struct {
	base, trees string
	branches    map[string]string
}

func takeStill(t *testing.T, y *yard, branches ...string) stillThere {
	t.Helper()
	repo := y.repo()
	still := stillThere{
		base:     git(t, repo, "rev-parse", "main"),
		trees:    git(t, repo, "worktree", "list", "--porcelain"),
		branches: map[string]string{},
	}
	for _, branch := range branches {
		still.branches[branch] = git(t, repo, "rev-parse", branch)
	}
	return still
}

// checkStill checks that a reset that gave up left the repository as it was,
// the files in the worktrees and on the base, and the groups paused and the
// beads closed as the reset's second step leaves them.
func checkStill(t *testing.T, y *yard, before stillThere, files ...string) {
	t.Helper()
	var branches []string
	for branch := range before.branches {
		branches = append(branches, branch)
	}
	if now := takeStill(t, y, branches...); !maps.Equal(now.branches, before.branches) || now.base != before.base || now.trees != before.trees {
		t.Errorf("a reset that gave up changed the repository:\nbefore %+v\nafter  %+v", before, now)
	}
	for _, file := range append(files, filepath.Join(y.repo(), "landed.txt")) {
		if !exists(file) {
			t.Errorf("a reset that gave up removed %s", file)
		}
	}
	if open := y.openBeads("demo"); len(open) != 0 {
		t.Errorf("the beads open after a reset that gave up are %v, want none: the reset made no bead while an agent was there", open)
	}
	groups := y.groups()
	for _, name := range []string{"demo-builders", "demo-reviewers", "demo-replay"} {
		if limit := groups[name].Limit; limit != 0 {
			t.Errorf("group %s is at limit %d after a reset that gave up, want 0", name, limit)
		}
	}
}

// landOnBase commits a file on the base, as a landing does, so that a reset
// that did not wait would be seen to move it back.
func landOnBase(t *testing.T, y *yard) {
	t.Helper()
	repo := y.repo()
	write(t, filepath.Join(repo, "landed.txt"), "a landing\n")
	git(t, repo, "add", "landed.txt")
	git(t, repo, "commit", "-q", "-m", "Land something")
}

// addWorktree makes a worktree of the demo's repository on a branch of its
// own, with a commit on it and a file no one committed, as the daemon leaves
// one in the middle of a bead's work.
func addWorktree(t *testing.T, y *yard, tree, branch string) {
	t.Helper()
	git(t, y.repo(), "worktree", "add", "-q", "-b", branch, tree)
	write(t, filepath.Join(tree, "work.txt"), "in the middle of it\n")
	git(t, tree, "add", "work.txt")
	git(t, tree, "commit", "-q", "-m", "Part of the work")
	write(t, filepath.Join(tree, "unsaved.txt"), "not committed\n")
}

// A worktree of the repository that no bead of the demo made (a person's own,
// say) is not for a reset to remove, and it is not for the reset to move on
// either: it gives up with the status 1 and names it, with the branch, the
// worktree and the base as they were; once the worktree is gone the same
// reset goes through. This is the script's waiting and giving up in the gate,
// with no daemon to make an agent's worktree: the last test below makes the
// agents.
func TestResetWithAWorktreeNoBeadMade(t *testing.T) {
	y := bareYard(t)
	y.mustLine([]string{"DEMO_LINE_MACHINE="}, "up")
	y.mustLine(nil, "reset")
	landOnBase(t, y)
	tree := filepath.Join(y.dir, "my-checkout")
	addWorktree(t, y, tree, "my-branch")
	before := takeStill(t, y, "my-branch")

	out, status := y.line([]string{"DEMO_LINE_WAIT=2"}, "reset")
	if status != 1 || !strings.Contains(out, "my-checkout") || !strings.Contains(out, "no bead of the demo made") {
		t.Errorf("demo-line reset with a worktree no bead made: exit status %d, want 1 and the worktree named\n%s", status, out)
	}
	checkStill(t, y, before, filepath.Join(tree, "unsaved.txt"))

	git(t, y.repo(), "worktree", "remove", "--force", tree)
	if out, status := y.line([]string{"DEMO_LINE_WAIT=2"}, "reset"); status != 0 {
		t.Fatalf("demo-line reset with the worktree gone: exit status %d\n%s", status, out)
	}
	atStart(t, y, 4)
	if exists(filepath.Join(y.repo(), "landed.txt")) {
		t.Error("the commit that landed on the base is still there after a reset that went through")
	}
}

// The daemon keeps the worktree of a closed bead when something in it is not
// committed, and keeps it for good: it makes one attempt, as the bead closes.
// A bead of the demo whose agent has stopped and whose worktree stands is such
// a bead's, and nothing in it is worth keeping from a reset, which deletes
// the branch too: the reset removes it, so that it does not fail every time
// after a run that stopped in the middle of a bead.
func TestResetRemovesAWorktreeTheDaemonKept(t *testing.T) {
	y := bareYard(t)
	y.mustLine([]string{"DEMO_LINE_MACHINE="}, "up")
	y.mustLine(nil, "reset")
	id := y.openBeads("demo")[0]
	y.must("yardr", "bead", "advance", id, "--to", "new")
	tree := filepath.Join(y.home(), "worktrees", "demo", id)
	addWorktree(t, y, tree, "yard/"+id)

	out := y.mustLine(nil, "reset")
	if !strings.Contains(out, "removed 1 worktree(s)") {
		t.Errorf("demo-line reset said:\n%s", out)
	}
	atStart(t, y, 4)
	if exists(tree) {
		t.Errorf("the worktree %s is still there after the reset", tree)
	}
}

// The same with agents, in a yard with a daemon: the stand-in agent is started
// for two demo beads and kept in the turn of its prompt (the file busy of the
// yard), and a reset then names both sessions and leaves each bead's branch,
// its worktree and the base as they were. When the agents are idle the daemon
// stops them, removes the worktree of the one whose tree is clean and keeps
// the one with a file no one committed, and the reset goes through, with the
// kept worktree its own to remove. It runs in the quiet run: the yard needs
// herdr, and the test takes about 40 s.
//
//	YARDR_QUIET_RUN=1 go test -run TestResetWaitsForAgentsInTheirTurn ./contrib/demo-line
func TestResetWaitsForAgentsInTheirTurn(t *testing.T) {
	y := herdrYard(t)
	y.mustLine([]string{"DEMO_LINE_MACHINE="}, "up")
	y.mustLine(nil, "reset")
	landOnBase(t, y)

	busy := filepath.Join(y.dir, "busy")
	write(t, busy, "")
	y.mustLine(nil, "go")
	// Two beads at once, one agent each.
	y.must("yardr", "group", "set", "demo-builders", "--limit", "2")
	ids := y.openBeads("demo")[:2]
	for _, id := range ids {
		y.must("yardr", "bead", "advance", id, "--to", "new")
	}
	// An agent is in its turn once the stand-in says it took its prompt and
	// stays in it. Before that it is stopped at once, as an agent with no
	// turn is.
	log := filepath.Join(y.dir, "agents.log")
	wait(t, "two stand-in agents in the turn of their prompts", func() bool {
		raw, _ := os.ReadFile(log)
		return strings.Count(string(raw), " busy\n") >= 2
	})
	var branches, files []string
	for _, id := range ids {
		tree := filepath.Join(y.home(), "worktrees", "demo", id)
		if !exists(tree) {
			t.Fatalf("the agent of %s is in its turn and its worktree %s is not there", id, tree)
		}
		branches = append(branches, "yard/"+id)
	}
	// The first bead's agent has a file in its worktree that no one committed.
	dirty := filepath.Join(y.home(), "worktrees", "demo", ids[0], "unsaved.txt")
	write(t, dirty, "not committed\n")
	files = append(files, dirty)
	before := takeStill(t, y, branches...)
	sessions := map[string]string{}
	for _, id := range ids {
		var list []sessionJSON
		y.json(&list, "session", "list", "--bead", id, "--all")
		for _, s := range list {
			if s.Runner == "herdr" {
				sessions[id] = s.ID
			}
		}
		if sessions[id] == "" {
			t.Fatalf("bead %s has no session of an agent: %+v", id, list)
		}
	}

	out, status := y.line([]string{"DEMO_LINE_WAIT=3"}, "reset")
	if status != 1 {
		t.Errorf("demo-line reset with the agents in their turn: exit status %d, want 1\n%s", status, out)
	}
	for _, id := range ids {
		if !strings.Contains(out, id) || !strings.Contains(out, sessions[id]) {
			t.Errorf("demo-line reset with the agents in their turn does not name bead %s and its session %s\n%s", id, sessions[id], out)
		}
	}
	if !strings.Contains(out, "demo-builders") {
		t.Errorf("demo-line reset does not name the group of the agents\n%s", out)
	}
	checkStill(t, y, before, files...)

	// The agents finish their turns. The daemon stops each when it sees it
	// idle and removes a worktree that is clean, which the reset waits for.
	if err := os.Remove(busy); err != nil {
		t.Fatal(err)
	}
	out, status = y.line(nil, "reset")
	if status != 0 || !strings.Contains(out, "removed 1 worktree(s)") {
		t.Fatalf("demo-line reset with the agents idle: exit status %d, want 0 and the kept worktree removed\n%s", status, out)
	}
	atStart(t, y, 4)
	for _, id := range ids {
		if tree := filepath.Join(y.home(), "worktrees", "demo", id); exists(tree) {
			t.Errorf("the worktree %s is still there after a reset that went through", tree)
		}
	}

	// A bead left closed by an earlier reset can still have a session and no
	// worktree. It is the demo's session all the same, so another reset waits
	// for it and names the exec session when it reaches its deadline.
	id := y.openBeads("demo")[0]
	y.must("yardr", "bead", "close", id, "--reason", "reset")
	bin := filepath.Join(y.dir, "bin")
	yardr := filepath.Join(bin, "yardr")
	realYardr := filepath.Join(bin, "yardr-real")
	if err := os.Rename(yardr, realYardr); err != nil {
		t.Fatal(err)
	}
	busySession := filepath.Join(y.dir, "exec-session-busy")
	write(t, busySession, "busy\n")
	started := time.Now().UTC().Format(time.RFC3339)
	fakeSession := `[{"id":"exec-session","bead":"` + id + `","group":"demo-assembly","runner":"exec","stage":"approved","state":"done","handle":{"pid":1},"stopped":false,"started_at":"` + started + `"}]`
	wrapper := "#!/bin/sh\n" +
		"if [ -e \"" + busySession + "\" ] && [ \"$1\" = \"--json\" ] && [ \"$2\" = \"session\" ] && [ \"$3\" = \"list\" ] && [ \"$4\" = \"--bead\" ] && [ \"$5\" = \"" + id + "\" ]; then\n" +
		"  printf '%s\\n' '" + fakeSession + "'\n" +
		"  exit 0\n" +
		"fi\n" +
		"exec \"" + realYardr + "\" \"$@\"\n"
	write(t, yardr, wrapper)
	if err := os.Chmod(yardr, 0o755); err != nil {
		t.Fatal(err)
	}
	out, status = y.line([]string{"DEMO_LINE_WAIT=0"}, "reset")
	if status != 1 || !strings.Contains(out, id) || !strings.Contains(out, "exec-session") || !strings.Contains(out, "demo-assembly") {
		t.Errorf("demo-line reset missed a closed bead's active exec session: exit status %d\n%s", status, out)
	}
	if err := os.Remove(busySession); err != nil {
		t.Fatal(err)
	}
	out, status = y.line([]string{"DEMO_LINE_WAIT=0"}, "reset")
	if status != 0 {
		t.Fatalf("demo-line reset with the old exec session gone: exit status %d\n%s", status, out)
	}
	if err := os.Remove(yardr); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(realYardr, yardr); err != nil {
		t.Fatal(err)
	}
	atStart(t, y, 8)
}
