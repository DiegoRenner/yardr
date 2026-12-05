package mcp_test

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"yardr.dev/yardr/internal/mcp"
	"yardr.dev/yardr/internal/scripttest"
	"yardr.dev/yardr/internal/store"
)

// otherAskYard shows one more open question to ada on every piece than the
// yard holds: one the take did not find, which the answer's closing words
// must not name.
type otherAskYard struct{ mcp.Yard }

const otherAsk = 999

func (y otherAskYard) Bead(ctx context.Context, id string, viewer ...string) (*store.BeadView, error) {
	v, err := y.Yard.Bead(ctx, id, viewer...)
	if err == nil {
		v.Asks = append(v.Asks, store.BeadAsk{Ask: otherAsk, To: "ada", State: "open", Question: "Which footer?"})
	}
	return v, err
}

// takeFlowFiles are a flow whose stage work, worked by hand, offers its moves.
var takeFlowFiles = map[string]string{
	".yardr/flows/default.flow":    "work -> review on done | backlog\nbacklog -> work\nreview -> done\ndone terminal\n",
	".yardr/flows/default/work.md": "Work it on your own machine.\n\n## Ask\nkind: moves\nquestion: Where should this bead go next?\ncontext:\n- Take it with your agent, push its branch, then answer here.\n",
}

func writeFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, text := range files {
		if err := os.MkdirAll(filepath.Join(dir, filepath.Dir(name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// takeYard is newYard with a git depot web and a dir depot notes on the flow
// of takeFlowFiles, whose stage work ada and bob work by hand.
func takeYard(t *testing.T) (*yard, string) {
	t.Helper()
	y := newYard(t)
	repo := scripttest.SeedRepo(t)
	writeFiles(t, repo, takeFlowFiles)
	scripttest.Git(t, repo, "add", "-A")
	scripttest.Git(t, repo, "commit", "-q", "-m", "the flow")
	scripttest.Git(t, repo, "remote", "add", "origin", "git@forge.example:acme/web.git")
	out, err := exec.Command("git", "-C", repo, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}
	notes := t.TempDir()
	writeFiles(t, notes, takeFlowFiles)
	for _, d := range []store.Depot{{Name: "web", Path: repo, Base: "main"}, {Name: "notes", Path: notes, Kind: store.DepotDir}} {
		if err := y.st.PutDepot(y.ctx, d, "ada"); err != nil {
			t.Fatal(err)
		}
	}
	if err := y.st.PutGroup(y.ctx, store.Group{Name: "byhand", Runner: "manual", Members: []string{"ada", "bob"}}, "ada"); err != nil {
		t.Fatal(err)
	}
	if _, err := y.st.AddRoute(y.ctx, store.Route{Stage: "work", Group: "byhand"}, "ada"); err != nil {
		t.Fatal(err)
	}
	return y, strings.TrimSpace(string(out))
}

// takeable files a piece in depot's stage work and has the group's session run,
// as the daemon's claim and the manual runner's start do.
func (y *yard) takeable(t *testing.T, depot string) string {
	t.Helper()
	b, err := y.st.CreateBead(y.ctx, store.NewBead{Title: "Fix the footer link", Depot: depot, Stage: "work"}, "ada")
	if err != nil {
		t.Fatal(err)
	}
	y.run(t, b.ID)
	return b.ID
}

func (y *yard) run(t *testing.T, id string) {
	t.Helper()
	sess, err := y.st.Claim(y.ctx, id, "byhand", "work", "yard")
	if err != nil {
		t.Fatal(err)
	}
	if err := y.st.MarkRunning(y.ctx, sess.ID, map[string]any{"manual": true}); err != nil {
		t.Fatal(err)
	}
}

// moveCard is the open card of moves to on the piece.
func (y *yard) moveCard(t *testing.T, id, to string) uint64 {
	t.Helper()
	notes, err := y.st.Notes(y.ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	var seq uint64
	for _, r := range store.ResolveAsks(notes, time.Now()) {
		if r.State == store.AskOpen && r.Ask.Moves && r.Ask.To == to {
			seq = r.Note.Seq
		}
	}
	if seq == 0 {
		t.Fatalf("%s has no card of moves on %s", to, id)
	}
	return seq
}

// takenAt is when the live session of the piece was taken, as the words say
// it: the day, and the time.
func (y *yard) takenAt(t *testing.T, id string) (day, at string) {
	t.Helper()
	ss, err := y.st.ListSessions(y.ctx, store.SessionFilter{Bead: id})
	if err != nil || len(ss) != 1 {
		t.Fatalf("live sessions of %s = %+v, %v", id, ss, err)
	}
	_, _, when, ok := ss[0].TakenBy()
	if !ok {
		t.Fatalf("the session of %s carries no take", id)
	}
	return when.Local().Format("01-02"), when.Local().Format("15:04")
}

// pieceText is the piece as what_is_happening shows it to user: the part of
// the take's answer that is that tool's.
func pieceText(t *testing.T, y mcp.Yard, user, id string) string {
	t.Helper()
	res, err := (&mcp.Service{Yard: y, User: user}).WhatIsHappening(context.Background(), id, "", false)
	if err != nil {
		t.Fatal(err)
	}
	return res.Text
}

// The answer of take_this_work: that the person has it, the piece in full,
// the checkout words, and the card the take found to answer when it is done.
// The checkout words are pinned character for character: a first take starts
// the branch from the base, and a repeat and a later take by someone else try
// the clone's branch, then the remote's, then the base. A piece in a dir
// depot has no git in its answer.
func TestTakeThisWork(t *testing.T) {
	t.Parallel()
	y, base := takeYard(t)
	other := otherAskYard{y.st}
	id := y.takeable(t, "web")
	card := y.moveCard(t, id, "ada")
	ada := &mcp.Service{Yard: other, User: "ada", Connection: "laptop"}
	res, err := ada.TakeThisWork(y.ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	piece := pieceText(t, other, "ada", id)
	if !strings.Contains(piece, fmt.Sprintf("questions %d and %d wait for you", card, otherAsk)) {
		t.Fatalf("the piece does not list both of ada's questions:\n%s", piece)
	}
	closing := fmt.Sprintf("When it is pushed, show the person question %d with its choices, say which one you would pick (done), and answer it with what they pick, and nothing else.", card)
	tail := fmt.Sprintf("Commit on yard/%[1]s and push it:\n"+
		"  git push <remote name> yard/%[1]s\n"+
		"If git cannot find the base commit after the fetch, the yard's base is not on the remote yet: tell the person, who can write to the yardmaster.\n", id)
	first := fmt.Sprintf("You have taken \"Fix the footer link\" (%[1]s). It was waiting for you in work.\n\n", id) + piece + "\n\n" +
		"Work in your own clone of forge.example/acme/web, the remote of it that reads as that repository (usually origin), and then:\n" +
		"  git fetch <remote name>\n" +
		fmt.Sprintf("  git worktree add -b yard/%s <dir> %s\n", id, base) +
		tail + closing
	if res.Text != first {
		t.Errorf("the first take reads\n%s\nwant\n%s", res.Text, first)
	}
	want := map[string]any{"work": id, "title": "Fix the footer link", "question": card, "earlier": false, "repeat": false,
		"branch": "yard/" + id, "base": base, "remote": "forge.example/acme/web"}
	if fmt.Sprint(res.Structured) != fmt.Sprint(want) {
		t.Errorf("the first take's structured part = %v, want %v", res.Structured, want)
	}

	// The same person again, from another connection: when and through what
	// they took it, and the branch tried first.
	again, err := (&mcp.Service{Yard: other, User: "ada", Connection: "phone"}).TakeThisWork(y.ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	day, at := y.takenAt(t, id)
	carry := fmt.Sprintf("Carry on from its branch in your own clone of forge.example/acme/web, the remote of it that reads as that repository (usually origin):\n"+
		"  git fetch <remote name>\n"+
		"If your clone has the branch yard/%[1]s:\n"+
		"  git worktree add <dir> yard/%[1]s\n"+
		"Else, if the remote has it:\n"+
		"  git worktree add -b yard/%[1]s <dir> <remote name>/yard/%[1]s\n"+
		"Else nothing was pushed: start it from the base:\n"+
		"  git worktree add -b yard/%[1]s <dir> %[2]s\n", id, base)
	repeat := fmt.Sprintf("You took this before, on %s at %s through laptop. Its branch is yard/%s.\n\n", day, at, id) + piece + "\n\n" + carry + tail + closing
	if again.Text != repeat {
		t.Errorf("the repeat reads\n%s\nwant\n%s", again.Text, repeat)
	}
	if again.Structured["question"] != card || again.Structured["earlier"] != true || again.Structured["repeat"] != true {
		t.Errorf("the repeat's structured part = %v", again.Structured)
	}

	// Given back, and taken by bob: worked before, by nobody named, and the
	// branch tried first.
	if _, err := y.st.Release(y.ctx, id, "ada is away", store.Expect{}, "ada"); err != nil {
		t.Fatal(err)
	}
	y.run(t, id)
	bobs := y.moveCard(t, id, "bob")
	later, err := (&mcp.Service{Yard: y.st, User: "bob"}).TakeThisWork(y.ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	laterWant := fmt.Sprintf("You have taken \"Fix the footer link\" (%[1]s). It was waiting for you in work.\n\n", id) + pieceText(t, y.st, "bob", id) + "\n\n" +
		fmt.Sprintf("This piece was worked before, and work on it may be pushed on its branch yard/%s.\n", id) + carry + tail +
		fmt.Sprintf("When it is pushed, show the person question %d with its choices, say which one you would pick (done), and answer it with what they pick, and nothing else.", bobs)
	if later.Text != laterWant {
		t.Errorf("the later take reads\n%s\nwant\n%s", later.Text, laterWant)
	}
	if later.Structured["question"] != bobs || later.Structured["earlier"] != true || later.Structured["repeat"] != false {
		t.Errorf("the later take's structured part = %v", later.Structured)
	}

	// A piece in a dir depot: done where the person does it.
	id = y.takeable(t, "notes")
	card = y.moveCard(t, id, "ada")
	res, err = (&mcp.Service{Yard: y.st, User: "ada"}).TakeThisWork(y.ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	dir := fmt.Sprintf("You have taken \"Fix the footer link\" (%s). It was waiting for you in work.\n\n", id) + pieceText(t, y.st, "ada", id) + "\n\n" +
		fmt.Sprintf("Do the work. When it is done, show the person question %d with its choices, say which one you would pick (done), and answer it with what they pick, and nothing else.", card)
	if res.Text != dir {
		t.Errorf("the take in a dir depot reads\n%s\nwant\n%s", res.Text, dir)
	}
	if _, ok := res.Structured["branch"]; ok || res.Structured["question"] != card {
		t.Errorf("the dir depot's structured part = %v", res.Structured)
	}

	// A refusal is the yard's sentence as it stands.
	if _, err := (&mcp.Service{Yard: y.st, User: "bob"}).TakeThisWork(y.ctx, id); err == nil || !strings.Contains(err.Error(), "ada has taken this piece of work already, since ") {
		t.Errorf("bob's take of ada's piece: %v", err)
	}
}
