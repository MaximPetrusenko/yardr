package depotfile_test

import (
	"context"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"yardr.dev/yardr/internal/depotfile"
	"yardr.dev/yardr/internal/pack"
	"yardr.dev/yardr/internal/scripttest"
	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/storetest"
	"yardr.dev/yardr/internal/testload"
)

// The code under test runs git in this process's environment, so a session's
// hooks path and identity go from it before any test does.
func TestMain(m *testing.M) {
	for _, kv := range os.Environ() {
		if k, _, _ := strings.Cut(kv, "="); strings.HasPrefix(k, "GIT_") {
			os.Unsetenv(k)
		}
	}
	for _, kv := range scripttest.GitEnv() {
		if k, v, _ := strings.Cut(kv, "="); strings.HasPrefix(k, "GIT_CONFIG") {
			os.Setenv(k, v)
		}
	}
	testload.PreferRealGit()
	storetest.Line = pack.RepoLine
	code := m.Run()
	scripttest.Remove()
	os.Exit(code)
}

const (
	defaultFlow = ".yardr/flows/default.flow"
	buildFile   = ".yardr/flows/default/build.md"
	reviewFile  = ".yardr/flows/default/review.md"
	bugFile     = ".yardr/flows/type/bug/work.md"
)

// An editYard is a yard with the git depot web, whose repository has a bare
// remote, origin, that the depot's landings push to.
type editYard struct {
	st         *store.Store
	repo, bare string
	call       func(ctx context.Context, depot, path string, text *string, readAt, actor string, weighed bool) (any, error)
}

func newEditYard(t *testing.T) *editYard {
	t.Helper()
	ctx := context.Background()
	y := &editYard{st: storetest.Open(t, filepath.Join(t.TempDir(), "yard.db")), repo: scripttest.SeedRepo(t), bare: filepath.Join(t.TempDir(), "origin.git")}
	y.call = depotfile.Call(y.st)
	for name, text := range map[string]string{
		defaultFlow:                    "build -> review\nreview -> done\ndone terminal\n",
		buildFile:                      "Ask {{operator}} first.\n",
		reviewFile:                     "Review it.\n",
		".yardr/flows/type/bug.flow":   "work -> done\ndone terminal\n",
		".yardr/flows/broken.flow":     "nothing a flow says\n",
		".yardr/flows/broken/plan.md":  "Plan it.\n",
		".yardr/flows/shelf/readme.md": "Of no flow.\n",
		".yardr/builder.md":            "You build.\n",
	} {
		y.write(t, name, text)
	}
	must(t, os.Chmod(filepath.Join(y.repo, reviewFile), 0o755))
	must(t, os.Symlink("build.md", filepath.Join(y.repo, ".yardr/flows/default/done.md")))
	must(t, os.Symlink("default", filepath.Join(y.repo, ".yardr/flows/linked")))
	y.git(t, "config", "user.name", "Web depot")
	y.git(t, "config", "user.email", "web@example.com")
	y.git(t, "config", "core.hooksPath", filepath.Join(y.repo, ".git", "hooks"))
	y.git(t, "add", "-A")
	y.git(t, "commit", "-q", "-m", "flows")
	y.git(t, "clone", "-q", "--bare", y.repo, y.bare)
	y.git(t, "remote", "add", "origin", y.bare)
	y.git(t, "fetch", "-q", "origin")
	for _, name := range []string{"jo", "sam"} {
		_, err := y.st.AddUser(ctx, name, "jo")
		must(t, err)
	}
	must(t, y.st.SetSetting(ctx, store.OperatorSetting, "jo", "jo"))
	must(t, y.st.PutDepot(ctx, store.Depot{Name: "web", Kind: store.DepotGit, Path: y.repo, Base: "main"}, "jo"))
	y.assembly(t, "A=1 YARDR_PUSH='origin' /opt/merge-local")
	return y
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func (y *editYard) assembly(t *testing.T, cmd string) {
	t.Helper()
	must(t, y.st.PutGroup(context.Background(), store.Group{Name: "web-assembly", Runner: "exec", Limit: 1, Config: map[string]any{"cmd": cmd}}, "jo"))
}

func (y *editYard) write(t *testing.T, name, text string) {
	t.Helper()
	p := filepath.Join(y.repo, name)
	must(t, os.MkdirAll(filepath.Dir(p), 0o755))
	must(t, os.WriteFile(p, []byte(text), 0o644))
}

func (y *editYard) git(t *testing.T, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", y.repo}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// base is the tip of the local base, and origin the remote's.
func (y *editYard) base(t *testing.T) string {
	t.Helper()
	return y.git(t, "rev-parse", "refs/heads/main")
}
func (y *editYard) origin(t *testing.T) string {
	t.Helper()
	return y.git(t, "--git-dir", y.bare, "rev-parse", "refs/heads/main")
}

// aside is a commit on the base that changes name, made without moving the
// base or a checkout. Its objects are in the remote too, on no branch there.
func (y *editYard) aside(t *testing.T, name, text string) string {
	t.Helper()
	was := y.git(t, "symbolic-ref", "HEAD")
	y.git(t, "checkout", "-q", "--detach", "main")
	y.write(t, name, text)
	y.git(t, "add", "-A")
	y.git(t, "commit", "-q", "-m", "aside: "+name)
	sha := y.git(t, "rev-parse", "HEAD")
	y.git(t, "push", "-q", "origin", sha+":refs/aside/"+sha)
	y.git(t, "checkout", "-q", strings.TrimPrefix(was, "refs/heads/"))
	return sha
}

// moveOrigin puts the remote's base at sha.
func (y *editYard) moveOrigin(t *testing.T, sha string) {
	t.Helper()
	y.git(t, "--git-dir", y.bare, "update-ref", "refs/heads/main", sha)
}

func hook(t *testing.T, gitDir, name, body string) {
	t.Helper()
	p := filepath.Join(gitDir, "hooks", name)
	must(t, os.MkdirAll(filepath.Dir(p), 0o755))
	scripttest.Write(t, p, body)
}

// save saves text at path as jo, read at the local base as it is now.
func (y *editYard) save(t *testing.T, path, text string) (*depotfile.Saved, error) {
	t.Helper()
	return saved(y.call(context.Background(), "web", path, &text, y.base(t), "jo", true))
}

func saved(got any, err error) (*depotfile.Saved, error) {
	if err != nil {
		return nil, err
	}
	return got.(*depotfile.Saved), nil
}

func (y *editYard) flowSets(t *testing.T) []store.Event {
	t.Helper()
	evs, err := y.st.EventsOfKind(context.Background(), "flow_set", 50)
	must(t, err)
	return evs
}

// A read answers the file at the base's tip as the repository has it: the
// checkout's edits are not in it, and {{operator}} stands as it is written.
func TestDepotFileReads(t *testing.T) {
	t.Parallel()
	y := newEditYard(t)
	y.write(t, buildFile, "Edited in the checkout.\n")
	for _, c := range []struct {
		path, text string
		found      bool
	}{
		{buildFile, "Ask {{operator}} first.\n", true},
		{defaultFlow, "build -> review\nreview -> done\ndone terminal\n", true},
		{bugFile, "", false},
		{".yardr/line.yaml", "", false},
	} {
		got, err := y.call(context.Background(), "web", c.path, nil, "", "jo", false)
		if err != nil {
			t.Errorf("read of %s: %v", c.path, err)
			continue
		}
		if want := (depotfile.Read{Path: c.path, Text: c.text, Found: c.found, Commit: y.base(t)}); *got.(*depotfile.Read) != want {
			t.Errorf("read of %s = %+v, want %+v", c.path, got, want)
		}
	}
}

// What both a read and a save refuse: a caller who is not the operator, a
// depot with no base to commit to, and a path that is no flow or stage file.
func TestDepotFileRefusesBoth(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	y := newEditYard(t)
	must(t, y.st.PutDepot(ctx, store.Depot{Name: "notes", Kind: store.DepotDir, Path: t.TempDir()}, "jo"))
	must(t, y.st.PutDepot(ctx, store.Depot{Name: "far", Kind: store.DepotGit, Path: y.repo, Base: "origin/main"}, "jo"))
	base, origin := y.base(t), y.origin(t)
	for _, c := range []struct{ depot, path, actor, want string }{
		{"web", buildFile, "sam", "only the operator (jo) may change a flow's stages; this is sam"},
		{"web", buildFile, "", "only the operator (jo) may change a flow's stages"},
		{"nowhere", buildFile, "jo", "not found"},
		{"notes", buildFile, "jo", "depot notes is no git checkout"},
		{"far", buildFile, "jo", `base "origin/main" is not a local branch of depot far`},
		{"web", "", "jo", "is no flow or stage file"},
		{"web", "README.md", "jo", "is no flow or stage file"},
		{"web", ".yardr/depot.md", "jo", "is no flow or stage file"},
		{"web", ".yardr/roles/builder.md", "jo", "is no flow or stage file"},
		{"web", ".yardr/flows/default/run.sh", "jo", "is no flow or stage file"},
		{"web", "/" + buildFile, "jo", "is no flow or stage file"},
		{"web", ".yardr/flows/../depot.md", "jo", "is not a clean path"},
		{"web", ".yardr/flows//default.flow", "jo", "is not a clean path"},
		{"web", ".yardr/flows/a\nb.md", "jo", "is not a clean path"},
		{"web", ".yardr/flows/default/done.md", "jo", ".yardr/flows/default/done.md is a symbolic link to build.md"},
		{"web", ".yardr/flows/linked/build.md", "jo", ".yardr/flows/linked is a symbolic link to default"},
		{"web", defaultFlow + "/build.md", "jo", defaultFlow + " is a blob on main, not a directory"},
	} {
		text := "New words.\n"
		for what, text := range map[string]*string{"read": nil, "save": &text} {
			if _, err := y.call(ctx, c.depot, c.path, text, base, c.actor, true); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("%s of %q in %s as %q = %v, want it refused with %q", what, c.path, c.depot, c.actor, err, c.want)
			}
		}
	}
	if y.base(t) != base || y.origin(t) != origin || len(y.flowSets(t)) != 0 {
		t.Error("a refused call moved the base or the remote, or logged a save")
	}
}

// A save is one commit on the base, pushed, with the local base brought to it
// wherever it is, and in force for the yard's own reader at once.
func TestDepotFileSaves(t *testing.T) {
	for _, c := range []struct {
		name       string
		path, text string
		before     func(t *testing.T, y *editYard)
		local      bool   // the depot's landings push nowhere
		warning    string // what the answer warns of
		also       string // a file of another commit that must be in the save
		hostGitEnv bool   // caller's Git identity variables do not name the edit
	}{
		{name: "the base checked out", path: reviewFile, text: "Review it twice, {{operator}}.\n"},
		{name: "no checkout of the base", path: reviewFile, text: "Review it twice.\n",
			before: func(t *testing.T, y *editYard) { y.git(t, "checkout", "-q", "-b", "side") }},
		{name: "a new stage file", path: bugFile, text: "Find the cause.\n"},
		{name: "an empty text", path: buildFile, text: ""},
		{name: "no YARDR_PUSH", path: buildFile, text: "Build it here.\n", local: true,
			before: func(t *testing.T, y *editYard) { y.assembly(t, "/opt/merge-local YARDR_PUSH=origin") }},
		{name: "no YARDR_PUSH and no checkout of the base", path: buildFile, text: "Build it here.\n", local: true,
			before: func(t *testing.T, y *editYard) {
				y.assembly(t, "/opt/merge-local")
				y.git(t, "checkout", "-q", "-b", "side")
			}},
		{name: "a remote that is ahead", path: buildFile, text: "Build it.\n", also: "ahead.txt",
			before: func(t *testing.T, y *editYard) { y.moveOrigin(t, y.aside(t, "ahead.txt", "ahead\n")) }},
		{name: "a base with commits not pushed", path: buildFile, text: "Build it.\n", also: "unpushed.txt",
			before: func(t *testing.T, y *editYard) {
				y.git(t, "merge", "-q", "--ff-only", y.aside(t, "unpushed.txt", "unpushed\n"))
			}},
		{name: "a stage taken from the flow", path: defaultFlow, text: "build -> done\ndone terminal\n",
			warning: reviewFile + ": flow default has no stage review"},
		{name: "a flow file where none is read", path: ".yardr/flows/shelf/deep.flow", text: "a -> b\nb terminal\n",
			warning: "the yard reads no flow from this file"},
		{name: "ambient git identity", path: buildFile, text: "Build it here.\n", hostGitEnv: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			if !c.hostGitEnv {
				t.Parallel()
			}
			y := newEditYard(t)
			if c.before != nil {
				c.before(t, y)
			}
			origin, mode := y.origin(t), y.git(t, "ls-tree", "--format=%(objectmode)", "main", c.path)
			var got *depotfile.Saved
			var err error
			if c.hostGitEnv {
				for key, value := range map[string]string{
					"GIT_AUTHOR_NAME": "Ambient author", "GIT_AUTHOR_EMAIL": "ambient-author@example.invalid",
					"GIT_COMMITTER_NAME": "Ambient committer", "GIT_COMMITTER_EMAIL": "ambient-committer@example.invalid",
				} {
					t.Setenv(key, value)
				}
				readAt := y.base(t)
				got, err = saved(y.call(context.Background(), "web", c.path, &c.text, readAt, "jo", true))
			} else {
				got, err = y.save(t, c.path, c.text)
			}
			must(t, err)
			want := depotfile.Saved{Path: c.path, Commit: y.base(t), Base: "main", PushedTo: "origin", Warning: got.Warning}
			if c.local {
				want.PushedTo = ""
			} else {
				origin = got.Commit
			}
			if *got != want || y.origin(t) != origin {
				t.Errorf("the save = %+v with the remote at %s, want %+v and the remote at %s", *got, y.origin(t), want, origin)
			}
			if (c.warning == "") != (got.Warning == "") || !strings.Contains(got.Warning, c.warning) {
				t.Errorf("the save warns %q, want %q", got.Warning, c.warning)
			}
			if text, err := exec.Command("git", "-C", y.repo, "cat-file", "blob", got.Commit+":"+c.path).Output(); err != nil || string(text) != c.text {
				t.Errorf("the commit has %q, %v, want %q", text, err, c.text)
			}
			if said := y.git(t, "log", "-1", "--format=%an <%ae> %cn <%ce> %s", got.Commit); said != "Web depot <web@example.com> Web depot <web@example.com> chore: Edit "+c.path+" in the yard" {
				t.Errorf("the commit is %q", said)
			}
			if changed := y.git(t, "diff-tree", "--no-commit-id", "--name-only", "-r", got.Commit); changed != c.path {
				t.Errorf("the commit changes %q, want %s alone", changed, c.path)
			}
			if now := y.git(t, "ls-tree", "--format=%(objectmode)", "main", c.path); mode != "" && now != mode {
				t.Errorf("the file's mode is %s, and was %s", now, mode)
			}
			if c.also != "" {
				y.git(t, "cat-file", "-e", got.Commit+":"+c.also)
			}
			if dirty := y.git(t, "status", "--porcelain"); dirty != "" {
				t.Errorf("the checkout is left with changes: %s", dirty)
			}
		})
	}
}

// A line of the depot's own is saved as a flow file is, read by the line's own
// reader, and logged with no one flow's name.
func TestDepotFileSavesALine(t *testing.T) {
	t.Parallel()
	const lineText = "name: own\napi: 19\nflows:\n  default:\n    stages:\n      build: { group: builders, outcomes: { done: done } }\n      done:  { end: true }\ngroups:\n  builders: { agent: builder.md }\n"
	y := newEditYard(t)
	if _, err := y.save(t, ".yardr/line.yaml", "flows: [\n"); err == nil || !strings.Contains(err.Error(), "a flow would not read: .yardr/line.yaml: ") {
		t.Errorf("a line that does not read = %v, want it refused in its reader's words", err)
	}
	got, err := y.save(t, ".yardr/line.yaml", lineText)
	must(t, err)
	evs := y.flowSets(t)
	if len(evs) != 1 || evs[0].Data["commit"] != got.Commit || evs[0].Data["depot"] != "web" || evs[0].Data["flow"] != nil {
		t.Errorf("the save of a line logged %+v", evs)
	}
}

// What a save refuses, each with the base, the remote and the log as they
// were.
func TestDepotFileRefusesASave(t *testing.T) {
	t.Parallel()
	const saveIt = "Build it.\n"
	for _, c := range []struct {
		name       string
		path, text string
		before     func(t *testing.T, y *editYard)
		readAt     string // "" for the base's tip as the yard was made
		unweighed  bool
		want       string
	}{
		{name: "not weighed", unweighed: true, want: `saving a depot's flow or stage file is weighty (code): a client sends "weighed": true once its person has passed its gate`},
		{name: "no read_at", readAt: " ", want: "is no full commit hash"},
		{name: "a read_at that is an option", readAt: "--output=x", want: "is no full commit hash"},
		{name: "a read_at the repository has not", readAt: strings.Repeat("0", 39) + "1", want: "cannot be compared with main"},
		{name: "a remote that is not there", want: "gone could not be fetched, so nothing was saved",
			before: func(t *testing.T, y *editYard) { y.assembly(t, "YARDR_PUSH=gone /opt/merge-local") }},
		{name: "a diverged base", want: "base main has diverged from origin/main",
			before: func(t *testing.T, y *editYard) {
				y.moveOrigin(t, y.aside(t, "theirs.txt", "theirs\n"))
				y.git(t, "merge", "-q", "--ff-only", y.aside(t, "ours.txt", "ours\n"))
			}},
		{name: "an unclean checkout", want: "with uncommitted changes, so nothing was saved",
			before: func(t *testing.T, y *editYard) { y.write(t, "draft.txt", "a draft\n") }},
		{name: "a file that changed", want: buildFile + " changed since it was read",
			before: func(t *testing.T, y *editYard) {
				y.git(t, "merge", "-q", "--ff-only", y.aside(t, buildFile, "Theirs.\n"))
			}},
		{name: "a file that changed on the remote", want: "main here is behind origin",
			before: func(t *testing.T, y *editYard) { y.moveOrigin(t, y.aside(t, buildFile, "Theirs.\n")) }},
		{name: "a text that changes nothing", text: "Ask {{operator}} first.\n", want: "there is nothing to save"},
		{name: "a flow that does not read", path: defaultFlow, text: "build -> \n", want: "a flow would not read: " + defaultFlow + ": "},
		{name: "a stray stage file", path: ".yardr/flows/default/reveiw.md", want: "flow default has no stage reveiw"},
		{name: "a stage file of no flow", path: ".yardr/flows/nosuch/build.md", want: "there is no .yardr/flows/nosuch.flow"},
		{name: "a push a hook refuses", want: "main takes pull requests only",
			before: func(t *testing.T, y *editYard) {
				hook(t, y.bare, "pre-receive", "echo main takes pull requests only >&2\nexit 1\n")
			}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			y := newEditYard(t)
			path, text, readAt := c.path, c.text, c.readAt
			if path == "" {
				path = buildFile
			}
			if text == "" {
				text = saveIt
			}
			if readAt == "" {
				readAt = y.base(t)
			}
			if c.before != nil {
				c.before(t, y)
			}
			base, origin, dirty := y.base(t), y.origin(t), y.git(t, "status", "--porcelain")
			if got, err := y.call(context.Background(), "web", path, &text, readAt, "jo", !c.unweighed); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("the save = %+v, %v, want it refused with %q", got, err, c.want)
			}
			if y.base(t) != base || y.origin(t) != origin || y.git(t, "status", "--porcelain") != dirty || len(y.flowSets(t)) != 0 {
				t.Error("the refused save moved the base or the remote, touched the checkout, or was logged")
			}
		})
	}
}

// A remote that moves between the fetch and the push has the save made again
// on what it has now, once, and so does a local base that moves meanwhile: a
// change to another file is built on, and one to the same file refuses.
func TestDepotFileStartsOverOnce(t *testing.T) {
	t.Parallel()
	// onPush has the remote's base go to the shas in turn, one at each push,
	// before git sends it: the push then finds a base it did not fetch.
	onPush := func(t *testing.T, y *editYard, shas ...string) {
		list := filepath.Join(t.TempDir(), "shas")
		must(t, os.WriteFile(list, []byte(strings.Join(shas, "\n")+"\n"), 0o644))
		hook(t, filepath.Join(y.repo, ".git"), "pre-push", fmt.Sprintf(`sha=$(head -n 1 '%[1]s')
[ -n "$sha" ] || exit 0
sed 1d '%[1]s' > '%[1]s.rest'
mv '%[1]s.rest' '%[1]s'
git --git-dir='%[2]s' update-ref refs/heads/main "$sha"
`, list, y.bare))
	}
	t.Run("another file on the remote", func(t *testing.T) {
		t.Parallel()
		y := newEditYard(t)
		theirs := y.aside(t, "theirs.txt", "theirs\n")
		onPush(t, y, theirs)
		got, err := y.save(t, buildFile, "Build it.\n")
		must(t, err)
		if y.git(t, "rev-parse", got.Commit+"^") != theirs || y.origin(t) != got.Commit || y.base(t) != got.Commit || got.Behind {
			t.Errorf("the save %+v is not one commit on what the remote moved to", got)
		}
	})
	t.Run("the same file on the remote", func(t *testing.T) {
		t.Parallel()
		y := newEditYard(t)
		base, theirs := y.base(t), y.aside(t, buildFile, "Theirs.\n")
		onPush(t, y, theirs)
		if got, err := y.save(t, buildFile, "Build it.\n"); err == nil || !strings.Contains(err.Error(), buildFile+" changed since it was read") {
			t.Errorf("the save = %+v, %v, want it refused", got, err)
		}
		if y.base(t) != base || y.origin(t) != theirs {
			t.Error("the refused save moved the base or the remote")
		}
	})
	t.Run("the remote twice", func(t *testing.T) {
		t.Parallel()
		y := newEditYard(t)
		base, one := y.base(t), y.aside(t, "one.txt", "one\n")
		two := y.git(t, "commit-tree", "-p", one, "-m", "two", one+"^{tree}")
		y.git(t, "push", "-q", "origin", two+":refs/aside/two")
		onPush(t, y, one, two)
		if got, err := y.save(t, buildFile, "Build it.\n"); err == nil || !strings.Contains(err.Error(), "origin took no push to main, so nothing was saved") {
			t.Errorf("the save = %+v, %v, want it refused after one start over", got, err)
		}
		if y.base(t) != base || y.origin(t) != two {
			t.Error("the refused save moved the base or the remote")
		}
	})
	t.Run("a push whose answer is lost", func(t *testing.T) {
		t.Parallel()
		y := newEditYard(t)
		hook(t, filepath.Join(y.repo, ".git"), "pre-push", "read -r ref sha rest\ngit push -q --no-verify origin \"$sha:refs/heads/main\"\nexit 1\n")
		got, err := y.save(t, buildFile, "Build it.\n")
		must(t, err)
		if y.origin(t) != got.Commit || y.base(t) != got.Commit {
			t.Errorf("the save %+v is not on the remote and the base", got)
		}
	})
	for _, local := range []bool{false, true} {
		t.Run(fmt.Sprintf("the local base, local %v", local), func(t *testing.T) {
			t.Parallel()
			y := newEditYard(t)
			if local {
				y.assembly(t, "/opt/merge-local")
			}
			ours := y.aside(t, "ours.txt", "ours\n")
			y.call = depotfile.Call(&onCheck{API: y.st, do: func() { y.git(t, "merge", "-q", "--ff-only", ours) }})
			got, err := y.save(t, buildFile, "Build it.\n")
			must(t, err)
			if y.git(t, "rev-parse", got.Commit+"^") != ours || y.base(t) != got.Commit {
				t.Errorf("the save %+v is not one commit on what the base moved to", got)
			}
		})
	}
}

// onCheck is a store that runs do the first time a commit's flows are read,
// which is after a save has picked what it builds on and before it publishes.
type onCheck struct {
	store.API
	do func()
}

func (o *onCheck) RepoFlowsAt(ctx context.Context, depot, ref string) (*store.RepoFlows, error) {
	if o.do != nil {
		o.do()
		o.do = nil
	}
	return o.API.RepoFlowsAt(ctx, depot, ref)
}

// Once the remote has the commit the edit is saved: a local base that cannot
// be moved is said in the answer, and the next save brings it up. With no
// remote there is nothing that has it, so the save is refused.
func TestDepotFileLocalBaseThatCannotMove(t *testing.T) {
	t.Parallel()
	t.Run("pushed", func(t *testing.T) {
		t.Parallel()
		y := newEditYard(t)
		lock := filepath.Join(y.repo, ".git", "index.lock")
		hook(t, y.bare, "post-receive", ": > '"+lock+"'\n")
		base := y.base(t)
		got, err := y.save(t, buildFile, "Build it.\n")
		must(t, err)
		if !got.Behind || !strings.Contains(got.Warning, "index.lock") || y.origin(t) != got.Commit || y.base(t) != base {
			t.Errorf("the save = %+v, want it saved on the remote with the base behind and why", got)
		}
		if evs := y.flowSets(t); len(evs) != 1 {
			t.Errorf("the save logged %d flow_set events, want one", len(evs))
		}
		must(t, os.Remove(filepath.Join(y.bare, "hooks", "post-receive")))
		must(t, os.Remove(lock))
		next, err := y.save(t, reviewFile, "Review it.\nTwice.\n")
		must(t, err)
		if next.Behind || y.git(t, "rev-parse", next.Commit+"^") != got.Commit || y.base(t) != next.Commit {
			t.Errorf("the next save = %+v, want the base brought up to both", next)
		}
	})
	t.Run("local", func(t *testing.T) {
		t.Parallel()
		y := newEditYard(t)
		y.assembly(t, "/opt/merge-local")
		base := y.base(t)
		y.call = depotfile.Call(&onCheck{API: y.st, do: func() {
			must(t, os.WriteFile(filepath.Join(y.repo, ".git", "index.lock"), nil, 0o644))
		}})
		if got, err := y.save(t, buildFile, "Build it.\n"); err == nil || !strings.Contains(err.Error(), "main could not be moved to the commit, so nothing was saved") {
			t.Errorf("the save = %+v, %v, want it refused", got, err)
		}
		if y.base(t) != base || len(y.flowSets(t)) != 0 {
			t.Error("the refused save moved the base or was logged")
		}
	})
}

// A save is logged with whose file it is, where, and at which commit, by the
// device that made it.
func TestDepotFileLogsTheSave(t *testing.T) {
	t.Parallel()
	y := newEditYard(t)
	ctx := store.WithVia(context.Background(), "jo", "phone")
	for i, c := range []struct {
		path, text string
		want       map[string]any
	}{
		{buildFile, "Build it.\n", map[string]any{"flow": "default", "stage": "build"}},
		{bugFile, "Find the cause.\n", map[string]any{"flow": "type/bug", "stage": "work"}},
		{defaultFlow, "build -> review\nreview -> done | build\ndone terminal\n", map[string]any{"flow": "default"}},
	} {
		got, err := saved(y.call(ctx, "web", c.path, &c.text, y.base(t), "jo", true))
		must(t, err)
		maps.Copy(c.want, map[string]any{"depot": "web", "commit": got.Commit, "via": "phone"})
		evs := y.flowSets(t)
		if len(evs) != i+1 {
			t.Fatalf("%d flow_set events after %d saves", len(evs), i+1)
		}
		last := evs[0]
		for _, e := range evs {
			if e.Seq > last.Seq {
				last = e
			}
		}
		if last.Actor != "jo" || !maps.Equal(last.Data, c.want) {
			t.Errorf("the save of %s logged %v by %s, want %v by jo", c.path, last.Data, last.Actor, c.want)
		}
	}
}
