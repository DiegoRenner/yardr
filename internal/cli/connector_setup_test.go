package cli

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"yardr.dev/yardr/internal/peer"
	"yardr.dev/yardr/internal/store"
)

// yardr connector setup is the operator's: run from a crew member's pane it
// is refused in the operator-only words before anything is read or written,
// whatever actor the command names, the operator's included.
func TestConnectorSetupIsRefusedFromACrewMembersPane(t *testing.T) {
	t.Parallel()
	y := newCLIYard(t, "north")
	ctx := context.Background()
	if _, err := y.own.PutCrew(ctx, store.CrewMember{Name: "yardmaster", Runner: "herdr"}, "jo"); err != nil {
		t.Fatal(err)
	}
	me := os.Getpid()
	ps, err := peer.Describe(me)
	if err != nil {
		t.Skipf("this process cannot be described: %v", err)
	}
	if err := y.own.CrewStarted(ctx, "yardmaster", map[string]any{"shell_pid": me, "shell_start": ps.Start}); err != nil {
		t.Fatal(err)
	}
	for _, actor := range []string{"jo", "yardmaster"} {
		y.a.actor = actor
		c := y.a.packFamily("connector", "Set up the connectors of this yard", []string{"setup"}, isConnector)
		c.SetContext(store.WithCaller(ctx, me))
		_, err := run(t, c, "setup", "acme", "--crew", "yardmaster", "--preset", "read", "--account", "new")
		if err == nil || !strings.Contains(err.Error(), "only the operator (jo) may apply a line, connector or frame; this is yardmaster") {
			t.Errorf("as %s from the yardmaster's pane: %v, want the operator-only refusal", actor, err)
		}
	}
	y.a.actor = "jo"
	if srcs, err := y.st.Sources(ctx); err != nil || len(srcs) != 0 {
		t.Fatalf("a refused setup left sources %+v, %v", srcs, err)
	}
	if evs, err := y.st.EventsOfKind(ctx, "pack_applied", 10); err != nil || len(evs) != 0 {
		t.Fatalf("a refused setup applied: %+v, %v", evs, err)
	}
}

// yardr connector setup refuses an account whose source reads a user's or
// a crew member's own file, as the run card does, and writes nothing: a
// person's credential is never taken for a connector.
func TestConnectorSetupRefusesAPersonsOwnFile(t *testing.T) {
	t.Parallel()
	y := newCLIYard(t, "north")
	ctx := context.Background()
	const decl = "name: acme\nbase: https://acme.example.com/v1\ncredential:\n  env: ACME_TOKEN\n  header: \"Authorization: Bearer {credential}\"\n  mint: [ACME_ACCOUNT]\n  mint_command: [acme-mint]\ncalls:\n  search: { kind: read, request: { method: GET, path: /messages } }\n"
	const mint = "#!/bin/sh\n# mint a token from the account\n"
	sum := sha256.Sum256([]byte(mint))
	y.own.SetPackReader(func(ctx context.Context, name string, depot string, mappings store.Mappings, yard store.API) (*store.PackReading, error) {
		return &store.PackReading{Name: "acme", Kind: "source", Label: "embedded in yardr test", Build: "test",
			Sources: []store.AskSource{{Name: "acme", Text: decl, Files: []store.AskFile{{Program: "acme-mint", Text: mint, SHA256: hex.EncodeToString(sum[:])}}}},
			Presets: []store.AskPreset{{Name: "read", Grants: []store.AskPresetGrant{{Source: "acme", Calls: []string{"read"}}}}}}, nil
	})
	home := y.own.HomeDir()
	if _, err := y.st.PutSource(ctx, "acmeold.yaml", strings.Replace(decl, "name: acme\n", "name: acmeold\n", 1), "jo"); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home, "sources", "acmeold"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "sources", "acmeold", "acme-mint"), []byte(mint), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := y.st.AddUser(ctx, "hal", "jo"); err != nil {
		t.Fatal(err)
	}
	if _, err := y.own.PutCrew(ctx, store.CrewMember{Name: "yardmaster", Runner: "herdr"}, "jo"); err != nil {
		t.Fatal(err)
	}
	for _, own := range []string{filepath.Join(home, "users", "hal.env"), filepath.Join(home, store.CrewDir, "yardmaster.env")} {
		if err := os.MkdirAll(filepath.Dir(own), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(own, []byte("ACME_ACCOUNT=ops@example.com\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := y.st.SetSource(ctx, "acmeold", store.SourceEnvFile, own, "jo"); err != nil {
			t.Fatal(err)
		}
		c := y.a.packFamily("connector", "Set up the connectors of this yard", []string{"setup"}, isConnector)
		_, err := run(t, c, "setup", "acme", "--crew", "yardmaster", "--preset", "read", "--account", "acmeold")
		if err == nil || !strings.Contains(err.Error(), "the source acmeold reads a user's or crew member's own file") {
			t.Errorf("an account in %s: %v, want the own-file refusal", own, err)
		}
	}
	if _, err := y.st.GetSource(ctx, "acme"); err == nil {
		t.Error("a refused setup applied the connector")
	}
	if grants, err := y.st.SourceGrants(ctx, "acmeold"); err != nil || len(grants) != 0 {
		t.Errorf("a refused setup granted %+v, %v", grants, err)
	}
}
