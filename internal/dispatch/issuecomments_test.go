package dispatch_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"yardr.dev/yardr/internal/scripttest"
	"yardr.dev/yardr/internal/store"
)

// commentFlow is issueFlow with a stage where people decide, which a work
// stage reaches on the outcome question.
const commentFlow = `
backlog  -> new
new      -> review on done | decide on question | backlog
review   -> merged on done | new on changes
decide   -> new | backlog
merged terminal
`

const commentDecideFile = `A bead here waits for a person.

## Ask
kind: moves
question: Where should this report go next?
context:
- The latest note says what could not be answered.
`

// acmeIssue is an issue of acme, which a bead tracks.
const acmeIssue = "https://acme.test/issue/ACME-1"

// acmeSay is a source with nothing but what a comment needs: its issues a bead
// can track, a hook that acts as a crew member, a credential, and a comment
// call. It has no thread command, so the yard cannot reply in it as yardr reply
// does, and none that sets a status. BASE is where its service is; CREDENTIAL
// is how its credential is declared (an acmeCredential's decl); KEY_PARAM is
// the parameter the service takes as the comment's own id, and KEY_BODY the
// body that carries it, which declareAcme leaves out for a call that takes none.
const acmeSay = `name: acme
base: BASE
credential:
CREDENTIAL  header: "Authorization: Bearer {credential}"
idempotency: Idempotency-Key
hook:
  verify:
    scheme: hmac-sha256
    signed: body
    signature: { header: Acme-Signature, encoding: hex }
    delivery: { header: Acme-Delivery }
  bodies: repeat
  normalize: [normalize]
link:
  host: acme.test
  issue: '^/issue/([A-Z]+-[0-9]+)'
  fixed: "https://acme.test/issue/{1}"
  thread: "{1}"
calls:
  comment:
    kind: update
    params:
      issue: { type: string, max: 64 }
      body: { type: string, max: 65536 }
      KEY_PARAM
    request:
      method: POST
      path: /comment
      body: { issue: "{issue}", body: "{body}"KEY_BODY }
`

// acmeService is the service of acme: it takes a comment under its key once. A
// key it has taken it answers as it did the first time, which is what the key
// is for. lose has it take a comment and drop the connection without a word, as
// a service does that failed after it wrote.
type acmeService struct {
	mu       sync.Mutex
	comments map[string]acmeComment // by key
	posts    int                    // requests that carried a comment, repeats included
	lose     atomic.Bool
	srv      *httptest.Server
	cred     acmeCredential
}

// acmeComment is what the service holds of a comment it took.
type acmeComment struct {
	Issue, Body string
	Auth        string // the Authorization header it came with
	IdemKey     string // the Idempotency-Key header
}

// acmeCredential is one way acme's credential is declared, the lines the
// yardmaster's env_file sets for it, and the token the service takes for a
// comment: the one acme names for its updates, which is not the one for reads
// that the yardmaster has as well, or the one a mint answers for the issue.
type acmeCredential struct {
	decl, env, token string
	// mint is the program the mint_command setting names, where the
	// credential is minted: it answers a token for the scope it is asked.
	mint string
}

var (
	acmeUpdates = acmeCredential{
		decl:  "  env: ACME_TOKEN\n  update_env: ACME_UPDATE_TOKEN\n",
		env:   "ACME_TOKEN=acme-for-reads\nACME_UPDATE_TOKEN=acme-for-updates\n",
		token: "acme-for-updates",
	}
	acmeMinted = acmeCredential{
		decl:  "  env: ACME_TOKEN\n  mint: [ACME_APP_ID, ACME_APP_KEY]\n",
		env:   "ACME_APP_ID=app-1\nACME_APP_KEY=key-1\n",
		token: "minted-for-ACME-1",
		mint: `#!/bin/sh
scope=$(sed -n 's/.*"scope":"\([^"]*\)".*/\1/p')
printf '{"token":"minted-for-%s","expires_at":"2099-01-01T00:00:00Z"}' "$scope"
`,
	}
)

func newAcmeService(t *testing.T, cred acmeCredential) *acmeService {
	t.Helper()
	a := &acmeService{comments: map[string]acmeComment{}, cred: cred}
	a.srv = httptest.NewServer(a)
	t.Cleanup(a.srv.Close)
	return a
}

func (a *acmeService) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var in struct{ Issue, Body, Key string }
	if r.Method != http.MethodPost || r.URL.Path != "/comment" || json.NewDecoder(r.Body).Decode(&in) != nil {
		http.Error(w, "no such call", http.StatusNotFound)
		return
	}
	if r.Header.Get("Authorization") != "Bearer "+a.cred.token {
		http.Error(w, "who are you", http.StatusUnauthorized)
		return
	}
	a.mu.Lock()
	a.posts++
	if _, taken := a.comments[in.Key]; !taken {
		a.comments[in.Key] = acmeComment{Issue: in.Issue, Body: in.Body, Auth: r.Header.Get("Authorization"), IdemKey: r.Header.Get("Idempotency-Key")}
	}
	a.mu.Unlock()
	if a.lose.Load() {
		conn, _, err := w.(http.Hijacker).Hijack()
		if err == nil {
			conn.Close()
		}
		return
	}
	json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
}

// held is what the service holds, as a copy.
func (a *acmeService) held() (comments map[string]acmeComment, posts int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := map[string]acmeComment{}
	for k, c := range a.comments {
		out[k] = c
	}
	return out, a.posts
}

// declareAcme declares acme, with a comment call that takes a key or not, and a
// hook that acts as the yardmaster, whose env_file sets the credential. It is
// given to newCommentYard, which has no operator yet to grant what the
// yardmaster may call: grantAcme does, after.
func (a *acmeService) declareAcme(keyed bool) func(t *testing.T, y *issueYard) {
	return a.declareAcmeKind(keyed, "update")
}

func (a *acmeService) declareAcmeKind(keyed bool, kind string) func(t *testing.T, y *issueYard) {
	return func(t *testing.T, y *issueYard) {
		t.Helper()
		ctx := context.Background()
		param, body := "key: { type: string, max: 36 }", `, key: "{key}"`
		if !keyed {
			param, body = "# no key", ""
		}
		text := strings.NewReplacer("BASE", a.srv.URL, "CREDENTIAL", a.cred.decl, "KEY_PARAM", param, "KEY_BODY", body).Replace(acmeSay)
		text = strings.Replace(text, "kind: update", "kind: "+kind, 1)
		if kind != "update" {
			text = strings.Replace(text, "idempotency: Idempotency-Key\n", "", 1)
		}
		_, err := y.api.PutSource(ctx, "acme.yaml", text, "me")
		must(t, err)
		if a.cred.mint != "" {
			mint := filepath.Join(t.TempDir(), "mint")
			scripttest.Write(t, mint, a.cred.mint)
			_, err = y.api.SetSource(ctx, "acme", store.SourceMintCommand, mint, "me")
			must(t, err)
		}
		env, err := os.ReadFile(y.env)
		must(t, err)
		must(t, os.WriteFile(y.env, append(env, []byte(a.cred.env)...), 0o600))
		must(t, y.api.SetIdentity(ctx, "yardmaster", "acme", store.Identity{ID: "u-yardmaster"}, "me"))
		_, err = y.api.PutHook(ctx, store.Hook{Name: "acme", Source: "acme", SecretFile: "/s", As: "yardmaster"}, "me")
		must(t, err)
	}
}

// grantAcme lets the yardmaster call acme's comment, as the operator does.
func grantAcme(t *testing.T, y *issueYard) {
	t.Helper()
	_, err := y.api.GrantSource(context.Background(), "acme", store.CommentCall, store.Grantee{Crew: "yardmaster"}, "", "jo")
	must(t, err)
}

// newCommentYard is the issue yard with the pack's Linear against the
// stand-in, a decide stage that asks ada, and the grant of the comment call
// to the yardmaster, which the linear hook acts as. declare is what else the
// yard declares, before the yard has an operator to be asked for it.
func newCommentYard(t *testing.T, declare ...func(t *testing.T, y *issueYard)) *issueYard {
	t.Helper()
	home := t.TempDir()
	y := newIssueYardIn(t, home)
	y.declareLinearPack(t, home)
	for _, f := range declare {
		f(t, y)
	}
	ctx := context.Background()
	stages := store.HomeStageDir(home, "yard")
	must(t, os.MkdirAll(stages, 0o755))
	must(t, os.WriteFile(filepath.Join(stages, "decide.md"), []byte(commentDecideFile), 0o644))
	flow, err := store.ParseFlow(commentFlow)
	must(t, err)
	flow.Name = "yard"
	_, err = y.api.PutFlow(ctx, *flow, "me")
	must(t, err)
	must(t, y.api.SetSetting(ctx, store.OperatorSetting, "jo", "jo"))
	_, err = y.api.AddUser(ctx, "ada", "jo")
	must(t, err)
	must(t, y.api.PutGroup(ctx, store.Group{Name: "decide-people", Runner: "manual", Members: []string{"ada"}}, "jo"))
	_, err = y.api.AddRoute(ctx, store.Route{Stage: "decide", Group: "decide-people"}, "jo")
	must(t, err)
	_, err = y.api.GrantSource(ctx, "linear", "comment", store.Grantee{Crew: "yardmaster"}, "", "jo")
	must(t, err)
	return y
}

// ask makes the builder of bead id, in new, ask its person a question.
func (y *issueYard) ask(t *testing.T, id string) {
	t.Helper()
	ctx := context.Background()
	must(t, y.api.AddNote(ctx, id, "Suggest backlog: the post cannot say who owns it.\nWho should own this report?", "me"))
	_, err := y.api.Done(ctx, id, "question", "", store.Expect{}, "me")
	must(t, err)
}

// comments are the comments still to post.
func (y *issueYard) comments(t *testing.T) []store.IssueComment {
	t.Helper()
	cs, err := y.api.IssueComments(context.Background())
	must(t, err)
	return cs
}

// eventsOf are the events of kind on the bead, oldest first.
func (y *issueYard) eventsOf(t *testing.T, id, kind string) []store.Event {
	t.Helper()
	evs, err := y.api.Events(context.Background(), id, 0)
	must(t, err)
	var out []store.Event
	for _, e := range evs {
		if e.Kind == kind {
			out = append(out, e)
		}
	}
	return out
}

// A question the builder asks its person is put on the issue as a comment, by
// the crew member the hook acts as. The words are the ones the card has. The
// source failing keeps it to be tried again, after the wait and not before. An
// answer lost after the source took the comment finds it by its key on the
// next try and posts nothing again. The comment's id then stands on the bead,
// on the first line of a note, and nothing is left to do.
func TestIssueCommentPostedOnce(t *testing.T) {
	t.Parallel()
	y := newCommentYard(t)
	ctx := context.Background()
	y.bead(t, "yard-a", issueA)
	y.to(t, "yard-a", "new")
	y.ask(t, "yard-a")
	queued := y.comments(t)
	if len(queued) != 1 {
		t.Fatalf("comments %+v, want one", queued)
	}
	key, body := queued[0].Key, queued[0].Body
	if !strings.Contains(body, "**new asks a question before the bead goes on — yard-a: yard-a**") ||
		!strings.Contains(body, "- Asked at new by me.") ||
		!strings.Contains(body, "Who should own this report?") || !strings.Contains(body, "1. **new**: Answer: ") ||
		!strings.Contains(body, "A reply on this issue does not answer it.") {
		t.Fatalf("the comment says:\n%s", body)
	}

	// The source is down: the comment stays, with what went wrong, and is not
	// asked for again before its time.
	y.down.Store(true)
	y.pass(t)
	left := y.comments(t)
	if len(left) != 1 || left[0].Attempts != 1 || left[0].RetryAt == nil || left[0].Error == "" || left[0].Key != key {
		t.Fatalf("after the source failed: %+v", left)
	}
	y.down.Store(false)
	asked := y.asked.Load()
	y.pass(t)
	if y.asked.Load() != asked {
		t.Fatal("a comment tried again before its time")
	}

	// The source takes the comment and its answer is lost.
	y.lose.Store(true)
	y.now = y.now.Add(time.Minute)
	y.pass(t)
	if got := y.lin.LinearComments("YRD-1"); len(got) != 1 || got[0].ID != key || got[0].Body != body {
		t.Fatalf("comments on the issue %+v, want the one posted under its key", got)
	}
	if left := y.comments(t); len(left) != 1 || left[0].Attempts != 2 {
		t.Fatalf("after the answer was lost: %+v", left)
	}

	// The next try asks for the comment its key left, finds it and records it:
	// nothing is created again.
	y.lose.Store(false)
	created := y.creates.Load()
	y.now = y.now.Add(time.Hour)
	y.pass(t)
	if y.creates.Load() != created {
		t.Fatalf("a comment that was posted was created again")
	}
	if got := y.lin.LinearComments("YRD-1"); len(got) != 1 {
		t.Fatalf("comments on the issue %+v, want the one", got)
	}
	if left := y.comments(t); len(left) != 0 {
		t.Fatalf("comments left to post: %+v", left)
	}
	evs := y.eventsOf(t, "yard-a", "thread_comment")
	if len(evs) != 1 || evs[0].Actor != "hook:linear" || evs[0].Data["comment"] != key || evs[0].Data["crew"] != "yardmaster" ||
		evs[0].Data["stage"] != "decide" || evs[0].Data["url"] != issueA {
		t.Fatalf("thread_comment %+v", evs)
	}
	notes, err := y.api.Notes(ctx, "yard-a")
	must(t, err)
	last := notes[len(notes)-1]
	if first, _, _ := strings.Cut(last.Text, "\n"); first != "comment "+key || last.Author != "hook:linear" {
		t.Fatalf("last note %+v, want one whose first line is the comment's id", last)
	}

	// Later passes do nothing more.
	y.now = y.now.Add(time.Hour)
	y.pass(t)
	if y.creates.Load() != created {
		t.Fatal("a posted comment was posted again")
	}
}

// A source with nothing of the thread commands but a comment call is posted in
// by that call, as the crew member the hook acts as and with its credential: the
// one acme names for its updates, or the token its mint answers for the issue.
// The call carries the issue its link names, the card's words and the key the
// comment was queued with. The service takes the comment and the answer is lost;
// the next try sends the same key, the service writes nothing more, and the id
// the bead is told of is the key. The header the declaration names carries the
// key too.
func TestIssueCommentByCall(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name string
		cred acmeCredential
	}{
		{"the credential of an update", acmeUpdates},
		{"a minted credential", acmeMinted},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			svc := newAcmeService(t, c.cred)
			y := newCommentYard(t, svc.declareAcme(true))
			grantAcme(t, y)
			ctx := context.Background()
			y.bead(t, "yard-a", acmeIssue)
			y.to(t, "yard-a", "new")
			y.ask(t, "yard-a")
			queued := y.comments(t)
			if len(queued) != 1 || queued[0].Source != "acme" || queued[0].Key == "" {
				t.Fatalf("comments %+v, want one of acme", queued)
			}
			key, body := queued[0].Key, queued[0].Body

			svc.lose.Store(true)
			y.pass(t)
			if got, posts := svc.held(); posts != 1 || len(got) != 1 || got[key].Body != body {
				t.Fatalf("the service took %d requests and holds %+v, want one comment with the card's words", posts, got)
			}
			if left := y.comments(t); len(left) != 1 || left[0].Attempts != 1 || left[0].Key != key || !strings.Contains(left[0].Error, "no answer") {
				t.Fatalf("after the answer was lost: %+v", left)
			}

			svc.lose.Store(false)
			y.now = y.now.Add(time.Hour)
			y.pass(t)
			got, posts := svc.held()
			want := acmeComment{Issue: "ACME-1", Body: body, Auth: "Bearer " + c.cred.token, IdemKey: key}
			if posts != 2 || len(got) != 1 || got[key] != want {
				t.Fatalf("the service took %d requests and holds %+v, want one comment %+v under the key", posts, got, want)
			}
			if left := y.comments(t); len(left) != 0 {
				t.Fatalf("comments left to post: %+v", left)
			}
			evs := y.eventsOf(t, "yard-a", "thread_comment")
			if len(evs) != 1 || evs[0].Actor != "hook:acme" || evs[0].Data["comment"] != key || evs[0].Data["crew"] != "yardmaster" ||
				evs[0].Data["stage"] != "decide" || evs[0].Data["url"] != acmeIssue {
				t.Fatalf("thread_comment %+v", evs)
			}
			notes, err := y.api.Notes(ctx, "yard-a")
			must(t, err)
			last := notes[len(notes)-1]
			if first, _, _ := strings.Cut(last.Text, "\n"); first != "comment "+key || last.Author != "hook:acme" {
				t.Fatalf("last note %+v, want one whose first line is the comment's id", last)
			}

			// Nothing more on a later pass, and nothing was said in Linear.
			y.now = y.now.Add(time.Hour)
			y.pass(t)
			if _, posts := svc.held(); posts != 2 || y.creates.Load() != 0 {
				t.Fatalf("a posted comment was posted again: %d requests, %d creates in Linear", posts, y.creates.Load())
			}
		})
	}
}

// A comment that is not posted says so on the bead, with why, and nothing is
// sent: the crew member the hook acts as holds no grant of the source's comment
// call, or the source declares none, or its call does not take what the yard
// posts with, or the bead has left the stay the question was asked in, or the
// hook was removed.
func TestIssueCommentSkipped(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name string
		// declare is what the yard declares besides Linear, and after what
		// happens once the question is queued.
		declare, after func(t *testing.T, y *issueYard)
		issue          string
		reason, detail string
	}{
		{"no grant", nil, func(t *testing.T, y *issueYard) {
			_, err := y.api.RevokeSource(context.Background(), "linear", "comment", store.Grantee{Crew: "yardmaster"}, "", "jo")
			must(t, err)
		}, issueA, store.SkipNoGrant, "yardr source grant linear comment --crew yardmaster"},
		{"the bead moved on", nil, func(t *testing.T, y *issueYard) {
			_, err := y.api.Advance(context.Background(), "yard-a", "new", store.Expect{}, "ada")
			must(t, err)
		}, issueA, store.SkipStale, "has left the stay the question was asked in"},
		{"the hook removed", nil, func(t *testing.T, y *issueYard) {
			must(t, y.api.DeleteHook(context.Background(), "linear", "jo"))
		}, issueA, store.SkipStale, "hook linear was removed"},
		{"no comment call", func(t *testing.T, y *issueYard) { y.declareGitHubPack(t, y.home) }, nil,
			issueGH, store.SkipFailed, "source github declares no comment call"},
		{"a comment call that takes no key", func(t *testing.T, y *issueYard) { newAcmeService(t, acmeUpdates).declareAcme(false)(t, y) },
			func(t *testing.T, y *issueYard) { grantAcme(t, y) },
			acmeIssue, store.SkipFailed, "the comment call of source acme does not take issue, body and key"},
		{"a read grant is not a comment grant", func(t *testing.T, y *issueYard) { newAcmeService(t, acmeUpdates).declareAcmeKind(true, "read")(t, y) },
			func(t *testing.T, y *issueYard) {
				_, err := y.api.GrantSource(context.Background(), "acme", store.GrantRead, store.Grantee{Crew: "yardmaster"}, "", "jo")
				must(t, err)
			}, acmeIssue, store.SkipNoGrant, "yardr source grant acme comment --crew yardmaster"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			var declare []func(t *testing.T, y *issueYard)
			if c.declare != nil {
				declare = append(declare, c.declare)
			}
			y := newCommentYard(t, declare...)
			y.bead(t, "yard-a", c.issue)
			y.to(t, "yard-a", "new")
			y.ask(t, "yard-a")
			if len(y.comments(t)) != 1 {
				t.Fatalf("comments %+v, want one", y.comments(t))
			}
			if c.after != nil {
				c.after(t, y)
			}
			y.pass(t)
			evs := y.eventsOf(t, "yard-a", "thread_comment_skipped")
			if len(evs) != 1 || evs[0].Actor != "hook:"+evs[0].Data["hook"].(string) || evs[0].Data["reason"] != c.reason ||
				!strings.Contains(evs[0].Data["detail"].(string), c.detail) {
				t.Fatalf("thread_comment_skipped %+v, want %s: %s", evs, c.reason, c.detail)
			}
			if left := y.comments(t); len(left) != 0 {
				t.Fatalf("comments left to post: %+v", left)
			}
			if y.creates.Load() != 0 || len(y.lin.LinearComments("YRD-1")) != 0 {
				t.Fatal("a comment was sent that was not to be")
			}
			if got := y.eventsOf(t, "yard-a", "thread_comment"); len(got) != 0 {
				t.Fatalf("thread_comment %+v", got)
			}
		})
	}
}
