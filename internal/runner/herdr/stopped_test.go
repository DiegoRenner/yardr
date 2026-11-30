package herdr

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The pane of a Kimi builder (60 columns) on 11 Oct 2026, stopped on its
// usage limit mid-work (yardr-re0h).
const kimiStopped = "       Error: [provider.auth_error] 403 You've reached your\n" +
	"     5-hour usage limit. Your quota will reset when the current\n" +
	"     5-hour window ends. To continue now, purchase extra usage or\n" +
	"     upgrade your plan:\n" +
	"     https://www.kimi.com/membership/subscription?tab=quota\n" +
	"       If this persists, run `/export-debug-zip` and share the\n" +
	"     file with us for diagnosis. Please don't share it publicly.\n" +
	"\n" +
	"     ────────────────────────────────────────────────────────────\n" +
	"       Todo\n" +
	"       ✓ internal/source: runner + command files (command.go)\n" +
	"       ● declaration.go: thread/link keys + refusals\n" +
	"       ○ limits: use source runner, resolve program\n" +
	"       … +3 more (1 done · 2 pending) · ctrl+t to expand\n" +
	"     ╭──────────────────────────────────────────────────────────╮\n" +
	"     │ >                                                        │\n" +
	"     ╰──────────────────────────────────────────────────────────╯\n"

// The pane of a builder (muse) on 17 Oct 2026, which stopped on a failed
// turn and of which nobody heard for four hours (yardr-thet): the model
// answered nothing, with a request id to find it by. herdr judged it from
// the screen and kept calling it working, so no check that reads an idle
// agent's pane ever ran.
const museStopped = "◆ model failed: server_error: The model failed to generate a response. (request id:\n" +
	" 688dfffa-1833-4175-96d6-ae6513c47149, response: resp_6ad2e591f2d29e424980460b)\n" +
	"── Voice input (alt(option)+v to start) ──…\n" +
	"❯ \n" +
	"───…\n" +
	"    muse-spark-1.3 · max · /private/tmp/lyr0/work · Auto-review"

// The pane of an agy builder on 21 Nov 2026, stopped on its individual
// quota while herdr kept calling it working (event 235073): the typed
// nudges above the quota line, an Error ID line between it and the
// empty input.
const agyStopped = "> yardr: your bead is still in new: write your note and hand on, or say what blocks you.\n" +
	"⚠ Individual quota reached. Please upgrade your subscription to increase your limits. Resets in 2h15m47s.\n" +
	"Error ID: abc123\n" +
	"────────────────────────────────────────\n" +
	"> Auto mode: edits & safe commands auto-approved (shift+tab to cycle)\n" +
	"────────────────────────────────────────\n" +
	"? for shortcuts                      auto · Gemini 4 Neon · medium"

// herdr has a Kimi agent's status from Kimi's hooks alone, and a turn that
// ends on an error tells it nothing: the Kimi builder above was "working"
// to herdr until a person prompted it, so no check that reads an idle
// agent's pane ever ran. A screen-judged harness strands one the same way
// (the Muse builder above). An agent herdr calls working, judged from its
// hooks or its screen, whose pane ends in an error of its harness and has
// stood still for stopStill, is idle. One whose pane still moves, and one
// with no error at its pane's end, are working as herdr says. Copilot's
// working footer does the inverse: herdr says idle while the pane shows work,
// in every frame of the footer's animation.
func TestStatusUsesHerdrAndHarnessPane(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dir := t.TempDir()
	show := func(screen, agent string) {
		t.Helper()
		for name, text := range map[string]string{"screen": screen, "agent": agent} {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	const hooks = `{"result":{"agent":{"agent":"kimi","agent_status":"working","screen_detection_skipped":true}}}`
	const screen = `{"result":{"agent":{"agent":"kimi","agent_status":"working"}}}`
	const muse = `{"result":{"agent":{"agent":"muse","agent_status":"working"}}}`
	h := &Herdr{Bin: deafHerdrBin(t, `case "$1 $2" in
  "pane read") cat `+dir+`/screen ;;
  "agent get") cat `+dir+`/agent ;;
esac`)}
	handle := map[string]any{"agent": "yardr-embp-new", "pane": "w1:p2", "kind": "kimi"}
	status := func(want, when string) {
		t.Helper()
		got, err := h.Status(ctx, handle)
		if err != nil || got != want {
			t.Fatalf("%s: status %q err %v, want %q", when, got, err, want)
		}
	}
	// later is stopStill passing over what is remembered of the pane.
	later := func(pane string) {
		t.Helper()
		s, ok := h.stops[pane]
		if !ok {
			t.Fatal("nothing is remembered of the pane")
		}
		s.since = s.since.Add(-stopStill)
		h.stops[pane] = s
	}

	show(kimiStopped, hooks)
	status("working", "the error has just been printed")
	later("w1:p2")
	status("idle", "the error has stood for stopStill")
	status("idle", "and stands")

	// It was prompted and works: the screen moves, the old error still on it.
	show(" ✨ continue\n"+kimiStopped+" ⠋ Thinking 3s\n", hooks)
	status("working", "the pane changed")
	later("w1:p2")
	show(" ✨ continue\n"+kimiStopped+" ⠙ Thinking 65s\n", hooks)
	status("working", "the pane changed again")

	// herdr reads this agent's screen itself: a still error stops it all
	// the same, since a harness at work redraws its screen.
	show(kimiStopped, screen)
	status("working", "the screen-judged error has just been printed")
	later("w1:p2")
	status("idle", "the screen-judged error has stood for stopStill")

	// But a redrawn spinner under an old error line is a harness at work:
	// the pane's end moves between reads, so nothing stands.
	show(" ✨ continue\n"+kimiStopped+" ⠋ Thinking 3s\n", screen)
	status("working", "the screen-judged pane changed")
	later("w1:p2")
	show(" ✨ continue\n"+kimiStopped+" ⠙ Thinking 65s\n", screen)
	status("working", "the screen-judged pane changed again")

	// The Muse builder herdr judged from the screen: its failed turn ends
	// the pane, and once it has stood, the agent is idle, for the
	// dispatcher to raise session_harness_error over (see
	// TestMuseSessionOnAFailedTurnIsReported).
	handle = map[string]any{"agent": "yardr-86nc-new", "pane": "w1:p3", "kind": "muse"}
	show(museStopped, muse)
	status("working", "muse's error has just been printed")
	later("w1:p3")
	status("idle", "muse's error has stood for stopStill")
	// A taken continuation makes the old error history even when the pane stands still.
	show(museStopped+"\n❯ continue\n◆ Work completed\n❯ ", muse)
	status("working", "muse took a continuation below its old error")
	if _, ok := h.stops["w1:p3"]; ok {
		later("w1:p3")
	}
	status("working", "muse's historical error has stood for stopStill")

	// The agy builder herdr kept calling working: its quota line ends
	// the pane, and once it has stood, the agent is idle, for the
	// dispatcher to raise session_harness_error over.
	const agy = `{"result":{"agent":{"agent":"agy","agent_status":"working"}}}`
	handle = map[string]any{"agent": "yardr-agy9-new", "pane": "w1:p4", "kind": "agy"}
	show(agyStopped, agy)
	status("working", "agy's quota has just been printed")
	later("w1:p4")
	status("idle", "agy's quota has stood for stopStill")
	// It gets going: the pane moves and the stop is forgotten.
	show("• Working on the review.\n", agy)
	status("working", "agy is going again")

	// A pane with no error at its end is never remembered.
	handle = map[string]any{"agent": "yardr-embp-new", "pane": "w1:p2", "kind": "kimi"}
	show(" ● Used Read (herdr.go) · 130 lines\n ⠋ Thinking 3s\n", hooks)
	status("working", "no error in the pane")
	handle = map[string]any{"agent": "yardr-86nc-new", "pane": "w1:p3", "kind": "muse"}
	show(" ◆ Thinking…\n", muse)
	status("working", "no error in muse's pane")
	if len(h.stops) != 0 {
		t.Fatalf("remembered of the pane: %v, want nothing", h.stops)
	}

	// Copilot draws a working footer while herdr says idle: a glyph that
	// pulses through four, the words of what the turn is at, and a hint, with
	// the model's name at the far end (read live, Copilot CLI 1.0.117, 30 Nov
	// 2026). The hint is the mark, so every frame reads as working, and no
	// screen without it does.
	const copilot = `{"result":{"agent":{"agent":"copilot","agent_status":"idle"}}}`
	handle = map[string]any{"agent": "copilot-new", "pane": "w1:p5", "kind": "copilot"}
	// footer is a last line as Copilot draws it in a pane 120 columns wide:
	// what it says at the left, the model's name at the far end.
	footer := func(left string) string {
		const model = "Copilot Fusion → MAI Code 2 Flash"
		return left + strings.Repeat(" ", 120-len([]rune(left))-len([]rune(model))) + model + "\n"
	}
	const idleFooter = " ← open sidebar · Interactive · Allow All · / commands · ? help · tab next tab"
	for _, c := range []struct{ name, pane, want string }{
		{"the glyph ○", footer(" ○ Working · 150 B ctrl+c interrupt"), "working"},
		{"the glyph ◎", footer(" ◎ Working · 4.3 KiB ctrl+c interrupt"), "working"},
		{"the glyph ◉", footer(" ◉ Working · 50 B ctrl+c interrupt"), "working"},
		{"the glyph ●", footer(" ● Working · 300 B ctrl+c interrupt"), "working"},
		{"before the first byte", footer(" ○ Working ctrl+c interrupt"), "working"},
		{"a tool running", footer(" ○ Running bash · 15s · 818 B ctrl+c interrupt"), "working"},
		{"waiting for background shells", footer(" ● Waiting for background shells · 33s · 2.5 KiB ctrl+c interrupt"), "working"},
		{"a retry", footer(" ◉ Retrying model request · 5s ctrl+c interrupt"), "working"},
		// A pane too narrow for the model's name draws none.
		{"a narrow pane", " ◎ Working · 1.0 KiB ctrl+c interrupt\n", "working"},
		{"the footer without the working mark", "  Copilot Fusion → MAI Code 2 Flash\n", "idle"},
		{"the idle footer", footer(idleFooter), "idle"},
		// Its first words are the hint's, but it is not the hint.
		{"after one ctrl+c", footer(" ctrl+c again to exit"), "idle"},
		{"a question Copilot asks", " ❯ red\n   blue\n ↑/↓ select · enter accept · ctrl+d decline · esc cancel\n" + strings.Repeat("─", 120) + "\n", "idle"},
		// The mark is looked for in the last line only.
		{"a working footer above the idle one", footer(" ◎ Working · 4.3 KiB ctrl+c interrupt") + footer(idleFooter), "idle"},
	} {
		show(c.pane, copilot)
		status(c.want, "Copilot's pane: "+c.name)
	}
}
