package cli

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/ksoichiro/milepost/internal/config"
)

func newConfigCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "config", Short: "Inspect the configuration"}
	cmd.AddCommand(newConfigCheckCmd(), newConfigRequireLocalCmd())
	return cmd
}

// newConfigCheckCmd is the strict counterpart of config.Load, which only warns
// about unknown keys so that an older binary still starts on a newer file. It
// runs from the build about to be installed (make deploy, the updater), so a
// typo is caught before the swap, not by a server that quietly ignores it.
func newConfigCheckCmd() *cobra.Command {
	return &cobra.Command{
		Use:         "check",
		Short:       "Fail if the config file has a syntax error, a bad value or an unknown key",
		Args:        cobra.NoArgs,
		Annotations: map[string]string{noClientAnnotation: "true"},
		RunE: func(cmd *cobra.Command, _ []string) error {
			path, unknown, warnings, err := config.Check()
			if err != nil {
				return err
			}
			for _, w := range warnings {
				_, _ = fmt.Fprintln(cmd.ErrOrStderr(), "warning: "+w)
			}
			if len(unknown) > 0 {
				return fmt.Errorf("%s: unknown keys: %v", path, unknown)
			}
			_, _ = fmt.Fprintln(cmd.OutOrStdout(), "config ok")
			return nil
		},
	}
}

// newConfigRequireLocalCmd guards the make targets that back up through the
// configured URL and then restart the launchd agent of this machine. With the
// server elsewhere those are two different servers. It needs only the URL, so it
// neither runs token_command nor fails on an unknown key: it must not stop
// make deploy-nobackup from recovering a server.
func newConfigRequireLocalCmd() *cobra.Command {
	return &cobra.Command{
		Use:         "require-local",
		Short:       "Fail if the configured server URL is not on this machine",
		Args:        cobra.NoArgs,
		Annotations: map[string]string{noClientAnnotation: "true"},
		RunE: func(*cobra.Command, []string) error {
			cfg, err := config.LoadWithoutToken()
			if err != nil {
				return err
			}
			if !cfg.LocalURL() {
				return fmt.Errorf("the configured server %s is not on this machine: update a VPS with `make deploy-vps VPS=<ssh host>`, "+
					"or set MILEPOST_URL=http://127.0.0.1:3832 to deploy the server of this machine", cfg.URL)
			}
			return nil
		},
	}
}
