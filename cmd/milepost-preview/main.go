// Command milepost-preview runs per-worktree preview servers next to production.
// It is developer tooling and deliberately separate from the milepost binary.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/ksoichiro/milepost/internal/preview"
)

func main() {
	// Cancelling on SIGINT/SIGTERM lets `start` run its cleanup (kill the
	// child, drop a fresh data dir) instead of orphaning a setsid'd server.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := newRoot().ExecuteContext(ctx); err != nil {
		stop()
		os.Exit(1)
	}
}

func newRoot() *cobra.Command {
	root := &cobra.Command{
		Use:           "milepost-preview",
		Short:         "Run a milepost preview server per git worktree",
		SilenceUsage:  true,
		SilenceErrors: false,
	}
	root.AddCommand(startCmd(), stopCmd(), listCmd(), proxyCmd())
	return root
}

func git(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %w", strings.Join(args, " "), err)
	}
	return strings.TrimSpace(string(out)), nil
}

func currentWorktree() (string, error) {
	return git("", "rev-parse", "--show-toplevel")
}

// previewBinary returns the worktree's own build, which the preview runs.
func previewBinary(wt string) (string, error) {
	bin := filepath.Join(wt, "bin", "milepost")
	if _, err := os.Stat(bin); err != nil {
		return "", fmt.Errorf("%s not found, run 'make build' first", bin)
	}
	return bin, nil
}

func startCmd() *cobra.Command {
	var reset bool
	var task string
	cmd := &cobra.Command{
		Use:   "start",
		Short: "Start (or restart) the preview for the current worktree",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			wt, err := currentWorktree()
			if err != nil {
				return err
			}
			commit, err := git(wt, "rev-parse", "--short", "HEAD")
			if err != nil {
				return err
			}
			bin, err := previewBinary(wt)
			if err != nil {
				return err
			}
			// Only an explicit --task changes the task, so a rerun keeps it.
			var taskOpt *string
			if cmd.Flags().Changed("task") {
				taskOpt = &task
			}
			reg := preview.DefaultRegistry()
			e, err := preview.Start(cmd.Context(), preview.StartOptions{
				Registry: reg,
				Worktree: wt,
				Binary:   bin,
				Commit:   commit,
				Reset:    reset,
				Task:     taskOpt,
				Seed: func(ctx context.Context, url string, env []string) error {
					c := exec.CommandContext(ctx, filepath.Join(wt, "scripts", "seed.sh"), url)
					c.Dir = wt
					c.Env = env
					c.Stdout = cmd.ErrOrStderr()
					c.Stderr = cmd.ErrOrStderr()
					return c.Run()
				},
			})
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if preview.Origin(reg) == "" {
				_, _ = fmt.Fprintln(out, "No public origin configured (set MILEPOST_PREVIEW_ORIGIN or write it to "+filepath.Join(reg.Root, "origin")+"), so this URL works only on this machine:")
			}
			_, _ = fmt.Fprintln(out, preview.PublicURL(reg, e))
			return nil
		},
	}
	cmd.Flags().BoolVar(&reset, "reset", false, "wipe the preview's data and seed it again")
	cmd.Flags().StringVar(&task, "task", "", "milepost task ID to show next to the name (kept on later starts, \"\" clears it)")
	return cmd
}

func stopCmd() *cobra.Command {
	var purge bool
	cmd := &cobra.Command{
		Use:   "stop [name]",
		Short: "Stop a preview (default: the current worktree's)",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			var name string
			if len(args) == 1 {
				name = args[0]
			} else {
				wt, err := currentWorktree()
				if err != nil {
					return err
				}
				if name, err = preview.Name(wt); err != nil {
					return err
				}
			}
			err := preview.StopPreview(preview.DefaultRegistry(), name, purge)
			if errors.Is(err, preview.ErrNoPreview) {
				return fmt.Errorf("no preview named %q", name)
			}
			return err
		},
	}
	cmd.Flags().BoolVar(&purge, "purge", false, "also delete the preview's data, config, and log")
	return cmd
}

func listCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List previews",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			reg := preview.DefaultRegistry()
			entries, err := reg.List()
			if err != nil {
				return err
			}
			w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 4, 2, ' ', 0)
			for _, e := range entries {
				state := "stopped"
				if e.Running() {
					state = "running"
				}
				task := e.Task
				if task == "" {
					task = "-"
				}
				_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", e.Name, task, state, e.Worktree, preview.PublicURL(reg, e))
			}
			return w.Flush()
		},
	}
}

func proxyCmd() *cobra.Command {
	var listen string
	cmd := &cobra.Command{
		Use:   "proxy",
		Short: "Route /<name>/ to the matching preview server and sweep removed worktrees",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, stop := signal.NotifyContext(cmd.Context(), syscall.SIGINT, syscall.SIGTERM)
			defer stop()

			p := &preview.Proxy{Registry: preview.DefaultRegistry()}
			go p.RunSweeper(ctx, time.Minute)

			srv := &http.Server{Addr: listen, Handler: p, ReadHeaderTimeout: 10 * time.Second}
			errc := make(chan error, 1)
			go func() { errc <- srv.ListenAndServe() }()
			slog.Info("milepost-preview proxy listening", "addr", listen)
			select {
			case err := <-errc:
				return err
			case <-ctx.Done():
			}
			shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			return srv.Shutdown(shutCtx)
		},
	}
	cmd.Flags().StringVar(&listen, "listen", "127.0.0.1:3833", "address to listen on")
	return cmd
}
