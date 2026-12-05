package cli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"yardr.dev/yardr/internal/scripttest"
	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/storetest"
)

// A take shows where the bead's owner is shown: bead show's owner line and
// session list's RUNNER cell name who took it, through which connection, and
// bead show since when. A crew member subscribed to the taken kind hears of
// it in its inbox, with the bead, who took it and through what.
func TestTakeShows(t *testing.T) {
	t.Parallel()
	st := storetest.New(t)
	ctx := context.Background()
	repo := scripttest.SeedRepo(t)
	for name, text := range map[string]string{
		".yardr/flows/default.flow":    "work -> review on done\nreview -> done\ndone terminal\n",
		".yardr/flows/default/work.md": "Work it.\n\n## Ask\nkind: moves\nquestion: Where should this bead go next?\ncontext:\n- Push its branch, then answer here.\n",
	} {
		if err := os.MkdirAll(filepath.Join(repo, filepath.Dir(name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(repo, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	scripttest.Git(t, repo, "add", "-A")
	scripttest.Git(t, repo, "commit", "-q", "-m", "the flow")
	scripttest.Git(t, repo, "remote", "add", "origin", "https://forge.example/acme/web.git")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(st.PutDepot(ctx, store.Depot{Name: "web", Path: repo, Base: "main"}, "jo"))
	must(st.SetSetting(ctx, store.OperatorSetting, "jo", "jo"))
	_, err := st.AddUser(ctx, "ada", "jo")
	must(err)
	_, err = st.PutCrew(ctx, store.CrewMember{Name: "yardmaster", Runner: "herdr"}, "jo")
	must(err)
	must(st.AddSubscription(ctx, "yardmaster", store.Subscription{Source: store.SourceYardr, Scope: store.ScopeAll, Where: map[string]string{"kind": "taken"}}, "yardmaster"))
	must(st.PutGroup(ctx, store.Group{Name: "byhand", Runner: "manual", Members: []string{"ada"}}, "jo"))
	_, err = st.AddRoute(ctx, store.Route{Stage: "work", Group: "byhand"}, "jo")
	must(err)
	b, err := st.CreateBead(ctx, store.NewBead{Title: "Fix the footer link", Depot: "web", Stage: "work"}, "jo")
	must(err)
	sess, err := st.Claim(ctx, b.ID, "byhand", "work", "yard")
	must(err)
	must(st.MarkRunning(ctx, sess.ID, map[string]any{"manual": true}))
	a := &app{st: st, actor: "jo"}

	// Before the take the owner line is as it was.
	out, err := run(t, a.beadCmd(), "show", b.ID)
	must(err)
	if want := "  owned by byhand (session " + sess.ID + ")\n"; !strings.Contains(out, want) {
		t.Fatalf("bead show before the take:\n%s\nwant %q", out, want)
	}

	taken, err := st.TakeBead(store.WithConnection(ctx, "laptop"), b.ID, "ada")
	must(err)
	out, err = run(t, a.beadCmd(), "show", b.ID)
	must(err)
	if want := "  owned by byhand (session " + sess.ID + "), taken by ada via laptop since " + taken.At.Local().Format("01-02 15:04") + "\n"; !strings.Contains(out, want) {
		t.Errorf("bead show after the take:\n%s\nwant %q", out, want)
	}
	out, err = run(t, a.sessionCmd(), "list")
	must(err)
	if !strings.Contains(out, " manual taken by ada via laptop ") {
		t.Errorf("session list after the take:\n%s", out)
	}

	out, err = run(t, a.inboxCmd(), "--crew", "yardmaster")
	must(err)
	var line string
	for _, l := range strings.Split(out, "\n") {
		if strings.Contains(l, " taken (") {
			line = l
		}
	}
	if !strings.Contains(line, b.ID+" taken (") || !strings.Contains(line, " by ada ") || !strings.Contains(line, "via=laptop") || !strings.Contains(line, "session="+sess.ID) {
		t.Errorf("the yardmaster's inbox line of the take = %q, in:\n%s", line, out)
	}

	// A release ends the take with its session: the owner line has none.
	_, err = st.Release(ctx, b.ID, "ada went away", store.Expect{}, "jo")
	must(err)
	_, err = st.Claim(ctx, b.ID, "byhand", "work", "yard")
	must(err)
	out, err = run(t, a.beadCmd(), "show", b.ID)
	must(err)
	if strings.Contains(out, "taken by") {
		t.Errorf("bead show after a release:\n%s", out)
	}
}
