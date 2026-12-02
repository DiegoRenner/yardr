package rpc

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"yardr.dev/yardr/internal/store"
)

// A provider is turned off, on and removed by one card each, which the yard
// files on the providers journal and the operator approves: off pauses every
// group of the kind and remembers each limit, on gives each back (1 to a
// group paused by hand), and remove, once the kind is off, deletes the
// operator's key file and runs the harness's own logout. Each step that has
// nothing to do, or may not be taken now, files nothing and says why in one
// line.
func TestProviderStepOffOnRemove(t *testing.T) {
	// The harness's logout is the codex first on PATH: a stand-in that
	// says it ran.
	bin := t.TempDir()
	ran := filepath.Join(t.TempDir(), "ran")
	if err := os.WriteFile(filepath.Join(bin, "codex"), []byte("#!/bin/sh\necho \"$@\" > "+ran+"\necho Successfully logged out\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	ctx := context.Background()
	st, _, _ := userYard(t)
	card := func(step string) store.ResolvedAsk {
		t.Helper()
		filed, err := providerStep(ctx, st, "codex", step, "jo")
		if err != nil {
			t.Fatalf("ProviderStep %s: %v", step, err)
		}
		notes, err := st.Notes(ctx, filed.Bead)
		if err != nil {
			t.Fatal(err)
		}
		for _, a := range store.ResolveAsks(notes, time.Now()) {
			if a.Note.Seq == filed.Ask && a.Ask.Run != nil {
				return a
			}
		}
		t.Fatalf("ProviderStep %s filed no card", step)
		return store.ResolvedAsk{}
	}
	approve := func(a store.ResolvedAsk) string {
		t.Helper()
		done, err := st.ApproveAsk(ctx, a.Note.Bead, a.Note.Seq, "jo", true, nil)
		if err != nil {
			t.Fatalf("approve %s: %v", a.Ask.Run.Command(), err)
		}
		return done.Result
	}
	refused := func(step, want string) {
		t.Helper()
		if _, err := providerStep(ctx, st, "codex", step, "jo"); err == nil || err.Error() != want {
			t.Errorf("ProviderStep %s = %v, want %q", step, err, want)
		}
	}
	limits := func() map[string][2]int {
		t.Helper()
		groups, err := st.Groups(ctx)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string][2]int{}
		for _, g := range groups {
			out[g.Name] = [2]int{g.Limit, g.PausedLimit}
		}
		return out
	}

	refused("on", "No group runs Codex: make one in Build")
	refused("off", "No group runs Codex: nothing to turn off")
	if err := st.SetSetting(ctx, store.DefaultKindSetting, "codex", "jo"); err != nil {
		t.Fatal(err)
	}
	for name, limit := range map[string]int{"codex-a": 2, "codex-b": 3} {
		config := map[string]any{"kind": "codex"}
		if name == "codex-b" {
			config = map[string]any{}
		}
		if err := st.PutGroup(ctx, store.Group{Name: name, Runner: "herdr", Config: config, Limit: limit}, "jo"); err != nil {
			t.Fatal(err)
		}
	}
	refused("on", "Codex is on already")
	refused("remove", "Codex is on: turn it off first")
	if _, err := st.PutCrew(ctx, store.CrewMember{Name: "porter", Runner: "herdr", Config: map[string]any{}}, "jo"); err != nil {
		t.Fatal(err)
	}
	refused("off", "Codex is run by crew porter: move them to another harness first")
	if err := st.DeleteCrew(ctx, "porter", "", "jo"); err != nil {
		t.Fatal(err)
	}

	off := card("off")
	if off.Ask.Question != "Turn Codex off?" || off.Ask.Run.Command() != "yardr provider off codex" {
		t.Fatalf("off card = %q, %q", off.Ask.Question, off.Ask.Run.Command())
	}
	for _, want := range []string{"group codex-a: limit 2 now, 0 after.", "group codex-b: limit 3 now, 0 after."} {
		if !slices.Contains(off.Ask.Run.Does, want) {
			t.Errorf("off card says %q, want %q", off.Ask.Run.Does, want)
		}
	}
	approve(off)
	if got := limits(); got["codex-a"] != [2]int{0, 2} || got["codex-b"] != [2]int{0, 3} {
		t.Fatalf("after off the groups' limits and paused limits are %v", got)
	}
	status, err := providerStatus(ctx, st)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(status.Paused, PausedGroup{Group: "codex-a", Kind: "codex", PausedLimit: 2}) ||
		!slices.Contains(status.Paused, PausedGroup{Group: "codex-b", Kind: "codex", PausedLimit: 3}) {
		t.Errorf("ProviderStatus paused = %+v, want both codex groups with their limits remembered", status.Paused)
	}
	refused("off", "Codex is off already")

	approve(card("on"))
	if got := limits(); got["codex-a"] != [2]int{2, 0} || got["codex-b"] != [2]int{3, 0} {
		t.Fatalf("after on the groups' limits and paused limits are %v", got)
	}

	// A group paused by hand remembers nothing, so on gives it 1 and says so.
	if _, err := st.SetGroup(ctx, "codex-a", store.GroupEdit{Limit: new(int)}, "jo"); err != nil {
		t.Fatal(err)
	}
	on := card("on")
	if !slices.Contains(on.Ask.Run.Does, "group codex-a: limit 0 now, 1 after, nothing remembered.") || len(on.Ask.Run.Does) != 2 {
		t.Errorf("on card for a group paused by hand says %q", on.Ask.Run.Does)
	}
	approve(on)
	if got := limits(); got["codex-a"] != [2]int{1, 0} {
		t.Fatalf("after on the group paused by hand is %v", got)
	}

	// Remove, once Codex is off: the operator's key file goes, and Codex's
	// own logout runs; the groups stay paused.
	approve(card("off"))
	key, err := store.HarnessKeyFile(st.HomeDir(), "codex", "jo")
	if err != nil {
		t.Fatal(err)
	}
	keyDir := filepath.Dir(key)
	if err := os.MkdirAll(filepath.Dir(keyDir), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(keyDir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyDir, []byte("not a directory"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := providerStep(ctx, st, "codex", "remove", "jo"); err == nil || !strings.Contains(err.Error(), "stat harness key file") {
		t.Fatalf("ProviderStep remove through a non-directory = %v, want a key-file error", err)
	}
	if err := os.Remove(keyDir); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(keyDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(key, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := providerStep(ctx, st, "codex", "remove", "jo"); err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Fatalf("ProviderStep remove with a directory at the key path = %v, want a file-type error", err)
	}
	if err := os.Remove(key); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(key, []byte("CODEX_API_KEY=sk-test\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	remove := card("remove")
	if remove.Ask.Question != "Remove Codex's sign-in from the yard?" || remove.Ask.Run.Command() != "yardr harness logout codex" ||
		!strings.Contains(strings.Join(remove.Ask.Run.Does, "\n"), key) {
		t.Fatalf("remove card = %q, %q, %q", remove.Ask.Question, remove.Ask.Run.Command(), remove.Ask.Run.Does)
	}
	if err := os.Remove(key); err != nil {
		t.Fatal(err)
	}
	if _, err := st.ApproveAsk(ctx, remove.Note.Bead, remove.Note.Seq, "jo", true, nil); err == nil || !strings.Contains(err.Error(), "its key file or logout changed since") {
		t.Fatalf("approving remove after the key file went away = %v, want a stale-card refusal", err)
	}
	if err := os.WriteFile(key, []byte("CODEX_API_KEY=sk-test\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	result := approve(remove)
	if _, err := os.Stat(key); !os.IsNotExist(err) {
		t.Errorf("the key file is there after remove: %v", err)
	}
	if said, err := os.ReadFile(ran); err != nil || strings.TrimSpace(string(said)) != "logout" {
		t.Errorf("the stand-in logout ran with %q, %v; want logout", said, err)
	}
	if !strings.Contains(result, "deleted "+key) || !strings.Contains(result, "Successfully logged out") {
		t.Errorf("remove answered %q", result)
	}
	if got := limits(); got["codex-a"] != [2]int{0, 1} || got["codex-b"] != [2]int{0, 3} {
		t.Errorf("after remove the groups are %v, want them paused as off left them", got)
	}
}
