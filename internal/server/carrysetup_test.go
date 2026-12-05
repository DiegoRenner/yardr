package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"yardr.dev/yardr/internal/pack"
	"yardr.dev/yardr/internal/source"
	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/version"
)

// The acme connector the setup tests carry out: one source whose credential
// is minted from an account by the command beside it, and two presets.
const (
	acmePackYAML = `name: acme
kind: source
sources:
  acme:
    declaration: acme.yaml
presets:
  read:
    about: Read
    grants:
      acme: [read]
  drafts:
    about: Read and draft
    grants:
      acme: [read, draft]
`
	acmeDecl = `name: acme
base: https://acme.example.com/v1
bases:
  us: https://acme.example.com/v1
  eu: https://eu.acme.example.com/v1
credential:
  env: ACME_TOKEN
  header: "Authorization: Bearer {credential}"
  mint: [ACME_ACCOUNT]
  mint_command: [acme-mint]
calls:
  search: { kind: read, request: { method: GET, path: /messages } }
  draft: { kind: update, request: { method: POST, path: /drafts } }
`
	acmeMint = "#!/bin/sh\n# mint a token from the account\n"
)

// setupRunOf is a connector setup run ask of command, for the operator.
func setupRunOf(command string) store.Ask {
	return store.Ask{Question: "Set up the connector for the yardmaster?", To: "mckean",
		Context: []string{"the yardmaster reads it to work beads"},
		Run:     &store.AskRun{Argv: strings.Fields(command)}}
}

// acmeYard is a carry yard whose server reads the acme connector from a
// directory as it reads one it embeds, with acmeold standing in it: a
// source of acme's account, its mint copied beside it, and the account in
// its file. It answers the directory, for the carrier to load the pack
// from (drainMini), and acmeold's file.
func acmeYard(t *testing.T) (*store.Store, string, string, string, string) {
	t.Helper()
	ctx := context.Background()
	st, home, bead := carryYard(t)
	dir := t.TempDir()
	for name, text := range map[string]string{"pack.yaml": acmePackYAML, "acme.yaml": acmeDecl, "acme-mint": acmeMint} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	st.SetPackReader(func(ctx context.Context, name, depot string, mappings store.Mappings, yard store.API) (*store.PackReading, error) {
		p, err := pack.LoadDir(dir)
		if err != nil {
			return nil, err
		}
		return readPack(ctx, p, func(rel string) ([]byte, error) { return os.ReadFile(filepath.Join(dir, rel)) },
			"embedded in yardr "+version.Describe(), name, depot, mappings, yard, home)
	})
	if _, err := st.PutSource(ctx, "acmeold.yaml", strings.Replace(acmeDecl, "name: acme\n", "name: acmeold\n", 1), "mckean"); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home, "sources", "acmeold"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "sources", "acmeold", "acme-mint"), []byte(acmeMint), 0o700); err != nil {
		t.Fatal(err)
	}
	file := source.EnvFile(home, "acmeold")
	if err := os.WriteFile(file, []byte("ACME_ACCOUNT=ops@example.com\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return st, home, bead, dir, file
}

// askSetupApprove files the connector setup command on the bead and
// approves it as the operator.
func askSetupApprove(t *testing.T, st *store.Store, bead, command string) uint64 {
	t.Helper()
	ctx := context.Background()
	seq, err := st.AddAsk(ctx, bead, setupRunOf(command), "yardmaster")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.ApproveAsk(ctx, bead, seq, "mckean", true, nil); err != nil {
		t.Fatal(err)
	}
	return seq
}

// grantHeld fails unless to holds exactly want of src, as a plain grant.
func grantHeld(t *testing.T, st *store.Store, src string, to store.Grantee, want ...string) {
	t.Helper()
	grants, err := st.SourceGrants(context.Background(), src)
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range grants {
		if g.Grantee == to && g.As == "" {
			if slices.Equal(g.Calls, want) {
				return
			}
			t.Fatalf("%s holds %v of %s, want %v", to, g.Calls, src, want)
		}
	}
	t.Fatalf("no grant of %s to %s", src, to)
}

// An approved connector setup is carried out once, as the operator: the
// connector applied with its files copied at the mode the card showed, its
// source pointed at the file of the source the account is taken from, its
// region base set, and the preset's calls granted — each verified back,
// the record done and the card ran.
func TestCarrySetupConnector(t *testing.T) {
	ctx := context.Background()
	st, home, bead, dir, file := acmeYard(t)
	to := store.Grantee{Crew: "yardmaster"}
	seq := askSetupApprove(t, st, bead, "pack setup acme --crew yardmaster --preset drafts --source-base eu --account acmeold")
	drainMini(t, st, home, dir)

	src, err := st.GetSource(ctx, "acme")
	if err != nil {
		t.Fatal(err)
	}
	if src.Text != acmeDecl || src.EnvFile != file || src.Base != "eu" {
		t.Fatalf("the source after the setup = %+v, want acme's text, acmeold's file and the base eu", src)
	}
	path := filepath.Join(home, "sources", "acme", "acme-mint")
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != source.CopyMode {
		t.Fatalf("the mint's copy stands at %v, %v, not mode %04o", info, err, source.CopyMode)
	}
	grantHeld(t, st, "acme", to, "draft", "read")
	if rec := carryState(t, st, bead, seq); rec.State != store.CarryDone {
		t.Fatalf("the record = %+v", rec)
	}
	lines := resolvedLines(t, st, bead, seq)
	for _, want := range []string{
		"approved, ran: yardr connector setup acme --crew yardmaster --preset drafts --source-base eu --account acmeold",
		"applied connector acme to the yard",
		"source acme: calls go to https://eu.acme.example.com/v1 (base eu)",
		"the account ACME_ACCOUNT is set in " + file + ", the source acmeold's",
		"may call acme",
	} {
		if !strings.Contains(lines, want) {
			t.Fatalf("the carried-out card has no %q:\n%s", want, lines)
		}
	}
	// Carried out once: a second drain changes nothing.
	drainMini(t, st, home, dir)
	if evs, err := st.EventsOfKind(ctx, "pack_applied", 10); err != nil || len(evs) != 1 {
		t.Fatalf("after a second drain, pack_applied events = %v, %v", evs, err)
	}
}

// A setup whose account is new applies and grants with no account set: the
// line says the secret card gives it, and the source names no file.
func TestCarrySetupNewAccount(t *testing.T) {
	ctx := context.Background()
	st, home, bead, dir, _ := acmeYard(t)
	seq := askSetupApprove(t, st, bead, "pack setup acme --crew yardmaster --preset read --account new")
	drainMini(t, st, home, dir)
	if rec := carryState(t, st, bead, seq); rec.State != store.CarryDone {
		t.Fatalf("the record = %+v", rec)
	}
	if src, err := st.GetSource(ctx, "acme"); err != nil || src.EnvFile != "" || src.MintCommand != "" {
		t.Fatalf("the source after a new account's setup = %+v, %v", src, err)
	}
	grantHeld(t, st, "acme", store.Grantee{Crew: "yardmaster"}, "read")
	if lines := resolvedLines(t, st, bead, seq); !strings.Contains(lines, "the account ACME_ACCOUNT is not set: yardr bead ask "+bead+" - --secret acme") {
		t.Fatalf("the carried-out card does not point at the secret card:\n%s", lines)
	}
}

// The carrying out is held to the card the approval saw before it writes
// anything: the connector's bytes changed, the account file holding another
// account, or the source the connector carries added under it, each fails
// it in stale words, with the connector not applied and nothing granted.
func TestCarrySetupHeldAtCarry(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		name, words string
		change      func(t *testing.T, st *store.Store, file string)
	}{
		{"the connector's bytes", "whose connector differs", func(t *testing.T, st *store.Store, _ string) {
			reading, err := st.ReadPack(ctx, "acme", "", store.Mappings{})
			if err != nil {
				t.Fatal(err)
			}
			reading.Sources[0].Text += "# changed in the new build\n"
			st.SetPackReader(func(context.Context, string, string, store.Mappings, store.API) (*store.PackReading, error) {
				return reading, nil
			})
		}},
		{"the account file", "the account file of the source acmeold held the account as carded: it holds another since", func(t *testing.T, _ *store.Store, file string) {
			if err := os.WriteFile(file, []byte("ACME_ACCOUNT=someone@example.com\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{"the source added", "the source acme was not in the yard: it was added since", func(t *testing.T, st *store.Store, _ string) {
			if _, err := st.PutSource(ctx, "acme.yaml", acmeDecl, "mckean"); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			st, home, bead, dir, file := acmeYard(t)
			seq := askSetupApprove(t, st, bead, "pack setup acme --crew yardmaster --preset drafts --account acmeold")
			c.change(t, st, file)
			drainMini(t, st, home, dir)
			rec := carryState(t, st, bead, seq)
			if rec.State != store.CarryFailed || !strings.Contains(rec.Result, c.words) || !strings.Contains(rec.Result, "nothing further was applied") {
				t.Fatalf("the record = %+v, want it failed saying %q", rec, c.words)
			}
			if src, err := st.GetSource(ctx, "acme"); c.name != "the source added" && err == nil {
				t.Fatalf("the changed setup was applied: %+v", src)
			} else if err == nil && src.EnvFile != "" {
				t.Fatalf("the changed setup pointed the source at %s", src.EnvFile)
			}
			if grants, err := st.SourceGrants(ctx, "acme"); err != nil || len(grants) != 0 {
				t.Fatalf("the changed setup granted %+v, %v", grants, err)
			}
		})
	}
	t.Run("the account check refuses before applying", func(t *testing.T) {
		st, home, bead, dir, file := acmeYard(t)
		check := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusUnauthorized)
		}))
		defer check.Close()
		decl := strings.Replace(acmeDecl, "base: https://acme.example.com/v1", "base: "+check.URL, 1)
		decl = strings.Replace(decl, "calls:\n", "check: search\ncalls:\n", 1)
		if err := os.WriteFile(filepath.Join(dir, "acme.yaml"), []byte(decl), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte("ACME_ACCOUNT=ops@example.com\nACME_TOKEN=bad\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		seq := askSetupApprove(t, st, bead, "pack setup acme --crew yardmaster --preset read --account acmeold")
		drainMini(t, st, home, dir)
		rec := carryState(t, st, bead, seq)
		if rec.State != store.CarryFailed || !strings.Contains(rec.Result, "the check call search") {
			t.Fatalf("the refused account check = %+v", rec)
		}
		if _, err := st.GetSource(ctx, "acme"); err == nil {
			t.Fatal("the setup applied before its account check succeeded")
		}
		if grants, err := st.SourceGrants(ctx, "acme"); err != nil || len(grants) != 0 {
			t.Fatalf("the failed setup left grants %+v, %v", grants, err)
		}
	})
}

// A setup approved under one build is carried out by a server that runs
// another, the connector the same file for file: the hold reads the label
// without the build, and the build the card kept is provenance.
func TestCarrySetupRunsPastAMovedBuild(t *testing.T) {
	ctx := context.Background()
	st, home, bead, dir, _ := acmeYard(t)
	seq := askSetupApprove(t, st, bead, "pack setup acme --crew yardmaster --preset read --account acmeold")
	reading, err := st.ReadPack(ctx, "acme", "", store.Mappings{})
	if err != nil {
		t.Fatal(err)
	}
	reading.Label, reading.Build = "embedded in yardr test2", "test2"
	st.SetPackReader(func(context.Context, string, string, store.Mappings, store.API) (*store.PackReading, error) {
		return reading, nil
	})
	drainMini(t, st, home, dir)
	if rec := carryState(t, st, bead, seq); rec.State != store.CarryDone {
		t.Fatalf("the record = %+v", rec)
	}
	grantHeld(t, st, "acme", store.Grantee{Crew: "yardmaster"}, "read")
}

// A server stopped after its setup claim, and two takers of one setup:
// the second takes nothing while the first runs, and the next start
// finishes the ask whole.
func TestCarrySetupTakenUpAtNextStart(t *testing.T) {
	ctx := context.Background()
	st, home, bead, dir, file := acmeYard(t)
	seq := askSetupApprove(t, st, bead, "pack setup acme --crew yardmaster --preset read --account acmeold")
	// The first server claims and stops before its first write.
	if _, err := st.ClaimCarry(ctx, "boot-one", time.Now()); err != nil {
		t.Fatal(err)
	}
	// A second boot does not take a running boot's claim.
	c := miniCarrier(st, home, dir)
	c.boot = "boot-two"
	if did, err := c.carryNext(ctx); err != nil || did {
		t.Fatalf("a running boot's setup carried by another = %v, %v", did, err)
	}
	// The next start, which knows it stopped, finishes it.
	if _, err := st.ResumeCarry(ctx, "boot-two"); err != nil {
		t.Fatal(err)
	}
	for {
		did, err := c.carryNext(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if !did {
			break
		}
	}
	if rec := carryState(t, st, bead, seq); rec.State != store.CarryDone {
		t.Fatalf("the taken-up record = %+v", rec)
	}
	if src, err := st.GetSource(ctx, "acme"); err != nil || src.EnvFile != file {
		t.Fatalf("the taken-up source = %+v, %v", src, err)
	}
	grantHeld(t, st, "acme", store.Grantee{Crew: "yardmaster"}, "read")
}
