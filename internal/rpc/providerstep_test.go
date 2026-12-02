package rpc

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"yardr.dev/yardr/internal/store"
)

// A provider is turned off and on, and its sign-in removed, from the
// operator's device at once, with no card: off pauses every group of the kind
// and remembers each limit, on gives each back (1 to a group paused by hand),
// and remove, once the kind is off and its client says weighed, deletes the
// operator's key file and runs the harness's own logout. Each step that has
// nothing to do, or may not be taken now, does nothing and says why in one
// line; what each write records is the operator's, marked with the device.
func TestProviderStepOffOnRemove(t *testing.T) {
	// The harness's logout is the codex first on PATH: a stand-in that
	// says it ran.
	bin := t.TempDir()
	ran := filepath.Join(t.TempDir(), "ran")
	if err := os.WriteFile(filepath.Join(bin, "codex"), []byte("#!/bin/sh\necho \"$@\" > "+ran+"\necho Successfully logged out\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	const phone = "127.0.0.1:40000"
	ctx := context.Background()
	y := newWriteYard(t)
	st := y.st
	call := func(step string, weighed bool) (done, refused string) {
		t.Helper()
		body := `{"kind":"codex","step":"` + step + `","weighed":` + strconv.FormatBool(weighed) + `}`
		raw, refused := answer(t, y.post(phone, y.jo, "ProviderStep", strings.NewReader(body), ""))
		if refused != "" {
			return "", refused
		}
		var got providerStepResult
		if err := json.Unmarshal(raw, &got); err != nil || got.Bead != "" || got.Ask != 0 {
			t.Fatalf("ProviderStep %s is answered %s (%v), want what it did and no card", step, raw, err)
		}
		return got.Done, ""
	}
	refuses := func(step string, weighed bool, want string) {
		t.Helper()
		if done, refused := call(step, weighed); refused != want || done != "" {
			t.Errorf("ProviderStep %s = %q, refused %q, want it refused %q", step, done, refused, want)
		}
	}
	did := func(step, want string) {
		t.Helper()
		if done, refused := call(step, true); refused != "" || done != want {
			t.Errorf("ProviderStep %s = %q, refused %q, want %q", step, done, refused, want)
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

	refuses("on", true, "No group runs Codex: make one in Build")
	refuses("off", true, "No group runs Codex: nothing to turn off")
	// A kind the yard has not is refused alike with weighed and without it.
	for _, c := range []struct{ step, weighed string }{{"off", "false"}, {"remove", "false"}, {"remove", "true"}} {
		body := `{"kind":"nosuch","step":"` + c.step + `","weighed":` + c.weighed + `}`
		if _, refused := answer(t, y.post(phone, y.jo, "ProviderStep", strings.NewReader(body), "")); refused != `unknown harness kind "nosuch"` {
			t.Errorf("ProviderStep %s of an unknown kind (weighed %s) is refused %q", c.step, c.weighed, refused)
		}
	}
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
	refuses("on", true, "Codex is on already")
	refuses("remove", true, "Codex is on: turn it off first")
	if _, err := st.PutCrew(ctx, store.CrewMember{Name: "porter", Runner: "herdr", Config: map[string]any{}}, "jo"); err != nil {
		t.Fatal(err)
	}
	refuses("off", true, "Codex is run by crew porter: move them to another harness first")
	if err := st.DeleteCrew(ctx, "porter", "", "jo"); err != nil {
		t.Fatal(err)
	}

	// Off pauses both at once, naming each group's limit before and after,
	// and each write is the operator's, from the device.
	before := len(y.events(t, "group_set"))
	did("off", "group codex-a: limit 2 -> 0\ngroup codex-b: limit 3 -> 0")
	if got := limits(); got["codex-a"] != [2]int{0, 2} || got["codex-b"] != [2]int{0, 3} {
		t.Fatalf("after off the groups' limits and paused limits are %v", got)
	}
	written := y.events(t, "group_set")[before:]
	if len(written) != 2 || written[0].Actor != "jo" || store.Via(written[0]) != "phone" || written[1].Actor != "jo" || store.Via(written[1]) != "phone" {
		t.Errorf("off recorded %+v, want two group_set by jo via phone", written)
	}
	status, err := providerStatus(ctx, st)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(status.Paused, PausedGroup{Group: "codex-a", Kind: "codex", PausedLimit: 2}) ||
		!slices.Contains(status.Paused, PausedGroup{Group: "codex-b", Kind: "codex", PausedLimit: 3}) {
		t.Errorf("ProviderStatus paused = %+v, want both codex groups with their limits remembered", status.Paused)
	}
	refuses("off", true, "Codex is off already")

	// On is the undo: each group has its limit back.
	did("on", "group codex-a: limit 0 -> 2\ngroup codex-b: limit 0 -> 3")
	if got := limits(); got["codex-a"] != [2]int{2, 0} || got["codex-b"] != [2]int{3, 0} {
		t.Fatalf("after on the groups' limits and paused limits are %v", got)
	}

	// A group paused by hand remembers nothing, so on gives it 1.
	if _, err := st.SetGroup(ctx, "codex-a", store.GroupEdit{Limit: new(int)}, "jo"); err != nil {
		t.Fatal(err)
	}
	did("on", "group codex-a: limit 0 -> 1")
	if got := limits(); got["codex-a"] != [2]int{1, 0} {
		t.Fatalf("after on the group paused by hand is %v", got)
	}

	// Remove, once Codex is off: the operator's key file goes, and Codex's
	// own logout runs; the groups stay paused.
	did("off", "group codex-a: limit 1 -> 0\ngroup codex-b: limit 3 -> 0")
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
	if _, refused := call("remove", true); !strings.Contains(refused, "stat harness key file") {
		t.Fatalf("ProviderStep remove through a non-directory is refused %q, want a key-file error", refused)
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
	if _, refused := call("remove", true); !strings.Contains(refused, "not a regular file") {
		t.Fatalf("ProviderStep remove with a directory at the key path is refused %q, want a file-type error", refused)
	}
	if err := os.Remove(key); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(key, []byte("CODEX_API_KEY=sk-test\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// It cannot be undone, so it is refused without weighed, naming what it
	// weighs, and the key file stays and no logout runs.
	refuses("remove", false, `removing Codex's sign-in is weighty (outside): a client sends "weighed": true once its person has passed its gate`)
	if _, err := os.Stat(key); err != nil {
		t.Errorf("the key file is gone after a remove without weighed: %v", err)
	}
	if _, err := os.Stat(ran); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the logout ran for a remove without weighed: %v", err)
	}
	done, refused := call("remove", true)
	if refused != "" {
		t.Fatalf("ProviderStep remove is refused %q", refused)
	}
	if _, err := os.Stat(key); !os.IsNotExist(err) {
		t.Errorf("the key file is there after remove: %v", err)
	}
	if said, err := os.ReadFile(ran); err != nil || strings.TrimSpace(string(said)) != "logout" {
		t.Errorf("the stand-in logout ran with %q, %v; want logout", said, err)
	}
	if !strings.Contains(done, "deleted "+key) || !strings.Contains(done, "Successfully logged out") {
		t.Errorf("remove answered %q", done)
	}
	if got := limits(); got["codex-a"] != [2]int{0, 1} || got["codex-b"] != [2]int{0, 3} {
		t.Errorf("after remove the groups are %v, want them paused as off left them", got)
	}

	// None of the three filed a card: the providers journal is not even made.
	if _, err := st.GetBead(ctx, "yard-providers"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("the providers journal after off, on and remove = %v, want none", err)
	}
	// A teammate's device is told there is no such method, whatever it asks.
	none, _ := json.Marshal(noSuchMethod("ProviderStep"))
	if got := strings.TrimSpace(y.post(phone, y.sam, "ProviderStep", unread{t}, "").Body.String()); got != string(none) {
		t.Errorf("ProviderStep from a teammate's device is answered %s, want %s", got, none)
	}
}
