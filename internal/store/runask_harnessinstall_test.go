package store

import (
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// A harness install card names its pinned version, machine and path, weighs
// the download as code, and cannot approve after its archive member changes.
func TestRunAskHarnessInstallCardAndPinStale(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", t.TempDir())
	y, _ := runYard(t)
	key := runtime.GOOS + "/" + runtime.GOARCH
	var pin *Fetch
	for i := range y.Store.cat.Harnesses {
		if y.Store.cat.Harnesses[i].Kind == "codex" {
			y.Store.cat.Harnesses[i].Fetch = &Fetch{
				Version: "0.162.1",
				Path:    "~/.local/bin/codex",
				Targets: map[string]FetchFile{key: {
					URL: "https://downloads.example.test/codex.tar.gz", SHA256: strings.Repeat("a", 64), Size: 1024, Member: "codex",
				}},
			}
			pin = y.Store.cat.Harnesses[i].Fetch
			break
		}
	}
	if pin == nil {
		t.Fatal("the test catalogue has no Codex harness")
	}
	seq := y.ask(t, listAsk("mckean", "harness", "install", "codex"), "mckean")
	card := y.asked(t, seq)
	if card.Ask.Run == nil || card.Ask.Run.Command() != "yardr harness install codex" {
		t.Fatalf("install card command = %+v", card.Ask.Run)
	}
	if classes := weightClasses(card.Ask.Weight); len(classes) != 1 || classes[0] != WeightCode || !StrongWeight(card.Ask.Weight) {
		t.Fatalf("install card weighs %v, want strong code", card.Ask.Weight)
	}
	joined := strings.Join(card.Ask.Run.Does, "\n")
	for _, want := range []string{"Codex 0.162.1", runtime.GOOS + "/" + runtime.GOARCH, filepath.Join(home, ".local", "bin", "codex"), "no shell"} {
		if !strings.Contains(joined, want) {
			t.Errorf("install card says nothing of %q:\n%s", want, joined)
		}
	}

	pin.Targets[key] = FetchFile{
		URL: "https://downloads.example.test/codex.tar.gz", SHA256: strings.Repeat("a", 64), Size: 1024, Member: "different-member",
	}
	if _, err := y.ApproveAsk(y.ctx, y.bead, seq, "mckean", true, nil); err == nil || !strings.Contains(err.Error(), "pinned harness file") {
		t.Fatalf("ApproveAsk after the pinned member changed = %v, want a changed-pin refusal", err)
	}
	if after := y.asked(t, seq); after.State != AskOpen {
		t.Fatalf("the install card is %s after stale approval, want open", after.State)
	}
}
