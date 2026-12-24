package depotfile

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"yardr.dev/yardr/internal/config"
	"yardr.dev/yardr/internal/store"
)

// editTimeout bounds a whole call of DepotFile, under the 30 s a client waits
// for an answer. The last afterPush of it are kept for what follows the push,
// so that a slow remote does not leave the local base behind.
const (
	editTimeout = 25 * time.Second
	afterPush   = 5 * time.Second
)

// Read is a flow or stage file as the depot's base has it, raw: {{operator}}
// stands in the text as the repository has it, so that a save writes it back.
type Read struct {
	Path  string `json:"path"`
	Text  string `json:"text"`
	Found bool   `json:"found"`
	// Commit is the base's tip the file was read at, which a save names as its
	// read_at.
	Commit string `json:"commit"`
}

// Saved is a save of a flow or stage file: one commit on the depot's base.
type Saved struct {
	Path   string `json:"path"`
	Commit string `json:"commit"`
	Base   string `json:"base"`
	// PushedTo is the remote the commit was pushed to, empty for a depot whose
	// landings push nowhere: its commit is local, as theirs are.
	PushedTo string `json:"pushed_to,omitempty"`
	// Behind says the commit is on the remote and the local base, which the
	// yard reads, is not at it yet. Warning then says why.
	Behind  bool   `json:"behind"`
	Warning string `json:"warning,omitempty"`
}

// Call is the call DepotFile over st: without a text it reads a flow or stage
// file at the tip of a git depot's base, and with one it saves the file as one
// commit on that base, pushed as a landing pushes. Both are the operator's, as
// a change of the store's flows is.
//
// It takes no lock against a landing. One it overtakes starts over on the base
// as it then is, where it pushes, and fails its last step, a fast-forward,
// where it pushes nowhere. Each pushes before it moves the local base, so of
// two pushes at the same moment the remote takes one and the other starts over:
// neither leaves the base diverged.
func Call(st store.API) func(ctx context.Context, depot, path string, text *string, readAt, actor string, weighed bool) (any, error) {
	return func(ctx context.Context, depot, path string, text *string, readAt, actor string, weighed bool) (any, error) {
		if err := st.May(ctx, actor, store.ActChangeFlow, store.Object{Kind: store.KindFlow, Name: path}); err != nil {
			return nil, err
		}
		if text != nil {
			if !weighed {
				return nil, fmt.Errorf("saving a depot's flow or stage file is %s: %s", store.WeightWords([]store.AskWeight{{Class: store.WeightCode}}), store.WeighedSays)
			}
			if !fullHash.MatchString(readAt) {
				return nil, fmt.Errorf("read_at %q is no full commit hash: a save names the commit its text was read at, as a read of the file answers it", readAt)
			}
		}
		if err := editable(path); err != nil {
			return nil, err
		}
		d, err := st.GetDepot(ctx, depot)
		if err != nil {
			return nil, err
		}
		if d.IsDir() || d.Path == "" {
			return nil, fmt.Errorf("depot %s is no git checkout: its files are edited where they are", d.Name)
		}
		e := &edit{st: st, depot: d, path: path, readAt: readAt, actor: actor}
		if text == nil {
			ctx, cancel := context.WithTimeout(ctx, editTimeout)
			defer cancel()
			return e.read(ctx)
		}
		e.text = *text
		if e.remote, err = e.pushRemote(ctx); err != nil {
			return nil, err
		}
		return e.save(ctx)
	}
}

// fullHash is a commit named whole. A read_at stands on git's command line,
// where any other word could be an option or a ref that moves.
var fullHash = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)

// editable refuses a path that is no flow or stage file of a depot.
func editable(p string) error {
	in := strings.HasPrefix(p, store.RepoFlowDir+"/") && (strings.HasSuffix(p, ".flow") || strings.HasSuffix(p, ".md"))
	if p != store.RepoLineFile && !in {
		return fmt.Errorf("%q is no flow or stage file of a depot: those are %s, and the .flow and .md files under %s/", p, store.RepoLineFile, store.RepoFlowDir)
	}
	if path.Clean(p) != p || !utf8.ValidString(p) || strings.ContainsFunc(p, unicode.IsControl) {
		return fmt.Errorf("%q is not a clean path", p)
	}
	return nil
}

// An edit is one call on one file of a depot.
type edit struct {
	st                        store.API
	depot                     *store.Depot
	path, text, readAt, actor string
	remote                    string // what the depot's landings push to, "" for nowhere
}

func (e *edit) git(ctx context.Context, args ...string) (string, error) {
	out, err := gitWith(ctx, e.depot.Path, "", []string{"GIT_TERMINAL_PROMPT=0"}, args...)
	return strings.TrimSpace(out), err
}

// pushRemote is the remote the depot's landings push to: YARDR_PUSH in the cmd
// of its assembly group, the last one where it is set twice, as the shell
// that runs the cmd reads it.
func (e *edit) pushRemote(ctx context.Context) (string, error) {
	g, err := e.st.GetGroup(ctx, e.depot.Name+"-assembly")
	if errors.Is(err, store.ErrNotFound) {
		return "", nil
	} else if err != nil {
		return "", err
	}
	cmd, _ := g.Config["cmd"].(string)
	assigns, _, _ := config.SplitCmd(cmd)
	var remote string
	for _, a := range assigns {
		if v, ok := strings.CutPrefix(a, "YARDR_PUSH="); ok {
			remote = config.ShellUnquote(v)
		}
	}
	return remote, nil
}

// tip is the commit of the local base.
func (e *edit) tip(ctx context.Context) (string, error) {
	sha, err := e.git(ctx, "rev-parse", "--verify", "refs/heads/"+e.depot.Base+"^{commit}")
	if err != nil {
		return "", fmt.Errorf("base %q is not a local branch of depot %s: %w", e.depot.Base, e.depot.Name, err)
	}
	return sha, nil
}

// remoteTip is the remote's base as the last fetch or push left it, "" where
// the remote has no such branch.
func (e *edit) remoteTip(ctx context.Context) (string, error) {
	return e.git(ctx, "for-each-ref", "--format=%(objectname)", "refs/remotes/"+e.remote+"/"+e.depot.Base)
}

// entry is the file's mode and blob at commit, both "" where commit has none.
// A link there, the file itself or a directory above it, is refused with its
// target: what a save put in its place would not be what it leads to.
func (e *edit) entry(ctx context.Context, commit string) (mode, blob string, err error) {
	for i := 0; i < len(e.path); {
		n := strings.IndexByte(e.path[i:], '/')
		if n < 0 {
			n = len(e.path) - i
		}
		at := e.path[:i+n]
		i += n + 1
		out, err := e.git(ctx, "ls-tree", "--full-tree", "-z", commit, "--", at)
		if err != nil {
			return "", "", err
		}
		if out == "" {
			return "", "", nil
		}
		head, _, _ := strings.Cut(out, "\t")
		var kind string
		if _, err := fmt.Sscanf(head, "%s %s %s", &mode, &kind, &blob); err != nil {
			return "", "", fmt.Errorf("git ls-tree said %q of %s", out, at)
		}
		want, name := "tree", "directory"
		if at == e.path {
			want, name = "blob", "file"
		}
		switch {
		case mode == "120000":
			target, err := e.git(ctx, "cat-file", "blob", blob)
			if err != nil {
				return "", "", err
			}
			return "", "", fmt.Errorf("%s is a symbolic link to %s on %s: edit what it leads to", at, target, e.depot.Base)
		case kind != want:
			return "", "", fmt.Errorf("%s is a %s on %s, not a %s", at, kind, e.depot.Base, name)
		}
	}
	return mode, blob, nil
}

func (e *edit) read(ctx context.Context) (*Read, error) {
	tip, err := e.tip(ctx)
	if err != nil {
		return nil, err
	}
	out := &Read{Path: e.path, Commit: tip}
	_, blob, err := e.entry(ctx, tip)
	if err != nil || blob == "" {
		return out, err
	}
	// Not e.git, which trims: the text is answered to the byte.
	if out.Text, err = git(ctx, e.depot.Path, "cat-file", "blob", blob); err != nil {
		return nil, err
	}
	if !utf8.ValidString(out.Text) {
		return nil, fmt.Errorf("%s on %s is not UTF-8 text, so it would not be saved as it was read", e.path, e.depot.Base)
	}
	out.Found = true
	return out, nil
}

// A stand is what a save builds on: the commit, and the local base and the
// remote's as they were when it was picked.
type stand struct {
	on, tip, remote string
	checkout        string // where the base is checked out, "" for nowhere
}

// save makes the commit and publishes it. Up to the push nothing has moved, so
// every refusal leaves the base and the remote as they were. From the push on
// the edit is saved, and what fails is told in the answer.
//
// It starts over once: where the base moved while the commit was made, or the
// remote's did before the push reached it.
func (e *edit) save(ctx context.Context) (*Saved, error) {
	end := time.Now().Add(editTimeout)
	before, cancel := context.WithDeadline(ctx, end.Add(-afterPush))
	defer cancel()
	// A caller that goes away does not cut off a push, whose end nobody would
	// know, nor what follows it.
	push, cancelPush := context.WithDeadline(context.WithoutCancel(ctx), end.Add(-afterPush))
	defer cancelPush()
	after, cancelAfter := context.WithDeadline(context.WithoutCancel(ctx), end)
	defer cancelAfter()

	fetched := e.remote == ""
	for again := false; ; again = true {
		if !fetched {
			if err := e.fetch(before); err != nil {
				return nil, fmt.Errorf("%s could not be fetched, so nothing was saved: %w", e.remote, err)
			}
		}
		at, err := e.stand(before)
		if err != nil {
			return nil, err
		}
		commit, err := e.commit(before, at)
		if err != nil {
			return nil, err
		}
		flow, stage, warning, err := e.check(before, at.on, commit)
		if err != nil {
			return nil, err
		}
		tip, err := e.tip(before)
		if err != nil {
			return nil, err
		}
		if tip != at.tip {
			if again {
				return nil, fmt.Errorf("%s moved again while the commit was made, so nothing was saved: save again", e.depot.Base)
			}
			fetched = e.remote == ""
			continue
		}
		out := &Saved{Path: e.path, Commit: commit, Base: e.depot.Base, PushedTo: e.remote, Warning: warning}
		if e.remote != "" {
			if _, err := e.git(push, "push", "--quiet", "--", e.remote, commit+":refs/heads/"+e.depot.Base); err != nil {
				moved, refusal := e.notPushed(after, at, commit, err)
				if moved && !again {
					fetched = true
					continue
				}
				if refusal != nil {
					return nil, refusal
				}
			}
		}
		if err := e.move(after, at, commit); err != nil {
			if e.remote == "" {
				// With no push, the move is the save.
				if tip, terr := e.tip(after); terr == nil && tip != at.tip && !again {
					continue
				}
				return nil, fmt.Errorf("%s could not be moved to the commit, so nothing was saved: %w", e.depot.Base, err)
			}
			out.Behind = true
			why := fmt.Sprintf("the commit is on %s, and %s here could not be moved to it: %v. The next save or landing brings it up", e.remote, e.depot.Base, err)
			out.Warning = strings.TrimPrefix(out.Warning+"\n"+why, "\n")
		}
		data := map[string]any{"depot": e.depot.Name, "commit": commit}
		if flow != "" {
			data["flow"] = flow
		}
		if stage != "" {
			data["stage"] = stage
		}
		// The edit is saved whether or not the log says so.
		_ = e.st.LogDispatch(after, "", "flow_set", e.actor, data)
		return out, nil
	}
}

func (e *edit) fetch(ctx context.Context) error {
	_, err := e.git(ctx, "fetch", "--prune", "--quiet", "--", e.remote)
	return err
}

// stand picks the commit to build on, by a landing's rules: the remote's tip
// where it is ahead of the local base, else the local base, whose commits not
// pushed yet go with the push. A base that diverged from the remote's is
// refused, and so is a checkout of it with changes in it.
func (e *edit) stand(ctx context.Context) (stand, error) {
	base := e.depot.Base
	tip, err := e.tip(ctx)
	if err != nil {
		return stand{}, err
	}
	at := stand{on: tip, tip: tip}
	if e.remote != "" {
		if at.remote, err = e.remoteTip(ctx); err != nil {
			return stand{}, err
		}
	}
	if at.remote != "" && at.remote != tip {
		ahead, err := e.holds(ctx, at.remote, tip)
		if err != nil {
			return stand{}, err
		}
		unpushed, err := e.holds(ctx, tip, at.remote)
		if err != nil {
			return stand{}, err
		}
		switch {
		case ahead:
			at.on = at.remote
		case !unpushed:
			return stand{}, fmt.Errorf("base %s has diverged from %s/%s: each holds commits the other lacks, so nothing was saved. Join them by hand, then save again", base, e.remote, base)
		}
	}
	trees, err := e.git(ctx, "worktree", "list", "--porcelain")
	if err != nil {
		return stand{}, err
	}
	var dir string
	for _, l := range strings.Split(trees, "\n") {
		if w, ok := strings.CutPrefix(l, "worktree "); ok {
			dir = w
		} else if l == "branch refs/heads/"+base {
			at.checkout = dir
			break
		}
	}
	if at.checkout != "" {
		dirty, err := git(ctx, at.checkout, "status", "--porcelain")
		if err != nil {
			return stand{}, fmt.Errorf("%s is checked out in %s, which cannot be read, so nothing was saved: %w", base, at.checkout, err)
		}
		if dirty != "" {
			return stand{}, fmt.Errorf("%s is checked out in %s with uncommitted changes, so nothing was saved. Commit or clean it, then save again", base, at.checkout)
		}
	}
	return at, nil
}

// holds says whether commit has other in its history.
func (e *edit) holds(ctx context.Context, commit, other string) (bool, error) {
	_, err := e.git(ctx, "merge-base", "--is-ancestor", other, commit)
	return isNot(err)
}

// isNot reads a git that answers yes by exit 0 and no by exit 1.
func isNot(err error) (bool, error) {
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return false, nil
	}
	return err == nil, err
}

// commit makes the commit of the text on at.on and moves no ref to it. It is
// put together in an index of its own, so no checkout sees it.
func (e *edit) commit(ctx context.Context, at stand) (string, error) {
	mode, blob, err := e.entry(ctx, at.on)
	if err != nil {
		return "", err
	}
	_, err = e.git(ctx, "diff", "--quiet", "--no-ext-diff", "--no-textconv", e.readAt, at.on, "--", ":(top,literal)"+e.path)
	if same, err := isNot(err); err != nil {
		return "", fmt.Errorf("read_at %s cannot be compared with %s, so nothing was saved: %w", e.readAt, e.depot.Base, err)
	} else if !same {
		why := "read it again"
		if at.on != at.tip {
			// A read answers the local base, which has the old text still.
			why = fmt.Sprintf("%s here is behind %s: bring it up (git pull --ff-only, or the next landing does), then read it again", e.depot.Base, e.remote)
		}
		return "", fmt.Errorf("%s changed since it was read at %s, so nothing was saved: %s", e.path, e.readAt[:12], why)
	}
	raw, err := gitWith(ctx, e.depot.Path, e.text, nil, "hash-object", "-w", "--stdin")
	if err != nil {
		return "", err
	}
	text := strings.TrimSpace(raw)
	if text == blob {
		return "", fmt.Errorf("%s reads so on %s already: there is nothing to save", e.path, e.depot.Base)
	}
	if mode == "" {
		mode = "100644"
	}
	dir, err := os.MkdirTemp("", "yardr-depotfile")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	index := []string{"GIT_INDEX_FILE=" + filepath.Join(dir, "index")}
	var tree string
	for _, args := range [][]string{
		{"read-tree", at.on},
		{"update-index", "--add", "--cacheinfo", mode + "," + text + "," + e.path},
		{"write-tree"},
	} {
		if tree, err = gitWith(ctx, e.depot.Path, "", index, args...); err != nil {
			return "", err
		}
	}
	return e.git(ctx, "commit-tree", "-p", at.on, "-m", "chore: Edit "+e.path+" in the yard", strings.TrimSpace(tree))
}

// check reads the depot's flows at commit as the yard will, and refuses in the
// reader's words what the edit broke: a flow that does not read and did, or
// does not for another reason, and a stage file saved where no stage is.
// warning is what the edit leaves unread and is not refused for. flow and stage
// are whose file it is, "" where it is no one flow's.
func (e *edit) check(ctx context.Context, on, commit string) (flow, stage, warning string, err error) {
	was, err := e.st.RepoFlowsAt(ctx, e.depot.Name, on)
	if err != nil {
		return "", "", "", err
	}
	is, err := e.st.RepoFlowsAt(ctx, e.depot.Name, commit)
	if err != nil {
		return "", "", "", fmt.Errorf("nothing was saved: %w", err)
	}
	for _, f := range is.Flows {
		if f.Error != "" && !slices.ContainsFunc(was.Flows, func(w store.RepoFlow) bool { return w.Path == f.Path && w.Error == f.Error }) {
			return "", "", "", fmt.Errorf("nothing was saved, since a flow would not read: %s: %s", f.Path, f.Error)
		}
	}
	var warnings []string
	before := map[string]bool{}
	for _, s := range was.StrayStageFiles() {
		p, _, _ := strings.Cut(s, ": ")
		before[p] = true
	}
	for _, s := range is.StrayStageFiles() {
		p, _, _ := strings.Cut(s, ": ")
		if p == e.path {
			return "", "", "", fmt.Errorf("nothing was saved, since no stage would read it: %s", s)
		}
		if !before[p] {
			warnings = append(warnings, s)
		}
	}
	rel := strings.TrimPrefix(e.path, store.RepoFlowDir+"/")
	if name, ok := strings.CutSuffix(rel, ".flow"); ok {
		if !slices.ContainsFunc(is.Flows, func(f store.RepoFlow) bool { return f.Path == e.path }) {
			warnings = append(warnings, e.path+": the yard reads no flow from this file")
		}
		return name, "", strings.Join(warnings, "\n"), nil
	}
	// A stage's name may hold a slash, so the flow is the longest one the path
	// is under, as StrayStageFiles reads it.
	for _, f := range is.Flows {
		if s, ok := strings.CutPrefix(rel, f.Called()+"/"); ok && len(f.Called()) > len(flow) {
			flow, stage = f.Called(), strings.TrimSuffix(s, ".md")
		}
	}
	return flow, stage, strings.Join(warnings, "\n"), nil
}

// notPushed asks the remote what became of a push that failed. A remote that
// has the commit took it, and only the answer was lost: neither moved nor a
// refusal. moved says its base is not the one the commit was built on.
func (e *edit) notPushed(ctx context.Context, at stand, commit string, push error) (moved bool, refusal error) {
	if err := e.fetch(ctx); err != nil {
		return false, fmt.Errorf("the push to %s failed: %w. It could not be asked whether it has the commit %s: read the file again before saving it again (%v)", e.remote, push, commit, err)
	}
	now, err := e.remoteTip(ctx)
	if err != nil {
		return false, err
	}
	if now != "" {
		if has, _ := e.holds(ctx, now, commit); has {
			return false, nil
		}
	}
	return now != at.remote, fmt.Errorf("%s took no push to %s, so nothing was saved: %w", e.remote, e.depot.Base, push)
}

// move brings the local base to commit by fast-forward, as a landing does: in
// the checkout that has it, else the ref alone.
func (e *edit) move(ctx context.Context, at stand, commit string) error {
	if at.checkout != "" {
		_, err := git(ctx, at.checkout, "merge", "--quiet", "--ff-only", commit)
		return err
	}
	_, err := e.git(ctx, "fetch", "--quiet", ".", commit+":refs/heads/"+e.depot.Base)
	return err
}
