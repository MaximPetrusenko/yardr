package dispatch

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"yardr.dev/yardr/internal/hooks"
	"yardr.dev/yardr/internal/source"
	"yardr.dev/yardr/internal/store"
)

// A comment on an issue (issues.go) is posted at most once. Its key was chosen
// when it was queued and is sent with every try. Where the source's pack can
// say which comment a key left (thread.posted), each try asks it before it
// posts anything, so should the daemon die between the source's answer and the
// store's record of it, or the answer never arrive, the next try finds the
// comment and records it. Where the source has no such command, the next try
// sends the same call with the same key, and a service that takes the key as
// the comment's own id writes it once: that is what the comment call of such a
// source must do.

// commentCall is how the source is commented in, or the refusal of a comment it
// cannot take. A source whose pack says how to reply in its threads is
// commented in the way yardr reply does, and its commands are handed the
// credential credential.env names; any other with a comment call is commented
// in by the call, which is an update and is sent the credential of one.
func (d *Dispatcher) commentCall(_ context.Context, c store.IssueChange, decl *source.Declaration, src *store.Source) (issueCall, error) {
	if decl == nil || decl.Link == nil {
		return issueCall{}, refused(fmt.Errorf("source %s declares no link, so the yard cannot say which issue its URL names", c.Source))
	}
	dec := hooks.Hold(hooks.Declared{D: decl, Home: d.Home, MintCommand: src.MintCommand}, src)
	// The id the source's thread commands and its comment call know the issue
	// by: what its link makes of the URL.
	issue, err := dec.IssueThread(c.URL)
	if err != nil {
		return issueCall{}, refused(err)
	}
	call := issueCall{dec.UpdateCredentialFrom, func(ctx context.Context, cred string) (store.IssueAnswer, error) {
		return d.commentByCall(ctx, c, decl, src, issue, cred)
	}}
	if replier, ok := hooks.ReplierFor(c.Source, decl, d.Home, src.MintCommand); ok {
		call = issueCall{dec.CredentialFrom, func(ctx context.Context, cred string) (store.IssueAnswer, error) {
			return commentInThread(ctx, hooks.Hold(replier, src), c, issue, cred)
		}}
	}
	if decl.Credential == nil {
		call.from = nil
	}
	return call, nil
}

// commentInThread posts the comment with the source's thread commands, as
// yardr reply does: the comment the key left is looked for first, and one is
// posted only where there is none. The id a delivery gave the thread is the one
// it is known by there; a link made from a URL alone is named by the URL.
func commentInThread(ctx context.Context, r hooks.Replier, c store.IssueChange, issue, cred string) (store.IssueAnswer, error) {
	thread := issue
	if c.Thread != "" {
		thread = c.Thread
	}
	// The issue, not a comment on it: the post is a new top-level comment.
	env := hooks.Envelope{Source: c.Source, Type: "issue", Thread: hooks.Thread{ID: thread, URL: c.URL}}
	posted, err := r.Posted(ctx, env, c.Key, cred)
	if err == nil && posted == nil {
		var m hooks.Message
		m, err = r.Reply(ctx, env, "", c.Body, c.Key, cred)
		posted = &m
	}
	if err != nil {
		return store.IssueAnswer{}, err
	}
	return store.IssueAnswer{Comment: posted.ID, CommentURL: posted.URL}, nil
}

// commentParams are what the comment call of a source the yard posts in
// takes: the issue (what its link makes of the URL), the words, and the key,
// which the service takes as the comment's own id.
var commentParams = []string{"issue", "body", "key"}

// commentByCall posts the comment with the call the source declares for it,
// as the crew member the hook acts as (the call the member was granted). The
// key is sent as the call's own, and in the header the declaration names for
// it, if any: what a try whose answer was lost sends again, so the service
// writes the comment once. A service answering 2xx took it; the comment is then
// known by its key, as the call has the key for its id.
func (d *Dispatcher) commentByCall(ctx context.Context, c store.IssueChange, decl *source.Declaration, src *store.Source, issue, cred string) (store.IssueAnswer, error) {
	call, ok := decl.Call(store.CommentCall)
	if !ok {
		return store.IssueAnswer{}, refused(fmt.Errorf("source %s declares no %s call, so the yard cannot post in it", decl.Name, store.CommentCall))
	}
	if slices.ContainsFunc(commentParams, func(name string) bool {
		return !slices.ContainsFunc(call.Params, func(p source.Param) bool { return p.Name == name })
	}) {
		return store.IssueAnswer{}, refused(fmt.Errorf("the %s call of source %s does not take issue, body and key, which the yard posts a comment with", store.CommentCall, decl.Name))
	}
	// What a call sends is held from the host its credential was not given
	// for, as a thread command is (store.Source.CredentialHeld).
	if held := src.CredentialHeld(decl); held != "" {
		return store.IssueAnswer{}, fmt.Errorf("source %s: %s", decl.Name, held)
	}
	// A minted credential is minted with the issue as its scope, as the thread
	// commands' is.
	if decl.Credential.Minted() {
		inputs, err := source.UnmintRef(cred, decl.Credential.Mint)
		if err != nil {
			return store.IssueAnswer{}, err
		}
		if inputs != nil {
			if cred, _, err = source.Mint(ctx, decl, src.Mint, inputs, issue); err != nil {
				return store.IssueAnswer{}, err
			}
		}
	}
	params := map[string]string{"issue": issue, "body": c.Body, "key": c.Key}
	res, err := source.MakeCall(ctx, decl, store.CommentCall, params, cred, c.Key, d.Home, store.ReadSecretFile)
	var failed *source.CallError
	switch {
	case errors.As(err, &failed) && slices.Contains([]string{source.NoCall, source.BadParam, source.Refused, source.Redirect, source.BuildRefused}, failed.Reason):
		// Refused for what the call or the source is, so a new try would be
		// refused the same way.
		return store.IssueAnswer{}, refused(err)
	case err != nil:
		return store.IssueAnswer{}, err
	case !res.OK():
		return store.IssueAnswer{}, fmt.Errorf("source %s answered %d", decl.Name, res.Status)
	}
	return store.IssueAnswer{Comment: c.Key}, nil
}
