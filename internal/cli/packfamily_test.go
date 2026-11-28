package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"yardr.dev/yardr/internal/config"
	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/storetest"
)

// yardr line and yardr connector expose their verbs from the same constructors
// as yardr pack, with the same flags, and refuse verbs outside their set.
func TestPackFamilyVerbsAndFlags(t *testing.T) {
	t.Parallel()
	root := (&app{}).rootCmd()
	find := func(path ...string) *cobra.Command {
		t.Helper()
		c, _, err := root.Find(path)
		if err != nil || c == nil || c == root {
			t.Fatalf("Find(%v) = %v, %v", path, c, err)
		}
		return c
	}
	subNames := func(c *cobra.Command) []string {
		var out []string
		for _, sub := range c.Commands() {
			out = append(out, sub.Name())
		}
		slices.Sort(out)
		return out
	}
	flagNames := func(c *cobra.Command) []string {
		var out []string
		c.Flags().VisitAll(func(f *pflag.Flag) { out = append(out, f.Name) })
		slices.Sort(out)
		return out
	}

	lineVerbs := []string{"apply", "check", "export", "install", "list", "needs", "show"}
	connVerbs := []string{"apply", "check", "install", "list", "show"}
	if got := subNames(find("line")); !slices.Equal(got, lineVerbs) {
		t.Errorf("yardr line subcommands = %v, want %v", got, lineVerbs)
	}
	if got := subNames(find("connector")); !slices.Equal(got, connVerbs) {
		t.Errorf("yardr connector subcommands = %v, want %v", got, connVerbs)
	}
	for _, family := range []struct {
		name  string
		verbs []string
	}{
		{"line", lineVerbs},
		{"connector", connVerbs},
	} {
		for _, v := range family.verbs {
			want := flagNames(find("pack", v))
			got := flagNames(find(family.name, v))
			if !slices.Equal(got, want) {
				t.Errorf("yardr %s %s flags = %v, want %v (same as yardr pack %s)", family.name, v, got, want, v)
			}
		}
	}
	for _, missing := range []string{"needs", "export"} {
		var stderr bytes.Buffer
		_, code := executeOut(&app{env: map[string]string{"YARDR_HOME": t.TempDir()}, stderr: &stderr}, "connector", missing)
		if code == 0 || !strings.Contains(stderr.String(), "unknown command") {
			t.Errorf("yardr connector %s: exit %d, stderr %q, want unknown command refusal", missing, code, stderr.String())
		}
	}
}

// yardr line check and yardr pack check print the same plan, and yardr
// connector apply and yardr pack apply print the same result in identical yards.
func TestPackFamilyMatchesPackOutput(t *testing.T) {
	t.Parallel()
	a := packApp(t)
	a.env = map[string]string{"YARDR_ACTOR": "me"}
	packCheck, err := run(t, a.rootCmd(), "pack", "check", "starter", "--depot", "web")
	if err != nil {
		t.Fatal(err)
	}
	lineCheck, err := run(t, a.rootCmd(), "line", "check", "starter", "--depot", "web")
	if err != nil {
		t.Fatal(err)
	}
	if lineCheck != packCheck {
		t.Errorf("yardr line check starter differed from yardr pack check starter:\n--- pack ---\n%s\n--- line ---\n%s", packCheck, lineCheck)
	}

	// Apply linear in two fresh yards, one with pack apply and one with connector apply.
	newYard := func() *app {
		t.Helper()
		st := storetest.New(t)
		ctx := context.Background()
		if err := st.SetSetting(ctx, store.OperatorSetting, "me", "me"); err != nil {
			t.Fatal(err)
		}
		if err := st.PutDepot(ctx, store.Depot{Name: "web", Base: "main"}, "me"); err != nil {
			t.Fatal(err)
		}
		return &app{st: st, actor: "me", env: map[string]string{"YARDR_ACTOR": "me"}, cfg: &config.Config{Home: t.TempDir()}}
	}
	a1, a2 := newYard(), newYard()
	packApply, err := run(t, a1.rootCmd(), "pack", "apply", "linear", "--yes")
	if err != nil {
		t.Fatal(err)
	}
	connApply, err := run(t, a2.rootCmd(), "connector", "apply", "linear", "--yes")
	if err != nil {
		t.Fatal(err)
	}
	norm1 := strings.ReplaceAll(packApply, a1.cfg.Home, "<HOME>")
	norm2 := strings.ReplaceAll(connApply, a2.cfg.Home, "<HOME>")
	if norm2 != norm1 {
		t.Errorf("yardr connector apply linear differed from yardr pack apply linear:\n--- pack ---\n%s\n--- connector ---\n%s", norm1, norm2)
	}
}

// yardr line list shows only lines, yardr connector list shows only connectors,
// and yardr pack list shows lines, connectors and frames alike.
func TestPackFamilyListFiltersByKind(t *testing.T) {
	t.Parallel()
	a := packApp(t)
	a.env = map[string]string{"YARDR_ACTOR": "me"}
	ctx := context.Background()
	if _, err := a.st.PutCrew(ctx, store.CrewMember{Name: "boss", Runner: "herdr", Dir: t.TempDir()}, "me"); err != nil {
		t.Fatal(err)
	}

	// Before applying any line, apply a connector and verify line list is empty
	// (printing [] under --json rather than null).
	if out, err := run(t, a.rootCmd(), "connector", "apply", "pushover", "--yes"); err != nil {
		t.Fatalf("connector apply pushover: %v\n%s", err, out)
	}
	emptyJSON, err := run(t, a.rootCmd(), "line", "list", "--json")
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(emptyJSON) != "[]" {
		t.Errorf("yardr line list --json with only a connector imported = %q, want []", emptyJSON)
	}

	// Apply a line and a frame alone beside the connector.
	if out, err := run(t, a.rootCmd(), "line", "apply", "starter", "--depot", "web", "--yes",
		"--crew", "yardmaster=boss",
		"--bind", "builders=claude", "--bind", "reviewers=claude",
		"--members", "backlog=", "--members", "decisions=me"); err != nil {
		t.Fatalf("line apply starter: %v\n%s", err, out)
	}
	if out, err := run(t, a.rootCmd(), "pack", "apply", "pageframe", "--yes"); err != nil {
		t.Fatalf("pack apply pageframe: %v\n%s", err, out)
	}

	// Text output: each list includes only its kind.
	lineOut, err := run(t, a.rootCmd(), "line", "list")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(lineOut, "line starter in depot web") || strings.Contains(lineOut, "pushover") || strings.Contains(lineOut, "pageframe") {
		t.Errorf("yardr line list:\n%s", lineOut)
	}
	connOut, err := run(t, a.rootCmd(), "connector", "list")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(connOut, "connector pushover in the yard") || strings.Contains(connOut, "starter") || strings.Contains(connOut, "pageframe") {
		t.Errorf("yardr connector list:\n%s", connOut)
	}
	packOut, err := run(t, a.rootCmd(), "pack", "list")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"line starter in depot web", "connector pushover in the yard", "frame pageframe in the yard"} {
		if !strings.Contains(packOut, want) {
			t.Errorf("yardr pack list lacks %q:\n%s", want, packOut)
		}
	}

	// JSON output carries the exact filtered records.
	namesOf := func(args ...string) []string {
		t.Helper()
		raw, err := run(t, a.rootCmd(), append(args, "--json")...)
		if err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		var recs []store.PackImport
		if err := json.Unmarshal([]byte(raw), &recs); err != nil {
			t.Fatalf("%v json %q: %v", args, raw, err)
		}
		var names []string
		for _, r := range recs {
			names = append(names, r.Pack)
		}
		slices.Sort(names)
		return names
	}
	if got := namesOf("line", "list"); !slices.Equal(got, []string{"starter"}) {
		t.Errorf("yardr line list --json = %v, want [starter]", got)
	}
	if got := namesOf("connector", "list"); !slices.Equal(got, []string{"pushover"}) {
		t.Errorf("yardr connector list --json = %v, want [pushover]", got)
	}
	if got := namesOf("pack", "list"); !slices.Equal(got, []string{"pageframe", "pushover", "starter"}) {
		t.Errorf("yardr pack list --json = %v, want [pageframe pushover starter]", got)
	}
}

// line check and connector check on a directory run on a home with no yard,
// matching pack check's noOnboarding behavior.
func TestPackFamilyCheckOnUninitializedHome(t *testing.T) {
	t.Parallel()
	bad := t.TempDir()
	if err := os.WriteFile(bad+"/pack.yaml", []byte("name: bad\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, family := range []string{"pack", "line", "connector"} {
		home := t.TempDir()
		var stderr bytes.Buffer
		_, code := executeOut(&app{env: map[string]string{"YARDR_HOME": home, "YARDR_ACTOR": "me"}, stderr: &stderr}, family, "check", bad)
		if code == 0 {
			t.Errorf("yardr %s check %s succeeded on invalid pack", family, bad)
		}
		if strings.Contains(stderr.String(), "not initialized") {
			t.Errorf("yardr %s check on an uninitialized home triggered onboarding: %s", family, stderr.String())
		}
	}
}
