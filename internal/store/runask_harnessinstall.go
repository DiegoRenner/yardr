package store

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
)

// harnessInstallUse names the carried harness install command.
const harnessInstallUse = "yardr harness install <kind>"

func init() {
	runList = append(runList, runCommand{
		words:       []string{"harness", "install"},
		use:         harnessInstallUse,
		description: "Install a pinned harness on the yard's machine",
		parse:       parseHarnessInstall,
		card:        (*wtx).harnessInstallCard,
		stale:       (*wtx).harnessInstallStale,
		weigh:       harnessInstallWeight,
		run:         runHarnessInstall,
	})
}

func parseHarnessInstall(rest []string) ([]string, error) {
	if len(rest) != 1 {
		return nil, fmt.Errorf("--run takes %s: one harness kind, not %d words", harnessInstallUse, len(rest))
	}
	return []string{rest[0]}, nil
}

func (w *wtx) harnessInstallDownload(kind string) (*Download, error) {
	h := w.catalogue().of(kind)
	if h == nil {
		return nil, fmt.Errorf("unknown harness kind %q", kind)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, fmt.Errorf("find the home directory: %w", err)
	}
	if h.Fetch == nil {
		return nil, fmt.Errorf("%s: yardr pins no file for %s/%s; see https://yardr.dev/docs/doctor", h.Label, runtime.GOOS, runtime.GOARCH)
	}
	d := h.Fetch.For(runtime.GOOS, runtime.GOARCH, home)
	if d == nil {
		return nil, fmt.Errorf("%s: yardr pins no file for %s/%s; see https://yardr.dev/docs/doctor", h.Label, runtime.GOOS, runtime.GOARCH)
	}
	if fi, err := os.Lstat(d.Path); err == nil && fi.Mode().IsRegular() && fi.Mode()&0o111 != 0 {
		return nil, fmt.Errorf("%s %s is installed already at %s", h.Label, d.Version, d.Path)
	}
	if p, err := exec.LookPath(kind); err == nil {
		return nil, fmt.Errorf("%s %s is installed already at %s", h.Label, d.Version, p)
	}
	return d, nil
}

func (w *wtx) harnessInstallCard(argv []string, asking bool) (AskRun, error) {
	d, err := w.harnessInstallDownload(argv[2])
	if err != nil {
		return AskRun{}, err
	}
	h := w.catalogue().of(argv[2])
	seen := fmt.Sprintf("%q|%q|%q|%q|%d|%q|%q|%q", h.Label, d.Version, d.URL, d.SHA256, d.Size, d.Path, d.Member, d.Run)
	return AskRun{
		Argv: argv,
		Does: []string{
			fmt.Sprintf("Install %s %s on %s/%s at %s.", h.Label, d.Version, runtime.GOOS, runtime.GOARCH, d.Path),
			"Download only yardr's pinned file, check its size and sha256, and run no shell.",
		},
		Seen: map[string]string{"harness install " + argv[2]: seen},
	}, nil
}

func (w *wtx) harnessInstallStale(seq uint64, was, now AskRun) error {
	key := "harness install " + was.Argv[2]
	if was.Seen[key] != now.Seen[key] {
		return fmt.Errorf("ask %d was written for another pinned harness file: it changed since. %s", seq, nothingRan)
	}
	return staleCard(seq, was, now)
}

func harnessInstallWeight(_ *wtx, run AskRun) ([]AskWeight, error) {
	kind := run.Argv[2]
	return []AskWeight{weighs(WeightCode, fmt.Sprintf("the pinned download and install of %s on this yard's machine, no shell", kind))}, nil
}

func runHarnessInstall(ctx context.Context, w *wtx, argv []string, actor string, by *approvedOn) (string, error) {
	if _, err := w.harnessInstallDownload(argv[2]); err != nil {
		return "", err
	}
	exe, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("find yardr: %w", err)
	}
	cmd := exec.CommandContext(ctx, exe, "harness", "install", argv[2])
	cmd.Env = append(os.Environ(), "YARDR_HOME="+w.storeHome())
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("harness install %s failed: %s", argv[2], strings.TrimSpace(string(out)))
	}
	return strings.TrimSpace(string(out)), nil
}

func (w *wtx) storeHome() string {
	if w.store == nil {
		return ""
	}
	return w.store.home
}
