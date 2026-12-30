package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/ksoichiro/milepost/internal/client"
	"github.com/ksoichiro/milepost/internal/config"
	"github.com/ksoichiro/milepost/internal/store"
	"github.com/ksoichiro/milepost/internal/updater"
)

// updaterAgents returns the production plist, its label and the updater's
// label.
func updaterAgents(home string, c config.Updater) (plist, label, updaterLabel string) {
	label = c.Label
	if label == "" {
		label = config.DefaultLaunchdLabel
	}
	plist = c.Plist
	if plist == "" {
		plist = filepath.Join(home, "Library", "LaunchAgents", label+".plist")
	}
	return plist, label, label + "-updater"
}

func newUpdaterCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "updater", Short: "Run the agent that updates the milepost server from the web UI"}
	cmd.AddCommand(newUpdaterRunCmd())
	return cmd
}

// newUpdaterRunCmd is the entry point of the updater's launchd agent. It is
// not a client command: it must work while the server is down.
func newUpdaterRunCmd() *cobra.Command {
	return &cobra.Command{
		Use:         "run",
		Short:       "Wait for update requests from the web UI and run them",
		Args:        cobra.NoArgs,
		Annotations: map[string]string{noClientAnnotation: "true"},
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := config.Load()
			if err != nil {
				return err
			}
			if cfg.Updater.RepoPath == "" {
				return errors.New("updater.repo_path (env MILEPOST_UPDATER_REPO_PATH) is not set")
			}
			bin, err := os.Executable()
			if err != nil {
				return err
			}
			home, err := os.UserHomeDir()
			if err != nil {
				return err
			}
			plist, label, updaterLabel := updaterAgents(home, cfg.Updater)
			health := func(ctx context.Context) (string, error) {
				ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
				defer cancel()
				h, err := client.New(cfg.URL, "updater", cfg.Token).Health(ctx)
				if err != nil {
					return "", err
				}
				return h.Version, nil
			}
			u := updater.New(updater.Config{
				StateDir: cfg.UpdaterDir(), RepoPath: cfg.Updater.RepoPath, BinaryPath: bin,
				Plist: plist, Label: label, UpdaterLabel: updaterLabel, UID: os.Getuid(),
				MigrationPID: func() int { return store.MigrationPID(cfg.DBPath()) },
				Health:       health, SmokeStart: updater.Smoke, PATH: cfg.Updater.Path,
			})
			sigCtx, stop := notifyContext(ctx(cmd), os.Interrupt, syscall.SIGTERM)
			defer stop()
			_, _ = fmt.Fprintln(cmd.ErrOrStderr(), "milepost updater started, state dir", cfg.UpdaterDir())
			updater.Loop(sigCtx, u, 2*time.Second)
			return nil
		},
	}
}
