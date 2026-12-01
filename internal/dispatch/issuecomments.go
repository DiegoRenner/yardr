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

// A question the bead asks its person is put on the issue it tracks, as a
// comment (docs/links.md). The store decides that as the card is put and
// keeps the comment (store.IssueComment) until it is posted; posting is the
// daemon's, here, for the reasons the issue moves are (issues.go): the call is
// made as the crew member the hook acts as, with the credential only its own
// env_file or env_command holds, outside the store's write, and a daemon
// restarted between the card and the post carries on from the store.
//
// A comment is posted at most once. Its key was chosen when it was queued and
// is sent with every try. Where the source's pack can say which comment a key
// left (thread.posted), each try asks it before it posts anything, so should
// the daemon die between the source's answer and the store's record of it, or
// the answer never arrive, the next try finds the comment and records it.
// Where the source has no such command, the next try sends the same call with
// the same key, and a service that takes the key as the comment's own id
// writes it once: that is what the comment call of such a source must do.

// issueComments posts the issue comments that are due.
func (d *Dispatcher) issueComments(ctx context.Context) error {
	comments, err := d.Store.IssueComments(ctx)
	if err != nil {
		return err
	}
	for _, c := range comments {
		if d.issueDue(c.Source, c.RetryAt) {
			d.issueComment(ctx, c)
		}
	}
	return nil
}

// issueComment posts one comment and records how it ended, or that it is to be
// tried again.
func (d *Dispatcher) issueComment(ctx context.Context, c store.IssueComment) {
	skip := func(why store.IssueSkip) {
		d.Log.Info("issue not commented", "bead", c.Bead, "hook", c.Hook, "issue", c.URL, "reason", why.Reason, "detail", why.Detail)
		if err := d.Store.IssueCommentSkipped(ctx, c.ID, why); err != nil {
			d.Log.Warn("thread_comment_skipped event", "comment", c.ID, "err", err)
			d.issueWait[c.Source] = d.now().Add(d.Backoff) // the comment stays: not asked again at once
		}
	}
	// The store is asked before the source is: a crew member that may not
	// comment there has nothing sent in its name, and a question the bead has
	// moved on from is not told.
	why, err := d.Store.IssueCommentAllowed(ctx, c.ID)
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) { // gone: its hook was removed meanwhile
			d.Log.Warn("issue comment: asking the store", "comment", c.ID, "err", err)
		}
		return
	}
	if why.Reason != "" {
		skip(why)
		return
	}
	decl, src, err := declaredSource(ctx, d.Store, c.Source)
	if err != nil {
		d.Log.Warn("issue comment: reading the source", "comment", c.ID, "err", err)
		return
	}
	switch {
	case decl == nil: // removed since the store looked
		skip(store.IssueSkip{Reason: store.SkipFailed, Detail: fmt.Sprintf("source %s is declared by no line or connector of this yard, so it has no %s call and the yard cannot post in it", c.Source, store.CommentCall)})
		return
	case decl.Link == nil:
		skip(store.IssueSkip{Reason: store.SkipFailed, Detail: fmt.Sprintf("source %s declares no link, so the yard cannot say which issue its URL names", c.Source)})
		return
	}
	dec := hooks.Hold(hooks.Declared{D: decl, Home: d.Home, MintCommand: src.MintCommand}, src)
	// The id the source's thread commands and its comment call know the issue
	// by: what its link makes of the URL.
	issue, err := dec.IssueThread(c.URL)
	if err != nil {
		skip(store.IssueSkip{Reason: store.SkipFailed, Detail: err.Error()})
		return
	}
	// A source whose pack says how to reply in its threads is commented in the
	// way yardr reply does, and its commands are handed the credential
	// credential.env names; any other with a comment call is commented in by
	// the call, which is an update and is sent the credential of one.
	replier, replies := hooks.ReplierFor(c.Source, decl, d.Home, src.MintCommand)
	from := dec.UpdateCredentialFrom
	if replies {
		replier, from = hooks.Hold(replier, src), dec.CredentialFrom
	}
	var cred string
	if decl.Credential != nil {
		if cred, err = d.credential(ctx, c.As, c.Source, decl, from); err != nil {
			d.issueCommentFailed(ctx, c, err, skip)
			return
		}
	}
	cctx, cancel := context.WithTimeout(ctx, issueTimeout)
	var posted store.PostedComment
	if replies {
		posted, err = commentInThread(cctx, replier, c, issue, cred)
	} else {
		posted, err = d.commentByCall(cctx, c, decl, src, issue, cred)
	}
	cancel()
	switch {
	case hooks.Final(err) || errors.As(err, new(refused)):
		skip(store.IssueSkip{Reason: store.SkipFailed, Detail: err.Error()})
	case err != nil:
		d.issueWait[c.Source] = d.now().Add(d.Backoff)
		d.issueCommentFailed(ctx, c, err, skip)
	default:
		delete(d.issueWait, c.Source)
		d.Log.Info("issue commented", "bead", c.Bead, "hook", c.Hook, "issue", c.URL, "comment", posted.ID)
		if err := d.Store.IssueCommented(ctx, c.ID, posted); err != nil {
			d.Log.Warn("thread_comment event", "comment", c.ID, "err", err)
			d.issueWait[c.Source] = d.now().Add(d.Backoff)
		}
	}
}

// refused is a failure of a post that no new try changes, as a command's
// refusal is (hooks.Final): the comment is skipped, not tried again.
type refused struct{ error }

func (e refused) Unwrap() error { return e.error }

// commentInThread posts the comment with the source's thread commands, as
// yardr reply does: the comment the key left is looked for first, and one is
// posted only where there is none. The id a delivery gave the thread is the one
// it is known by there; a link made from a URL alone is named by the URL.
func commentInThread(ctx context.Context, r hooks.Replier, c store.IssueComment, issue, cred string) (store.PostedComment, error) {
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
		return store.PostedComment{}, err
	}
	return store.PostedComment{ID: posted.ID, URL: posted.URL}, nil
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
func (d *Dispatcher) commentByCall(ctx context.Context, c store.IssueComment, decl *source.Declaration, src *store.Source, issue, cred string) (store.PostedComment, error) {
	call, ok := decl.Call(store.CommentCall)
	if !ok {
		return store.PostedComment{}, refused{fmt.Errorf("source %s declares no %s call, so the yard cannot post in it", decl.Name, store.CommentCall)}
	}
	if slices.ContainsFunc(commentParams, func(name string) bool {
		return !slices.ContainsFunc(call.Params, func(p source.Param) bool { return p.Name == name })
	}) {
		return store.PostedComment{}, refused{fmt.Errorf("the %s call of source %s does not take issue, body and key, which the yard posts a comment with", store.CommentCall, decl.Name)}
	}
	// What a call sends is held from the host its credential was not given
	// for, as a thread command is (store.Source.CredentialHeld).
	if held := src.CredentialHeld(decl); held != "" {
		return store.PostedComment{}, fmt.Errorf("source %s: %s", decl.Name, held)
	}
	// A minted credential is minted with the issue as its scope, as the thread
	// commands' is.
	if decl.Credential.Minted() {
		inputs, err := source.UnmintRef(cred, decl.Credential.Mint)
		if err != nil {
			return store.PostedComment{}, err
		}
		if inputs != nil {
			if cred, _, err = source.Mint(ctx, decl, src.Mint, inputs, issue); err != nil {
				return store.PostedComment{}, err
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
		return store.PostedComment{}, refused{err}
	case err != nil:
		return store.PostedComment{}, err
	case !res.OK():
		return store.PostedComment{}, fmt.Errorf("source %s answered %d", decl.Name, res.Status)
	}
	return store.PostedComment{ID: c.Key}, nil
}

// issueCommentFailed has a comment that failed tried again, after the wait a
// move has (issueRetry), or gives it up when it has failed IssueTries times.
func (d *Dispatcher) issueCommentFailed(ctx context.Context, c store.IssueComment, cause error, skip func(store.IssueSkip)) {
	tries := c.Attempts + 1
	if c.Attempts == 0 {
		d.Log.Warn("issue comment failed; trying again", "bead", c.Bead, "hook", c.Hook, "issue", c.URL, "err", cause)
	}
	// Recorded also when it is the last, so the event counts every try.
	if err := d.Store.IssueCommentFailed(ctx, c.ID, cause.Error(), d.issueRetry(tries)); err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			d.Log.Warn("issue comment: recording the failure", "comment", c.ID, "err", err)
		}
		return
	}
	if tries >= d.IssueTries {
		skip(store.IssueSkip{Reason: store.SkipFailed, Detail: fmt.Sprintf("gave up after %d tries: %v", tries, cause)})
	}
}
