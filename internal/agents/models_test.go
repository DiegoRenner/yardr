package agents

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"yardr.dev/yardr/internal/store"
)

// Each kind's models word, as its file says it, read over what its installed
// tool printed or its files held, trimmed from the real output: the list the
// form offers.
func TestModelsWords(t *testing.T) {
	t.Parallel()
	for kind, c := range map[string]struct {
		text string
		want []string
	}{
		"claude": {`  --mcp-config <configs...>             Load MCP servers
  --model <model>                       Model for the current session. Provide
                                        an alias for the latest model (e.g.
                                        'fable', 'opus', or 'sonnet') or a
                                        model's full name (e.g. 'claude-x').
  --name <name>                         Set a display name ('n')
`, []string{"fable", "opus", "sonnet", "claude-x"}},
		"agy":      {"Fetching available models...\ngemini-4-neon-high\tGemini 4 Neon (High)\ngemini-4-neon-xhigh\tGemini 4 Neon (XHigh)\ngemini-4-neon-high\tGemini 4 Neon (High)\n", []string{"gemini-4-neon-high", "gemini-4-neon-xhigh"}},
		"grok":     {"You are not authenticated.\n\nDefault model: grok-4.7\n\nAvailable models:\n  * grok-4.7 (default)\n    grok-4.7-mini\n", []string{"grok-4.7", "grok-4.7-mini"}},
		"opencode": {"opencode/big-pickle\nopencode/hy3-free\n\nsome banner text\n", []string{"opencode/big-pickle", "opencode/hy3-free"}},
		"pi": {`provider        model                       context  max-out  thinking  images
anthropic       claude-fable-5              1M       128K     yes       yes
anthropic       claude-haiku-4-5            200K     64K      yes       yes
`, []string{"anthropic/claude-fable-5", "anthropic/claude-haiku-4-5"}},
		"kiro": {`{"default_model":"auto","models":[
{"model_id":"auto","model_name":"auto","description":"Models chosen by task","context_window_tokens":1000000},
{"model_id":"claude-opus-5.5","model_name":"Claude Opus 5.5"},
{"model_id":"claude-opus-5.5","model_name":"Claude Opus 5.5"},
{"model_id":"","model_name":"no id"}]}`, []string{"auto", "claude-opus-5.5"}},
		"muse": {`{"schema_version":2,"provider_id":"meta","profile_id":"tbh","source":"provider_catalog","rows":[
{"model_id":"muse-wonder-1.0","visibility":"visible","is_default":true},
{"model_id":"muse-wonder-1.0-contributor","visibility":"hidden"},
{"model_id":"muse-spark-1.3","visibility":"visible"},
{"model_id":"muse-image-1.0","visibility":"hidden"},
{"model_id":"","visibility":"visible"}]}`, []string{"muse-wonder-1.0", "muse-spark-1.3"}},
		"codex": {"model = \"gpt-6.1-codex\"\nmodel_reasoning_effort = \"high\"\n\n[profiles.fast]\n  model = \"gpt-6.1-mini\"\n", []string{"gpt-6.1-codex", "gpt-6.1-mini"}},
		"kimi":  {"default_model = \"kimi-code/k3\"\n\n[models.\"kimi-code/k3\"]\nprovider = \"kimi\"\n\n[models.\"kimi-code/k3-turbo\"]\n\n[thinking]\nenabled = true\n", []string{"kimi-code/k3", "kimi-code/k3-turbo"}},
	} {
		h, _ := Lookup(kind)
		if h.Models == nil {
			t.Errorf("%s: no models word", kind)
			continue
		}
		if got, err := pickModels(h.Models, c.text); err != nil || !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, %v; want %v", kind, got, err, c.want)
		}
	}
	// What lists nothing names none: a tool's status line alone, a body
	// that is not the list.
	for kind, text := range map[string]string{"agy": "Fetching available models...\n", "kiro": "not json", "muse": "not json", "pi": "provider  model  context\n"} {
		h, _ := Lookup(kind)
		if got, err := pickModels(h.Models, text); err != nil || len(got) != 0 {
			t.Errorf("%s of %q: %v, %v; want none", kind, text, got, err)
		}
	}
	copilot, _ := Lookup("copilot")
	if got, err := Models(copilot, context.Background()); err != nil || !slices.Equal(got, []string{"auto", "fusion"}) {
		t.Errorf("copilot: %v, %v", got, err)
	}
}

// One rule for errors, the same for every kind: a command that fails with
// nothing printed fails the list, one that prints something is read; a single
// file that cannot be read fails it, a glob skips such a file and fails when
// it matches none; and nothing picked is an empty list with no error.
func TestModelsErrors(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.json"), []byte(`"id": "one"`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "b.json"), 0o700); err != nil { // read as a file, it fails
		t.Fatal(err)
	}
	pick := `"id": "([^"]+)"`
	ctx := context.Background()
	for name, c := range map[string]struct {
		models  store.ModelList
		want    []string
		wantErr string
	}{
		"a failing command, nothing printed": {store.ModelList{Run: []string{"sh", "-c", "exit 3"}, Pick: pick}, nil, "exit status 3"},
		"a failing command that printed":     {store.ModelList{Run: []string{"sh", "-c", `echo '"id": "two"'; exit 3`}, Pick: pick}, []string{"two"}, ""},
		"a single file unread":               {store.ModelList{File: filepath.Join(dir, "none.toml"), Pick: pick}, nil, "no such file"},
		"a glob past a file unread":          {store.ModelList{File: filepath.Join(dir, "*.json"), Pick: pick}, []string{"one"}, ""},
		"a glob that matches nothing":        {store.ModelList{File: filepath.Join(dir, "*.toml"), Pick: pick}, nil, "no file matches " + filepath.Join(dir, "*.toml")},
		"nothing picked":                     {store.ModelList{Run: []string{"echo", "banner"}, Pick: pick}, nil, ""},
	} {
		m := c.models
		got, err := Models(store.Harness{HarnessWords: store.HarnessWords{Models: &m}}, ctx)
		switch {
		case c.wantErr == "" && err != nil, c.wantErr != "" && (err == nil || !strings.Contains(err.Error(), c.wantErr)):
			t.Errorf("%s: err %v, want %q", name, err, c.wantErr)
		case !slices.Equal(got, c.want):
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
	if got, err := Models(store.Harness{}, ctx); got != nil || err != nil {
		t.Errorf("a kind with no models word: %v, %v; want none", got, err)
	}
}

func TestPresetsAreHerdrKinds(t *testing.T) {
	for _, p := range Harnesses {
		if !slices.Contains(HerdrKinds, p.Kind) {
			t.Errorf("preset %s is not a kind herdr can start", p.Kind)
		}
	}
}

func TestUnattendedArgs(t *testing.T) {
	for kind, want := range map[string][]string{
		"claude": {"--permission-mode", "auto"},
		"codex":  {"--dangerously-bypass-approvals-and-sandbox"},
		"kimi":   {"--yolo"},
		"kiro":   {"--trust-tools=*"},
		"muse":   {"--yolo"},
		"pi":     nil,
	} {
		if got := UnattendedArgs(kind); !slices.Equal(got, want) {
			t.Errorf("%s: %v, want %v", kind, got, want)
		}
	}
	// Every kind is offered once, presets first.
	kinds := Kinds()
	if len(kinds) != len(HerdrKinds) || kinds[0] != "claude" || !IsKind("gemini") || IsKind("nope") {
		t.Fatalf("kinds = %v", kinds)
	}
	for _, p := range Harnesses {
		if !IsKind(p.Kind) {
			t.Errorf("preset %s is not a herdr kind", p.Kind)
		}
	}
}

// A preset is found by its label in either spelling, and a kind that
// offers none of that name (or none at all) says so: what a yard's
// permissions_preset is held to.
func TestPreset(t *testing.T) {
	for _, c := range []struct {
		kind, label string
		args        []string
	}{
		{"claude", "bypass", []string{"--dangerously-skip-permissions"}},
		{"claude", "Accept Edits", []string{"--permission-mode", "acceptEdits"}},
		{"claude", "accept-edits", []string{"--permission-mode", "acceptEdits"}},
		{"codex", "bypass", []string{"--dangerously-bypass-approvals-and-sandbox"}},
	} {
		perm, ok := Preset(c.kind, c.label)
		if !ok || !slices.Equal(perm.Args, c.args) {
			t.Errorf("Preset(%s, %q) = %+v, %v; want %v", c.kind, c.label, perm, ok, c.args)
		}
	}
	for _, kindLabel := range [][2]string{{"claude", "yolo"}, {"kimi", "bypass"}, {"pi", "bypass"}, {"nope", "bypass"}} {
		if _, ok := Preset(kindLabel[0], kindLabel[1]); ok {
			t.Errorf("Preset(%s, %q) found, want none", kindLabel[0], kindLabel[1])
		}
	}
	if got := PresetLabels("claude"); !slices.Equal(got, []string{"auto", "accept edits", "bypass", "read only"}) {
		t.Errorf("PresetLabels(claude) = %v", got)
	}
	if got := PresetLabels("pi"); len(got) != 0 {
		t.Errorf("PresetLabels(pi) = %v, want none", got)
	}
}

// The one-shot form of a kind ends in the prompt; a kind with none known
// has none, and the forms are not changed by a call.
func TestOneShotArgs(t *testing.T) {
	for kind, want := range map[string][]string{
		"claude": {"-p", "say ok"},
		"codex":  {"exec", "--skip-git-repo-check", "say ok"},
		"cursor": nil,
	} {
		if got := OneShotArgs(kind, "say ok"); !slices.Equal(got, want) {
			t.Errorf("%s: %v, want %v", kind, got, want)
		}
	}
	claude, _ := Lookup("claude")
	if OneShotArgs("claude", "again"); len(claude.Flags.OneShot) != 1 {
		t.Errorf("the form of claude was changed: %v", claude.Flags.OneShot)
	}
}
