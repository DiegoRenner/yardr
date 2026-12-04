package server

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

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

// askedSetupCard is the card of the setup ask seq as the yard stored it.
func askedSetupCard(t *testing.T, st *store.Store, bead string, seq uint64) *store.AskSetup {
	t.Helper()
	notes, err := st.Notes(context.Background(), bead)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range store.ResolveAsks(notes, time.Now()) {
		if r.Note.Seq == seq && r.Ask.Setup != nil {
			return r.Ask.Setup
		}
	}
	t.Fatalf("no setup ask %d on %s", seq, bead)
	return nil
}

// signInAsk asks the setup of pack for the yardmaster and approves it with the
// preset pick 1 and the typed account, taking the sign-in signIn ("" names none).
func signInAsk(t *testing.T, st *store.Store, bead, pack, signIn string) (uint64, *store.AskSetupApproved) {
	t.Helper()
	ctx := context.Background()
	seq, err := st.AddAsk(ctx, bead, setupAskOf(pack, store.Grantee{Crew: "yardmaster"}), "yardmaster")
	if err != nil {
		t.Fatal(err)
	}
	done, err := st.ApproveSetup(ctx, bead, seq, 1, setupMailValues(), "", "mckean", true, "", "", signIn)
	if err != nil {
		t.Fatal(err)
	}
	return seq, done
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
	mailSeq, err := st.AddAsk(ctx, bead, setupAskOf("google-mail", store.Grantee{Crew: "yardmaster"}), "yardmaster")
	if err != nil {
		t.Fatal(err)
	}
	if card := askedSetupCard(t, st, bead, mailSeq); len(card.SignIn) != 0 || strings.Contains(strings.Join(card.Does, "\n"), "--sign-in") {
		t.Fatalf("the mail card offers %q, want no choice of sign-in", card.SignIn)
	}

	seq, done := signInAsk(t, st, bead, "google-calendar", "")
	card := askedSetupCard(t, st, bead, seq)
	if strings.Join(card.SignIn, ",") != "yardr,gws" {
		t.Fatalf("the card offers %q, want yardr first and gws second", card.SignIn)
	}
	words := strings.Join(card.Does, "\n")
	if !strings.Contains(words, "Connect google-calendar at "+srv.URL+"/connectors/google,") || strings.Contains(words, "/connectors/google/") {
		t.Fatalf("the card's words are\n%s\nwant the connector and the edge's page for it, no connect link", words)
	}
	if done.SignIn != "yardr" {
		t.Fatalf("the approval took %q, want the default, yardr", done.SignIn)
	}
	if did, err := c.carryNext(ctx); err != nil || !did {
		t.Fatalf("carryNext = %v, %v", did, err)
	}
	rec := carryState(t, st, bead, seq)
	if rec.State != store.CarryDone || rec.SignIn != "yardr" {
		t.Fatalf("the record = %+v, want done with the sign-in yardr", rec)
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
	docsSeq, _ := signInAsk(t, st, bead, "google-docs", "yardr")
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
	seq, _ := signInAsk(t, st, bead, "google-calendar", "yardr")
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
	seq2, _ := signInAsk(t, st2, bead2, "google-docs", "")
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
	seq, done := signInAsk(t, st, bead, "google-calendar", "gws")
	if done.SignIn != "gws" {
		t.Fatalf("the approval took %q, want gws", done.SignIn)
	}
	if did, err := c.carryNext(ctx); err != nil || !did {
		t.Fatalf("carryNext = %v, %v", did, err)
	}
	if rec := carryState(t, st, bead, seq); rec.State != store.CarryDone || rec.SignIn != "gws" {
		t.Fatalf("the record = %+v, want done with the sign-in gws", rec)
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
	yardrSeq, _ := signInAsk(t, st2, bead2, "google-calendar", "yardr")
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
	gwsSeq, _ := signInAsk(t, st2, bead2, "google-calendar", "gws")
	if did, err := c2.carryNext(ctx); err != nil || !did {
		t.Fatalf("gws carryNext after yardr = %v, %v", did, err)
	}
	if rec := carryState(t, st2, bead2, gwsSeq); rec.State != store.CarryDone || rec.SignIn != "gws" {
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
