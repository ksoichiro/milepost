package cli

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/ksoichiro/milepost"
	"github.com/ksoichiro/milepost/internal/client"
	"github.com/ksoichiro/milepost/internal/config"
	"github.com/ksoichiro/milepost/internal/server"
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

// updateService returns what runs the production server on this system.
func updateService(goos, home string, c config.Updater) updater.Service {
	if goos != "darwin" {
		return updater.Systemd{Unit: "milepost.service"}
	}
	plist, label, updaterLabel := updaterAgents(home, c)
	return updater.Launchd{Plist: plist, Label: label, UpdaterLabel: updaterLabel, UID: os.Getuid(),
		LogFile: filepath.Join(home, "Library", "Logs", "milepost.log")}
}

// updateStateDir holds the lock and the database from before the last update.
// scripts/vps-remote.sh has the same path.
func updateStateDir(home string) string {
	base := os.Getenv("XDG_STATE_HOME")
	if base == "" {
		base = filepath.Join(home, ".local", "state")
	}
	return filepath.Join(base, "milepost")
}

// updaterOptions describes the update to the server, nil when it is off.
func updaterOptions(cfg config.Config) *server.UpdaterOptions {
	if !cfg.Updater.Enabled {
		return nil
	}
	o := &server.UpdaterOptions{Dir: cfg.UpdaterDir(), Source: updater.PublishedBuilds(),
		Commit: Commit, Clean: isClean(), Sequence: sequence(), ServiceManager: server.ManagerSystemd}
	home, err := os.UserHomeDir()
	if err != nil {
		slog.Warn("the service files cannot be compared", "err", err)
	}
	if runtime.GOOS == "darwin" {
		o.ServiceManager = server.ManagerLaunchd
	}
	o.ServiceFilesChanged = func() (bool, error) {
		if home == "" {
			return false, nil
		}
		if runtime.GOOS != "darwin" {
			return milepost.SystemdUnitsChanged(filepath.Join(home, ".config", "systemd", "user"))
		}
		bin, err := os.Executable()
		if err != nil {
			return false, err
		}
		plist, label, _ := updaterAgents(home, cfg.Updater)
		return milepost.PlistsChanged(filepath.Dir(plist), filepath.Dir(bin), label)
	}
	return o
}

func newUpdaterCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "updater", Short: "Update the milepost server when the web UI asks for it"}
	cmd.AddCommand(
		newUpdaterRunCmd("run", "Wait for update requests from the web UI and run them (launchd)",
			func(ctx context.Context, u *updater.Updater) { updater.Loop(ctx, u, 2*time.Second) },
			errors.New("updater.enabled (env MILEPOST_UPDATER_ENABLED) is not true")),
		newUpdaterRunCmd("once", "Run the update request that is waiting, if any, and exit (systemd)", updater.Once,
			// Its unit is always installed and runs at each boot. It must not show as
			// failed where the update is off.
			nil),
	)
	return cmd
}

// newUpdaterRunCmd is the entry point of the updater's own process. It is
// not a client command: it must work while the server is down. An update that
// fails is not an error of the command: the web UI shows it. whenOff is the
// result without updater.enabled.
func newUpdaterRunCmd(use, short string, serve func(context.Context, *updater.Updater), whenOff error) *cobra.Command {
	return &cobra.Command{
		Use:         use,
		Short:       short,
		Args:        cobra.NoArgs,
		Annotations: map[string]string{noClientAnnotation: "true"},
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := config.Load()
			if err != nil {
				return err
			}
			if !cfg.Updater.Enabled {
				return whenOff
			}
			bin, err := os.Executable()
			if err != nil {
				return err
			}
			home, err := os.UserHomeDir()
			if err != nil {
				return err
			}
			health := func(ctx context.Context) (string, error) {
				ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
				defer cancel()
				h, err := client.New(cfg.URL, "updater", cfg.Token).Health(ctx)
				if err != nil {
					return "", err
				}
				return h.Version, nil
			}
			state := updateStateDir(home)
			u := updater.New(updater.Config{
				StateDir: cfg.UpdaterDir(), DBPath: cfg.DBPath(), BinaryPath: bin,
				PreUpdateDB: filepath.Join(state, "pre-update.db"), LockPath: filepath.Join(state, "update.lock"),
				Source: updater.PublishedBuilds(), Service: updateService(runtime.GOOS, home, cfg.Updater),
				MigrationPID: func() int { return store.MigrationPID(cfg.DBPath()) },
				Health:       health, SmokeStart: updater.Smoke, PATH: cfg.Updater.Path,
			})
			sigCtx, stop := notifyContext(ctx(cmd), os.Interrupt, syscall.SIGTERM)
			defer stop()
			_, _ = fmt.Fprintln(cmd.ErrOrStderr(), "milepost updater started, state dir", cfg.UpdaterDir())
			serve(sigCtx, u)
			return nil
		},
	}
}
