package server

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"yardr.dev/yardr/internal/source"
	"yardr.dev/yardr/internal/standin"
	"yardr.dev/yardr/internal/store"
)

// signInYard is a carry yard connected to a stand-in edge that grants every
// scope the calendar and docs connectors declare, with a carrier that trusts it.
func signInYard(t *testing.T) (*store.Store, string, *standin.Edge, *carrier, *httptest.Server) {
	t.Helper()
	st, _, bead, edge, _, c, srv := teammateCarrierYard(t)
	edge.Behave(func(b *standin.EdgeBehaviour) {
		b.MintToken = "ya29.probe"
		b.MintGranted = []string{"openid", "email",
			"https://www.googleapis.com/auth/calendar.events",
			"https://www.googleapis.com/auth/calendar.calendarlist.readonly",
			"https://www.googleapis.com/auth/documents",
			"https://www.googleapis.com/auth/presentations"}
	})
	return st, bead, edge, c, srv
}

// askedSetupCard is the card of the connector setup run ask seq as the yard
// stored it.
func askedSetupCard(t *testing.T, st *store.Store, bead string, seq uint64) *store.AskRun {
	t.Helper()
	notes, err := st.Notes(context.Background(), bead)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range store.ResolveAsks(notes, time.Now()) {
		if r.Note.Seq == seq && r.Ask.Run != nil {
			return r.Ask.Run
		}
	}
	t.Fatalf("no run ask %d on %s", seq, bead)
	return nil
}

// signInAsk files the setup of pack for the yardmaster as a run card, its
// first preset granted and its account taken from a source the yard holds
// with it (plantAccountOf), with the sign-in signIn ("" names none), and
// approves it as the operator.
func signInAsk(t *testing.T, st *store.Store, bead, pack, signIn string) uint64 {
	t.Helper()
	return signInAskAccount(t, st, bead, pack, signIn, plantAccountOf(t, st, pack, "ops@example.com"))
}

// signInAskAccount is signInAsk with the account named: a source's, or keep.
func signInAskAccount(t *testing.T, st *store.Store, bead, pack, signIn, from string) uint64 {
	t.Helper()
	ctx := context.Background()
	reading, err := st.ReadPack(ctx, pack, "", store.Mappings{})
	if err != nil {
		t.Fatal(err)
	}
	command := "pack setup " + pack + " --crew yardmaster --preset " + reading.Presets[0].Name + " --account " + from
	if signIn != "" {
		command += " --sign-in " + signIn
	}
	seq, err := st.AddAsk(ctx, bead, store.Ask{Question: "Set up " + pack + " for the yardmaster?", To: "mckean",
		Context: []string{"the yardmaster reads it to work beads"}, Run: &store.AskRun{Argv: strings.Fields(command)}}, "yardmaster")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.ApproveAsk(ctx, bead, seq, "mckean", true, nil); err != nil {
		t.Fatal(err)
	}
	return seq
}

// plantAccountOf puts a source of the account of pack's first source that
// names a credential in the yard, as an earlier setup would have left one:
// its declaration under another name, its command files copied beside it, and
// account in its file. It answers the source's name, for --account.
func plantAccountOf(t *testing.T, st *store.Store, pack, account string) string {
	t.Helper()
	ctx := context.Background()
	reading, err := st.ReadPack(ctx, pack, "", store.Mappings{})
	if err != nil {
		t.Fatal(err)
	}
	carried := reading.Sources[0]
	name := carried.Name + "-old"
	text := strings.Replace(carried.Text, "\nname: "+carried.Name+"\n", "\nname: "+name+"\n", 1)
	if _, err := st.PutSource(ctx, name+".yaml", text, "mckean"); err != nil {
		t.Fatal(err)
	}
	home := st.HomeDir()
	for _, f := range carried.Files {
		path := filepath.Join(home, "sources", name, filepath.FromSlash(f.Program))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(f.Text), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	d, err := source.Parse(name, []byte(text))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(source.EnvFile(home, name), []byte(d.Credential.Mint[0]+"="+account+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return name
}

// A card for a connector the edge can mint for, on a yard connected to an edge,
// offers yardr first and gws second, and its words name the connector and the
// edge's page for it, never a connect link under it; one source of the
// connector that cannot be minted for there takes the choice away. Approved
// with none named it takes yardr, and carrying that out probes the source
// through the edge once, with the account the card wrote, and sets the hosted
// mint, each verified back, before the grants.
func TestCarrySetupSignInYardr(t *testing.T) {
	ctx := context.Background()
	st, bead, edge, c, srv := signInYard(t)

	// The mail connector declares no scope for the edge: no choice.
	mailSeq := signInAsk(t, st, bead, "google-mail", "")
	if words := strings.Join(askedSetupCard(t, st, bead, mailSeq).Does, "\n"); strings.Contains(words, "the sign-in is") {
		t.Fatalf("the mail card says\n%s\nwant no choice of sign-in", words)
	}
	if did, err := c.carryNext(ctx); err != nil || !did {
		t.Fatalf("carryNext = %v, %v", did, err)
	}

	seq := signInAsk(t, st, bead, "google-calendar", "")
	if words := strings.Join(askedSetupCard(t, st, bead, seq).Does, "\n"); !strings.Contains(words, "the sign-in is yardr, of yardr or gws.") {
		t.Fatalf("the card's words are\n%s\nwant the default, yardr, of yardr first and gws second", words)
	}
	if did, err := c.carryNext(ctx); err != nil || !did {
		t.Fatalf("carryNext = %v, %v", did, err)
	}
	if rec := carryState(t, st, bead, seq); rec.State != store.CarryDone {
		t.Fatalf("the record = %+v, want done", rec)
	}
	src, err := st.GetSource(ctx, "google-calendar")
	if err != nil {
		t.Fatal(err)
	}
	command := "yardr edge mint-google " + srv.URL + " google-calendar"
	if strings.Join(src.Mint, " ") != command {
		t.Fatalf("the source's mint is %q, want the hosted mint %q", src.Mint, command)
	}
	lines := resolvedLines(t, st, bead, seq)
	if !strings.Contains(lines, "source google-calendar: mint set to "+command) {
		t.Fatalf("the carried-out card says no hosted mint was set:\n%s", lines)
	}
	if strings.Contains(lines, "ya29.probe") {
		t.Fatalf("the probe's token is on the card:\n%s", lines)
	}
	if mints := edge.State().Mints; len(mints) != 1 || mints[0].Account != "ops@example.com" {
		t.Fatalf("the edge took %+v, want one probe for ops@example.com", mints)
	}
	grantHeld(t, st, "google-calendar", store.Grantee{Crew: "yardmaster"}, "read")

	// Docs and Slides are one connector of two sources: each is probed, and each
	// takes the hosted mint.
	docsSeq := signInAsk(t, st, bead, "google-docs", "yardr")
	if did, err := c.carryNext(ctx); err != nil || !did {
		t.Fatalf("carryNext = %v, %v", did, err)
	}
	if rec := carryState(t, st, bead, docsSeq); rec.State != store.CarryDone {
		t.Fatalf("the record = %+v, want done", rec)
	}
	for _, name := range []string{"google-docs", "google-slides"} {
		src, err := st.GetSource(ctx, name)
		if err != nil || strings.Join(src.Mint, " ") != "yardr edge mint-google "+srv.URL+" "+name {
			t.Fatalf("source %s = %+v, %v, want the hosted mint", name, src, err)
		}
	}
	if mints := edge.State().Mints; len(mints) != 3 {
		t.Fatalf("the edge took %d probes, want one for calendar and one for each of docs and slides", len(mints))
	}
}

// With no connection at the edge the card fails naming the page to connect at,
// what stands and the commands that finish it; nothing is set and nothing is
// granted. A connection that granted too few scopes fails it in the words of
// the scope check, and a connector of two sources stands half set for neither:
// every source is probed before any is set.
func TestCarrySetupSignInRefusals(t *testing.T) {
	ctx := context.Background()
	st, bead, edge, c, srv := signInYard(t)
	edge.Behave(func(b *standin.EdgeBehaviour) {
		b.MintRefuse, b.MintReason = 404, "Google is not connected for this account: connect it at "+srv.URL+"/connectors/google, or set the source's mint_command back to a local mint"
	})
	seq := signInAsk(t, st, bead, "google-calendar", "yardr")
	if did, err := c.carryNext(ctx); err != nil || !did {
		t.Fatalf("carryNext = %v, %v", did, err)
	}
	if rec := carryState(t, st, bead, seq); rec.State != store.CarryFailed {
		t.Fatalf("the record = %+v, want failed", rec)
	}
	lines := resolvedLines(t, st, bead, seq)
	for _, want := range []string{
		"connector google-calendar is applied and the account GOOGLE_ACCOUNT is set in",
		"the hosted mint was not set: connect first at " + srv.URL + "/connectors/google.",
		"Finish it with yardr edge setup-google " + srv.URL + " in a terminal, then grant the preset's calls: yardr source grant google-calendar read --crew yardmaster",
	} {
		if !strings.Contains(lines, want) {
			t.Fatalf("the failed card has no %q:\n%s", want, lines)
		}
	}
	if src, err := st.GetSource(ctx, "google-calendar"); err != nil || src.MintCommand != "" {
		t.Fatalf("the source = %+v, %v, want the connector's own mint left", src, err)
	}
	if grants, err := st.SourceGrants(ctx, "google-calendar"); err != nil || len(grants) != 0 {
		t.Fatalf("grants = %+v, %v, want none before the sign-in stands", grants, err)
	}

	// Docs and Slides are one connector: a connection that granted the first's
	// scope and not the second's sets neither.
	st2, bead2, edge2, c2, srv2 := signInYard(t)
	edge2.Behave(func(b *standin.EdgeBehaviour) {
		b.MintGranted = []string{"openid", "email", "https://www.googleapis.com/auth/documents"}
	})
	seq2 := signInAsk(t, st2, bead2, "google-docs", "")
	if did, err := c2.carryNext(ctx); err != nil || !did {
		t.Fatalf("carryNext = %v, %v", did, err)
	}
	lines = resolvedLines(t, st2, bead2, seq2)
	if !strings.Contains(lines, "source google-slides: google-slides needs https://www.googleapis.com/auth/presentations, missing from the Google connection's grant: reconnect at "+srv2.URL+"/connectors/google") {
		t.Fatalf("the failed card does not say which scope is missing:\n%s", lines)
	}
	for _, name := range []string{"google-docs", "google-slides"} {
		if src, err := st2.GetSource(ctx, name); err != nil || src.MintCommand != "" {
			t.Fatalf("source %s = %+v, %v, want no hosted mint set on either", name, src, err)
		}
	}
}

// An approval that chose gws carries out as one always did: no probe, no hosted
// mint, the connector's own mint standing, and the grants made.
func TestCarrySetupSignInGWS(t *testing.T) {
	ctx := context.Background()
	st, bead, edge, c, _ := signInYard(t)
	seq := signInAsk(t, st, bead, "google-calendar", "gws")
	if did, err := c.carryNext(ctx); err != nil || !did {
		t.Fatalf("carryNext = %v, %v", did, err)
	}
	if rec := carryState(t, st, bead, seq); rec.State != store.CarryDone {
		t.Fatalf("the record = %+v, want done", rec)
	}
	if src, err := st.GetSource(ctx, "google-calendar"); err != nil || src.MintCommand != "" || strings.Contains(strings.Join(src.Mint, " "), "mint-google") {
		t.Fatalf("the source = %+v, %v, want the connector's own mint", src, err)
	}
	if mints := edge.State().Mints; len(mints) != 0 {
		t.Fatalf("the edge took %+v, want no call", mints)
	}
	if lines := resolvedLines(t, st, bead, seq); strings.Contains(lines, "mint set to") {
		t.Fatalf("the carried-out card sets a mint:\n%s", lines)
	}
	grantHeld(t, st, "google-calendar", store.Grantee{Crew: "yardmaster"}, "read")

	// Choosing gws after a prior hosted setup restores the connector's own
	// mint, even though applying its pack again preserves the hosted override.
	st2, bead2, edge2, c2, _ := signInYard(t)
	yardrSeq := signInAsk(t, st2, bead2, "google-calendar", "yardr")
	if did, err := c2.carryNext(ctx); err != nil || !did {
		t.Fatalf("yardr carryNext = %v, %v", did, err)
	}
	hosted, err := st2.GetSource(ctx, "google-calendar")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(hosted.MintCommand, "mint-google") {
		t.Fatalf("after yardr, the source mint_command = %q; want the hosted mint", hosted.MintCommand)
	}
	if rec := carryState(t, st2, bead2, yardrSeq); rec.State != store.CarryDone {
		t.Fatalf("yardr record = %+v, want done", rec)
	}
	// The account the first setup pointed the source at is kept: a hosted
	// mint set on it is no longer the mint another source shares.
	gwsSeq := signInAskAccount(t, st2, bead2, "google-calendar", "gws", store.AccountKeep)
	if did, err := c2.carryNext(ctx); err != nil || !did {
		t.Fatalf("gws carryNext after yardr = %v, %v", did, err)
	}
	if rec := carryState(t, st2, bead2, gwsSeq); rec.State != store.CarryDone {
		t.Fatalf("gws record after yardr = %+v, want done", rec)
	}
	local, err := st2.GetSource(ctx, "google-calendar")
	if err != nil {
		t.Fatal(err)
	}
	if local.MintCommand != "" || strings.Contains(strings.Join(local.Mint, " "), "mint-google") {
		t.Fatalf("after gws, the source = %+v; want the connector's own mint", local)
	}
	if len(edge2.State().Mints) != 1 {
		t.Fatalf("the edge took %d mints, want only the earlier yardr probe", len(edge2.State().Mints))
	}
	if lines := resolvedLines(t, st2, bead2, gwsSeq); !strings.Contains(lines, "mint restored to the connector's own mint") {
		t.Fatalf("the carried-out card does not say the mint was restored:\n%s", lines)
	}
}
