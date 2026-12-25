package dispatch

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"yardr.dev/yardr/internal/config"
	"yardr.dev/yardr/internal/hooks"
	"yardr.dev/yardr/internal/source"
	"yardr.dev/yardr/internal/store"
)

// A hook with a map moves the issue a bead tracks when the bead enters a
// stage, and a question the bead asks its person is put on the issue as a
// comment (docs/links.md). The store decides both as the bead's event is
// logged, and keeps the change (store.IssueChange) until it is made; making it
// is the daemon's, here, for three reasons. The call needs the credential of
// the crew member the hook acts as, which is in its env_file or comes from its
// env_command: the daemon reads both for the panes it starts, the server
// holds no one's tokens. The call must be outside the store's write, and the
// daemon is what already calls a source between passes (in rules.go and ci.go)
// and waits out its outages. And every pass re-reads the changes from the
// store, so a daemon restarted, or replaced by a new build, between the event
// and the call carries on with no state of its own.
//
// A change is made at most once: it is gone from the store with the event that
// says how it ended. Should the daemon die between the source's answer to a
// move and that write, the next pass reads the issue again, finds it at the
// status and logs the move as skipped: the issue is still changed once. How a
// comment is posted once is in issuecomments.go.

// issueTimeout bounds one call to a source from a pass, which holds up
// routing while it waits.
const issueTimeout = 30 * time.Second

// issues makes the issue changes that are due, the moves before the comments: a
// comment that fails has its source waited for, which is not to hold back a move
// due in the same pass.
func (d *Dispatcher) issues(ctx context.Context) error {
	changes, err := d.Store.IssueChanges(ctx)
	if err != nil {
		return err
	}
	slices.SortStableFunc(changes, func(a, b store.IssueChange) int {
		return cmp.Compare(min(len(a.Body), 1), min(len(b.Body), 1))
	})
	if d.issueWait == nil {
		d.issueWait = map[string]time.Time{}
	}
	for _, c := range changes {
		// Due when its own retry has come and the source has not just failed
		// another call. A source that failed one is not asked for the next in
		// the same breath: each would wait out its own timeout.
		if (c.RetryAt == nil || !d.now().Before(*c.RetryAt)) && !d.now().Before(d.issueWait[c.Source]) {
			d.issueChange(ctx, c)
		}
	}
	return nil
}

// issueCall is how a change is made in its source: from reads the crew member's
// credential out of what its env sets, nil where the source takes none, and
// send makes the change with it.
type issueCall struct {
	from func(get func(name string) string) (string, error)
	send func(ctx context.Context, cred string) (store.IssueAnswer, error)
}

// skipped is a change that is not made and not tried again, as an error.
type skipped struct{ store.IssueSkip }

func (s skipped) Error() string { return s.Detail }

// refused is the failure of a change that no new try mends.
func refused(err error) error {
	return skipped{store.IssueSkip{Reason: store.SkipFailed, Detail: err.Error()}}
}

// issueChange makes one change and records how it ended, or that it is to be
// tried again.
func (d *Dispatcher) issueChange(ctx context.Context, c store.IssueChange) {
	log := d.Log.With("change", c.ID, "bead", c.Bead, "hook", c.Hook, "issue", c.URL)
	wait := func() { d.issueWait[c.Source] = d.now().Add(d.Backoff) }
	skip := func(why store.IssueSkip) {
		log.Info("issue not changed", "state", c.State, "reason", why.Reason, "detail", why.Detail)
		if err := d.Store.IssueChangeSkipped(ctx, c.ID, why); err != nil {
			log.Warn("issue change: recording the skip", "err", err)
			wait() // the change stays: not asked again at once
		}
	}
	// failed has the change tried again, or gives it up.
	failed := func(cause error) {
		if c.Attempts == 0 {
			log.Warn("issue change failed; trying again", "state", c.State, "err", cause)
		}
		tries, at, final := d.retry(c.Attempts, d.IssueTries)
		// Recorded also when it is the last, so the event counts every try.
		if err := d.Store.IssueChangeFailed(ctx, c.ID, cause.Error(), at); err != nil {
			if !errors.Is(err, store.ErrNotFound) {
				log.Warn("issue change: recording the failure", "err", err)
			}
		} else if final {
			skip(store.IssueSkip{Reason: store.SkipFailed, Detail: fmt.Sprintf("gave up after %d tries: %v", tries, cause)})
		}
	}
	// The store is asked before the source is: a crew member that may not make
	// the change has nothing sent in its name, and a question the bead has
	// moved on from is not told.
	why, err := d.Store.IssueChangeAllowed(ctx, c.ID)
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) { // gone: its hook was removed meanwhile
			log.Warn("issue change: asking the store", "err", err)
		}
		return
	}
	if why.Reason != "" {
		skip(why)
		return
	}
	decl, src, err := declaredSource(ctx, d.Store, c.Source)
	if err != nil {
		log.Warn("issue change: reading the source", "err", err)
		return
	}
	prepare := d.moveCall
	if c.Body != "" {
		prepare = d.commentCall
	}
	call, err := prepare(ctx, c, decl, src)
	var answer store.IssueAnswer
	if err == nil {
		cred := ""
		if call.from != nil {
			// The crew member's failure and not the source's, which is asked
			// for the next change all the same.
			if cred, err = d.credential(ctx, c.As, c.Source, decl, call.from); err != nil {
				failed(err)
				return
			}
		}
		cctx, cancel := context.WithTimeout(ctx, issueTimeout)
		answer, err = call.send(cctx, cred)
		cancel()
	}
	if hooks.Final(err) {
		err = refused(err)
	}
	var no skipped
	switch {
	case errors.As(err, &no):
		skip(no.IssueSkip)
	case err != nil:
		wait()
		failed(err)
	default:
		delete(d.issueWait, c.Source)
		log.Info("issue changed", "state", c.State, "status", answer.Status, "was", answer.Was, "comment", answer.Comment)
		if err := d.Store.IssueChanged(ctx, c.ID, answer); err != nil {
			log.Warn("issue change: recording it", "err", err)
			wait()
		}
	}
}

// moveCall is how the source moves an issue, or the refusal of a move it cannot
// make.
func (d *Dispatcher) moveCall(ctx context.Context, c store.IssueChange, decl *source.Declaration, src *store.Source) (issueCall, error) {
	mint := ""
	if src != nil {
		mint = src.MintCommand
	}
	f, ok := hooks.ForwarderFor(c.Source, decl, d.Home, mint)
	if !ok {
		return issueCall{}, refused(fmt.Errorf("yardr cannot move an issue in %s (it can in %s)", c.Source, strings.Join(hooks.Forwardable(allDeclarations(ctx, d.Store)...), ", ")))
	}
	f = hooks.Hold(f, src)
	// The link must name an issue or a pull request, whatever id a delivery
	// gave its thread: a thread that is neither (the branch a CI run on no
	// pull request belongs to, which a makes line tracks) has no status to
	// move, and the thread command could not read it. It is skipped here, at
	// once, rather than tried again until it is given up.
	thread, err := f.IssueThread(c.URL)
	if err != nil {
		return issueCall{}, refused(err)
	}
	// The id a delivery gave the thread is the one it is known by there.
	if c.Thread != "" {
		thread = c.Thread
	}
	return issueCall{f.CredentialFrom, func(ctx context.Context, cred string) (store.IssueAnswer, error) {
		res, err := f.Forward(ctx, thread, c.State, cred)
		if err != nil {
			return store.IssueAnswer{}, err
		}
		if !res.Changed {
			detail := fmt.Sprintf("the issue is %s, which is at or past %s", res.Status, c.State)
			if _, label := hooks.Label(c.State); label {
				detail = fmt.Sprintf("the issue is %s already", res.Status)
			}
			return store.IssueAnswer{}, skipped{store.IssueSkip{Reason: store.SkipPast, Detail: detail,
				Status: res.Status, Title: res.Thread.Title, Thread: res.Thread.ID}}
		}
		return store.IssueAnswer{Thread: res.Thread.ID, Title: res.Thread.Title, Status: res.Status, Was: res.Was, Instead: res.Instead}, nil
	}}, nil
}

// credential is the crew member's credential for a source: what its env_file
// and env_command set for it (config.ReadCrewEnv), the one its own pane
// would use, asked for again at each move. Nothing else is tried: the
// daemon's environment is the operator's. decl is the yard's declared
// source of that name, nil when the yard declares none. from reads the
// credential out of what the member sets: the source's CredentialFrom, or the
// one of an update (hooks.Declared.UpdateCredentialFrom).
func (d *Dispatcher) credential(ctx context.Context, member, source string, decl *source.Declaration, from func(get func(name string) string) (string, error)) (string, error) {
	r, err := d.Store.GetCrew(ctx, member)
	if err != nil {
		return "", err
	}
	names := hooks.CredentialNames(source, decl)
	env, err := config.ReadCrewEnv(ctx, r.Name, r.Dir, d.Home, r.Config, store.ReadEnvFileEntries, store.ParseEnv)
	if !env.Set() {
		return "", fmt.Errorf("crew member %s has no env_file or env_command, where its %s is read from", member, names)
	}
	if err != nil {
		return "", err
	}
	cred, err := from(env.Get)
	if missing := (*hooks.MissingCredential)(nil); errors.As(err, &missing) {
		return "", fmt.Errorf("crew member %s's %s does not set %s", member, env.From(), names)
	}
	if err != nil {
		return "", fmt.Errorf("crew member %s's %s: %w", member, env.From(), err)
	}
	return cred, nil
}

// declOf is the yard's declared source of that name, nil when the yard
// declares none or one that does not read: a store failure is logged,
// and the next event reads it again.
func (d *Dispatcher) declOf(ctx context.Context, name string) *source.Declaration {
	decl, _, err := declaredSource(ctx, d.Store, name)
	if err != nil {
		d.Log.Warn("hook event: reading the source", "source", name, "err", err)
	}
	return decl
}

// findDecl is the declaration of name among decls, nil when none declares it.
func findDecl(decls []*source.Declaration, name string) *source.Declaration {
	for _, d := range decls {
		if d != nil && d.Name == name {
			return d
		}
	}
	return nil
}

// declaredSource is the yard's declared source of that name and its record,
// nil when the yard declares none.
func declaredSource(ctx context.Context, st store.API, name string) (*source.Declaration, *store.Source, error) {
	src, err := st.GetSource(ctx, name)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	d, err := src.Declaration()
	if err != nil {
		return nil, nil, fmt.Errorf("source %s: its declaration is not read by this yardr: %w", name, err)
	}
	return src.Resolved(d), src, nil
}

// allDeclarations lists the yard's declared sources, skipping ones no
// yardr reads.
func allDeclarations(ctx context.Context, st store.API) []*source.Declaration {
	srcs, err := st.Sources(ctx)
	if err != nil {
		return nil
	}
	var out []*source.Declaration
	for i := range srcs {
		if d, err := srcs[i].Declaration(); err == nil {
			out = append(out, srcs[i].Resolved(d))
		}
	}
	return out
}
