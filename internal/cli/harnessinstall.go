package cli

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"

	"github.com/spf13/cobra"

	"yardr.dev/yardr/internal/agents"
)

// harnessInstallCmd installs one pinned harness on this machine.
func (a *app) harnessInstallCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "install <kind>",
		Short: "Install a pinned harness on this machine",
		Args:  cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			h, ok := agents.Lookup(args[0])
			if !ok {
				return fmt.Errorf("%s is no harness kind", args[0])
			}
			home, err := os.UserHomeDir()
			if err != nil {
				return fmt.Errorf("find the home directory: %w", err)
			}
			if h.Fetch == nil {
				return fmt.Errorf("%s: yardr pins no file for %s/%s; see https://yardr.dev/docs/doctor", h.Label, runtime.GOOS, runtime.GOARCH)
			}
			d := h.Fetch.For(runtime.GOOS, runtime.GOARCH, home)
			if d == nil {
				return fmt.Errorf("%s: yardr pins no file for %s/%s; see https://yardr.dev/docs/doctor", h.Label, runtime.GOOS, runtime.GOARCH)
			}
			if fi, err := os.Lstat(d.Path); err == nil && fi.Mode().IsRegular() && fi.Mode()&0o111 != 0 {
				fmt.Fprintf(c.OutOrStdout(), "%s %s is installed at %s\n", h.Label, d.Version, tilde(d.Path))
				return nil
			}
			if p, err := exec.LookPath(args[0]); err == nil {
				fmt.Fprintf(c.OutOrStdout(), "%s %s is installed at %s\n", h.Label, d.Version, tilde(p))
				return nil
			}
			if _, err := installDownload(c.Context(), fetchHTTP, d); err != nil {
				return fmt.Errorf("%s was not installed: %w; nothing of it was kept", h.Label, err)
			}
			fmt.Fprintf(c.OutOrStdout(), "%s %s installed at %s\n", h.Label, d.Version, tilde(d.Path))
			return nil
		},
	}
}
