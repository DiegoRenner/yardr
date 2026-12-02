package store

import (
	"strings"
	"testing"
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
