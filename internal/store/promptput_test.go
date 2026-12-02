package store_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/storetest"
)

func shaOf(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

// TestPutPrompt drives a save of a prompt from the operator's device through
// each kind of prompt the Line shows: an absolute file under the home, which
// the group is pointed away from; a relative one found in the home, which is
// written in place; a depot's own role file, which is refused; and a crew
// member's. Each refusal leaves the prompt as it stood, and no event carries
// the text.
func TestPutPrompt(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	api, st := storetest.NewOwnedIn(t, t.TempDir())
	home := st.HomeDir()
	real, err := filepath.EvalSymlinks(home)
	if err != nil {
		t.Fatal(err)
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	write := func(path, text string, mode os.FileMode) string {
		t.Helper()
		must(os.MkdirAll(filepath.Dir(path), 0o755))
		must(os.WriteFile(path, []byte(text), mode))
		return path
	}
	flow := map[string]string{".yardr/flows/default.flow": "a -> b\nb terminal\n"}
	must(api.PutDepot(ctx, store.Depot{Name: "web", Path: gitRepo(t, flow), Base: "main"}, "me"))
	own := map[string]string{".yardr/flows/default.flow": flow[".yardr/flows/default.flow"], ".yardr/roles/builder.md": "Own builder."}
	must(api.PutDepot(ctx, store.Depot{Name: "own", Path: gitRepo(t, own), Base: "main"}, "me"))
	builder := write(filepath.Join(home, "roles", "builder.md"), "Home builder.", 0o640)
	abs := write(filepath.Join(home, "roles", "abs.md"), "Abs prompt.", 0o644)
	keeper := write(filepath.Join(home, "roles", "keeper.md"), "Keeper prompt.", 0o644)
	must(api.PutGroup(ctx, store.Group{Name: "rel", Runner: "herdr", Limit: 1, Config: map[string]any{"kind": "claude", "prompt": "roles/builder.md"}}, "me"))
	must(api.PutGroup(ctx, store.Group{Name: "abs", Runner: "herdr", Limit: 1, Config: map[string]any{"kind": "claude", "prompt": abs}}, "me"))
	_, err = api.PutCrew(ctx, store.CrewMember{Name: "keeper", Runner: "herdr", Config: map[string]any{"kind": "claude", "prompt": keeper}}, "me")
	must(err)
	_, err = api.AddRoute(ctx, store.Route{Stage: "a", Group: "rel"}, "me")
	must(err)
	linePrompt := func(depot string) *store.LinePrompt {
		t.Helper()
		line, err := api.Line(ctx, depot)
		must(err)
		return lineStage(t, line, "default", "a").Route.Chain[0].Prompt
	}
	refused := func(what string, err error, says string) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), says) {
			t.Errorf("%s = %v, want it refused saying %q", what, err, says)
		}
	}
	groupPrompt := func(name string) any {
		t.Helper()
		g, err := api.GetGroup(ctx, name)
		must(err)
		return g.Config["prompt"]
	}

	// Refused before anything is read: there is no group "none".
	_, err = api.PutPrompt(ctx, "web", "none", "", "Text.", "", "me", false)
	refused("a save without weighed", err, "weighty")
	_, err = api.PutPrompt(ctx, "web", "abs", "keeper", "Text.", "", "me", true)
	refused("a save naming both", err, "one of the two")
	for _, text := range []string{" \n", "bad\x01text", strings.Repeat("x", store.MaxRunCrewRole+1), "a " + store.WeightMark} {
		_, err = api.PutPrompt(ctx, "web", "abs", "", text, shaOf("Abs prompt."), "me", true)
		refused("a save of text a card refuses", err, "group abs: the ")
	}

	// An absolute prompt: the group is pointed at a new digest-named file.
	_, err = api.PutPrompt(ctx, "web", "abs", "", "New abs.", shaOf("Other."), "me", true)
	refused("a stale save", err, "not the "+shaOf("Other."))
	if got := groupPrompt("abs"); got != abs {
		t.Errorf("a stale save moved the group's prompt to %v", got)
	}
	got, err := api.PutPrompt(ctx, "web", "abs", "", "New abs.", shaOf("Abs prompt."), "me", true)
	must(err)
	saved := filepath.Join(real, "roles", "abs."+shaOf("New abs.")+".md")
	if got.Path != saved || got.Text != "New abs." || got.Digest != shaOf("New abs.") || got.PriorPath != abs || got.PriorDigest != shaOf("Abs prompt.") {
		t.Errorf("the save answered %+v, want the new file %s with the prior named", got, saved)
	}
	if groupPrompt("abs") != saved {
		t.Errorf("the group's prompt is %v, want %s", groupPrompt("abs"), saved)
	}
	if b, err := os.ReadFile(abs); err != nil || string(b) != "Abs prompt." {
		t.Errorf("the prior file reads %q, %v; want it kept as it was", b, err)
	}

	// A depot's own role file is changed in its repository.
	_, err = api.PutPrompt(ctx, "own", "rel", "", "New builder.", "", "me", true)
	refused("a save over a depot's own role file", err, "a depot's own role file is changed in the repository")

	// A relative prompt found in the home is written in place.
	before := linePrompt("web")
	if before == nil || !before.Carriable || before.Digest != shaOf("Home builder.") {
		t.Fatalf("the Line reads the home's relative prompt as %+v, want it carriable with the SHA-256 of its text", before)
	}
	_, err = api.PutPrompt(ctx, "web", "rel", "", "New builder.", shaOf("Other."), "me", true)
	refused("a stale save in place", err, "not the "+shaOf("Other."))
	got, err = api.PutPrompt(ctx, "web", "rel", "", "New builder.", before.Digest, "me", true)
	must(err)
	prior := filepath.Join(real, "roles", "rel."+shaOf("Home builder.")+".md")
	if got.Path != "roles/builder.md" || got.Text != "New builder." || got.PriorPath != prior || got.PriorDigest != shaOf("Home builder.") {
		t.Errorf("the save in place answered %+v, want the prior kept at %s", got, prior)
	}
	if b, err := os.ReadFile(prior); err != nil || string(b) != "Home builder." {
		t.Errorf("the prior copy reads %q, %v", b, err)
	}
	if info, err := os.Stat(builder); err != nil || info.Mode().Perm() != 0o640 {
		t.Errorf("the home file after the save: %v, %v; want its own mode kept", info, err)
	}
	if groupPrompt("rel") != "roles/builder.md" {
		t.Errorf("the group's prompt is %v, want the relative path kept", groupPrompt("rel"))
	}
	if after := linePrompt("web"); after.Text != "New builder." || !after.Carriable || after.Digest != shaOf("New builder.") {
		t.Errorf("the Line reads %+v after the save, want the new text with its digest", after)
	}
	if p := linePrompt("own"); p.Source != store.PromptDepot || p.Text != "Own builder." {
		t.Errorf("the depot with its own role file reads %+v, want its own file", p)
	}
	again, err := api.PutPrompt(ctx, "web", "rel", "", "New builder.", before.Digest, "me", true)
	if err != nil || again.PriorPath != "" {
		t.Errorf("the same save again = %+v, %v; want nothing written and no prior", again, err)
	}
	must(os.Remove(builder))
	must(os.Symlink(abs, builder))
	_, err = api.PutPrompt(ctx, "web", "rel", "", "Through a link.", shaOf("Abs prompt."), "me", true)
	refused("a save over a symlink", err, "cannot be written in place")
	if b, _ := os.ReadFile(abs); string(b) != "Abs prompt." {
		t.Errorf("a save through a symlink wrote %q", b)
	}

	// A crew member's prompt, as a group's.
	got, err = api.PutPrompt(ctx, "", "", "keeper", "New keeper.", shaOf("Keeper prompt."), "me", true)
	must(err)
	m, err := api.GetCrew(ctx, "keeper")
	must(err)
	if want := filepath.Join(real, "roles", "keeper."+shaOf("New keeper.")+".md"); m.Config["prompt"] != want || got.Path != want || got.PriorPath != keeper {
		t.Errorf("the crew save answered %+v and set %v, want %s", got, m.Config["prompt"], want)
	}

	evs, err := api.EventsOfKind(ctx, "group_set", 50)
	must(err)
	inPlace := false
	for _, e := range evs {
		raw, _ := json.Marshal(e.Data)
		if strings.Contains(string(raw), "builder.\"") || strings.Contains(string(raw), " abs.") || strings.Contains(string(raw), " prompt.") {
			t.Errorf("an event carries prompt text: %s", raw)
		}
		inPlace = inPlace || (e.Data["prompt"] == builder && e.Data["prev_digest"] == shaOf("Home builder."))
	}
	if !inPlace {
		t.Errorf("no group_set names the save in place with its digests: %+v", evs)
	}
}
