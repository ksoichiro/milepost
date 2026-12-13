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
	"github.com/ksoichiro/milepost/internal/updater"
)

// legacyLabel is the label of the server agent from before the rename to
// milepost.
const legacyLabel = "com.ksoichiro.fuda"

// updaterAgents returns the production plist, its label and the updater's
// label. The label is Updater.Label, except that an install whose agents are
// still registered under the old name (a plist for legacyLabel and none for the
// new label) keeps working until the owner registers them again.
func updaterAgents(home string, c config.Updater) (plist, label, updaterLabel string) {
	label = c.Label
	if label == "" {
		label = config.DefaultLaunchdLabel
	}
	plist = c.Plist
	if plist == "" {
		agents := filepath.Join(home, "Library", "LaunchAgents")
		plist = filepath.Join(agents, label+".plist")
		if _, err := os.Stat(plist); err != nil {
			if old := filepath.Join(agents, legacyLabel+".plist"); fileExists(old) {
				plist, label = old, legacyLabel
			}
		}
	}
	return plist, label, label + "-updater"
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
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
				Health: health, SmokeStart: updater.Smoke, PATH: cfg.Updater.Path,
			})
			sigCtx, stop := notifyContext(ctx(cmd), os.Interrupt, syscall.SIGTERM)
			defer stop()
			_, _ = fmt.Fprintln(cmd.ErrOrStderr(), "milepost updater started, state dir", cfg.UpdaterDir())
			updater.Loop(sigCtx, u, 2*time.Second)
			return nil
		},
	}
}
