package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/storetest"
)

// A yard set up before a yard had a default pack, whose yardmaster the
// operator called chief, has its role in <home>/roles/chief.md, and its
// crew member's prompt is that path. Init again leaves all of it as it is: the role is
// not refreshed, though never edited, no yardmaster.md is written beside it
// and nothing of a pack is installed. The crew member keeps its name and
// its prompt.
func TestInitKeepsAYardmasterOfAnotherName(t *testing.T) {
	t.Parallel()
	home := newHomeDir(t)
	st := storetest.New(t)
	ctx := context.Background()
	a := &app{st: st, actor: "me", env: testEnv(t, home)}
	// The yard as the build before made it and the store's upgrade left it.
	dir := filepath.Join(home, "roles")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	old := []byte("# Chief\n\nThe build before wrote this for Jo.\n")
	// .shipped.json is where that build recorded the hash of each role it
	// wrote, to tell an edited one from its own.
	manifest := []byte(`{"chief.md": "sha256:0000"}`)
	for name, body := range map[string][]byte{"chief.md": old, ".shipped.json": manifest} {
		if err := os.WriteFile(filepath.Join(dir, name), body, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	prompt := filepath.Join(dir, "chief.md")
	if _, err := st.PutCrew(ctx, store.CrewMember{Name: "chief", Runner: "herdr",
		Config: map[string]any{"kind": "claude", "prompt": prompt}}, "me"); err != nil {
		t.Fatal(err)
	}
	for k, v := range map[string]string{"default_kind": "claude", "operator": "Jo", "yardmaster": "chief"} {
		if err := st.SetSetting(ctx, k, v, "Jo"); err != nil {
			t.Fatal(err)
		}
	}

	out, err := run(t, a.rootCmd(), "init")
	if err != nil {
		t.Fatalf("init again: %v\n%s", err, out)
	}
	for _, want := range []string{"yardmaster chief, as set before", "  yardmaster chief, already a crew member: kept as it was",
		"  roles      " + dir + ", from an earlier yardr, is read as before", "this init wrote nothing there"} {
		if !strings.Contains(out, want) {
			t.Errorf("the summary lacks %q:\n%s", want, out)
		}
	}
	rs, err := st.Crew(ctx)
	if err != nil || len(rs) != 1 || rs[0].Name != "chief" || rs[0].Config["prompt"] != prompt {
		t.Fatalf("crew members = %+v %v", rs, err)
	}
	if b, _ := os.ReadFile(prompt); !bytes.Equal(b, old) {
		t.Errorf("chief.md was rewritten:\n%s", b)
	}
	var files []string
	for p := range snapshot(t, home) {
		files = append(files, strings.TrimPrefix(p, home+"/"))
	}
	// The files the test planted, and the record of the yardr binary.
	if slices.Sort(files); !slices.Equal(files, []string{"binary", "roles/.shipped.json", "roles/chief.md"}) {
		t.Errorf("init again wrote into the home: %v", files)
	}
}

// Help lists every public command and flag yardr takes. The server injects
// the hidden --bead flag when it carries a general tool install card. The one
// command out of help is yardr pack, which still runs and says so: a person
// is to type yardr line and yardr connector.
func TestHelpListsEveryCommandAndFlag(t *testing.T) {
	t.Parallel()
	beadHidden := 0
	var hidden []string
	installPaths := []string{"yardr pack install", "yardr line install", "yardr connector install"}
	var walk func(c *cobra.Command)
	walk = func(c *cobra.Command) {
		if c.Hidden {
			hidden = append(hidden, c.CommandPath())
		}
		c.Flags().VisitAll(func(f *pflag.Flag) {
			if slices.Contains(installPaths, c.CommandPath()) && f.Name == "bead" {
				beadHidden++
				if !f.Hidden {
					t.Errorf("%s --%s must be hidden", c.CommandPath(), f.Name)
				}
				return
			}
			if c.CommandPath() == "yardr depot init" && f.Name == "pack" {
				if !f.Hidden {
					t.Errorf("%s --%s must be hidden", c.CommandPath(), f.Name)
				}
				return
			}
			if f.Hidden {
				t.Errorf("%s --%s is hidden", c.CommandPath(), f.Name)
			}
		})
		for _, sub := range c.Commands() {
			walk(sub)
		}
	}
	walk((&app{st: storetest.New(t), actor: "me"}).rootCmd())
	if !slices.Equal(hidden, []string{"yardr pack"}) {
		t.Errorf("hidden commands = %v, want yardr pack alone", hidden)
	}
	if beadHidden != len(installPaths) {
		t.Errorf("saw hidden --bead flag on %d install commands, want %d (%v)", beadHidden, len(installPaths), installPaths)
	}
}
