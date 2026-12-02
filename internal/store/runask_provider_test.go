package store

import (
	"os"
	"strings"
	"testing"

	"yardr.dev/yardr/internal/peer"
)

// The limit provider off remembers travels with the group: a redefinition
// by group add keeps it, as it keeps the group's subscriptions, and a limit
// set by hand (group set --limit) clears it. An off card filed before a
// group's limit moved is refused as stale, and nothing changes.
func TestRunAskProviderPausedLimit(t *testing.T) {
	t.Parallel()
	y, _ := runYard(t)
	pausedLimit := func(name string) (int, int) {
		t.Helper()
		g, err := y.GetGroup(y.ctx, name)
		if err != nil {
			t.Fatal(err)
		}
		return g.Limit, g.PausedLimit
	}
	codex := Group{Name: "codex-workers", Runner: "herdr", Config: map[string]any{"kind": "codex"}, Limit: 2}
	if err := y.PutGroup(y.ctx, codex, "mckean"); err != nil {
		t.Fatal(err)
	}
	stale := y.ask(t, listAsk("mckean", "provider", "off", "codex"), "mckean")
	if _, err := y.SetGroup(y.ctx, codex.Name, GroupEdit{Limit: new(3)}, "mckean"); err != nil {
		t.Fatal(err)
	}
	if _, err := y.ApproveAsk(y.ctx, y.bead, stale, "mckean", true, nil); err == nil || !strings.Contains(err.Error(), "Codex stood otherwise: its groups or limits changed since") {
		t.Fatalf("approving an off card after a limit was set = %v, want it stale", err)
	}
	if limit, paused := pausedLimit(codex.Name); limit != 3 || paused != 0 {
		t.Fatalf("after a stale off the group is limit %d, paused limit %d", limit, paused)
	}

	seq := y.ask(t, listAsk("mckean", "provider", "off", "codex"), "mckean")
	if card := y.asked(t, seq); card.Ask.Run == nil || card.Ask.Run.Command() != "yardr provider off codex" || len(card.Ask.Weight) != 0 {
		t.Fatalf("off card = %+v, want provider off codex weighing nothing", card.Ask.Run)
	}
	if _, err := y.ApproveAsk(y.ctx, y.bead, seq, "mckean", true, nil); err != nil {
		t.Fatal(err)
	}
	if limit, paused := pausedLimit(codex.Name); limit != 0 || paused != 3 {
		t.Fatalf("after off the group is limit %d, paused limit %d; want 0 and 3", limit, paused)
	}
	codex.Limit = 0
	if err := y.PutGroup(y.ctx, codex, "mckean"); err != nil {
		t.Fatal(err)
	}
	if limit, paused := pausedLimit(codex.Name); limit != 0 || paused != 3 {
		t.Fatalf("redefined, the group is limit %d, paused limit %d; want 0 and 3 kept", limit, paused)
	}
	if _, err := y.SetGroup(y.ctx, codex.Name, GroupEdit{Limit: new(4)}, "mckean"); err != nil {
		t.Fatal(err)
	}
	if limit, paused := pausedLimit(codex.Name); limit != 4 || paused != 0 {
		t.Fatalf("after group set --limit 4 the group is limit %d, paused limit %d; want 4 and none", limit, paused)
	}
	// So does the limit a device saves (PutGroupSettings), read as the pause left it.
	if _, err := y.ApproveAsk(y.ctx, y.bead, y.ask(t, listAsk("mckean", "provider", "off", "codex"), "mckean"), "mckean", true, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := y.PutGroupSettings(y.ctx, codex.Name, nil, nil, new(2), map[string]any{"limit": 0}, "mckean", false); err != nil {
		t.Fatal(err)
	}
	if limit, paused := pausedLimit(codex.Name); limit != 2 || paused != 0 {
		t.Fatalf("after a device saved limit 2 the group is limit %d, paused limit %d; want 2 and none", limit, paused)
	}
}

// ProviderTurn is the card's own write made at once: a step that is none of
// the three is refused, a sign-in is taken away by the operator alone, and a
// call from the pane of a crew member is that member's, whatever name it
// gives, so a pane that names the operator removes nothing, and the groups
// it pauses are recorded as the crew member's.
func TestProviderTurn(t *testing.T) {
	t.Parallel()
	y, _ := runYard(t)
	if err := y.PutGroup(y.ctx, Group{Name: "codex-workers", Runner: "herdr", Config: map[string]any{"kind": "codex"}, Limit: 2}, "mckean"); err != nil {
		t.Fatal(err)
	}
	if _, err := y.ProviderTurn(y.ctx, "codex", "install", "mckean"); err == nil || !strings.Contains(err.Error(), `not "install"`) {
		t.Fatalf("ProviderTurn install = %v, want it refused as no step of a provider", err)
	}
	if _, err := y.ProviderTurn(y.ctx, "codex", "remove", "ada"); err == nil || !strings.Contains(err.Error(), "only the operator (mckean) may remove the sign-in of codex; this is ada") {
		t.Fatalf("ProviderTurn remove by ada = %v, want it the operator's", err)
	}
	me := os.Getpid()
	ps, err := peer.Describe(me)
	if err != nil {
		t.Skipf("this process cannot be described: %v", err)
	}
	if err := y.Store.CrewStarted(y.ctx, "yardmaster", map[string]any{"shell_pid": me, "shell_start": ps.Start}); err != nil {
		t.Fatal(err)
	}
	pane := WithCaller(y.ctx, me)
	if _, err := y.ProviderTurn(pane, "codex", "remove", "mckean"); err == nil || !strings.Contains(err.Error(), "only the operator (mckean) may remove the sign-in of codex; this is yardmaster") {
		t.Fatalf("ProviderTurn remove from the yardmaster's pane naming mckean = %v, want it refused as the yardmaster's", err)
	}
	if done, err := y.ProviderTurn(pane, "codex", "off", "mckean"); err != nil || done != "group codex-workers: limit 2 -> 0" {
		t.Fatalf("ProviderTurn off from the yardmaster's pane = %q, %v", done, err)
	}
	if evs, err := y.EventsOfKind(y.ctx, "group_set", 1); err != nil || len(evs) != 1 || evs[0].Actor != "yardmaster" {
		t.Fatalf("the pause from the pane is recorded as %+v, %v, want a group_set by yardmaster", evs, err)
	}
}
