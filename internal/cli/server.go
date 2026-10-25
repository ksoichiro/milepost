package cli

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
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/ksoichiro/fuda/internal/config"
	"github.com/ksoichiro/fuda/internal/refine"
	"github.com/ksoichiro/fuda/internal/server"
	"github.com/ksoichiro/fuda/internal/store"
	"github.com/ksoichiro/fuda/internal/webui"
)

func newServerCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{Use: "server", Short: "Run or check the fuda server"}
	cmd.AddCommand(newServerRunCmd(), newServerStatusCmd(a))
	return cmd
}

func newServerRunCmd() *cobra.Command {
	var listen, dataDir string
	cmd := &cobra.Command{
		Use:         "run",
		Short:       "Run the fuda server",
		Args:        cobra.NoArgs,
		Annotations: map[string]string{noClientAnnotation: "true"},
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := config.Load()
			if err != nil {
				return err
			}
			if cmd.Flags().Changed("listen") {
				cfg.Listen = listen
			}
			if cmd.Flags().Changed("data-dir") {
				cfg.DataDir = dataDir
			}
			return runServer(cmd, cfg)
		},
	}
	cmd.Flags().StringVar(&listen, "listen", "", "address to listen on (env FUDA_LISTEN)")
	cmd.Flags().StringVar(&dataDir, "data-dir", "", "data directory (env FUDA_DATA_DIR)")
	return cmd
}

func runServer(cmd *cobra.Command, cfg config.Config) error {
	if err := os.MkdirAll(cfg.DataDir, 0o755); err != nil {
		return fmt.Errorf("create data dir: %w", err)
	}
	sigCtx, stop := signal.NotifyContext(ctx(cmd), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	st, err := store.Open(sigCtx, cfg.DBPath())
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()

	manager := newRefineManager(st, cfg.Refine)
	defer manager.Close()
	if err := manager.Recover(sigCtx); err != nil {
		return fmt.Errorf("recover refinements: %w", err)
	}

	opts := server.Options{
		Version:        Version,
		Token:          cfg.Token,
		BackupDir:      filepath.Join(cfg.DataDir, "backups"),
		MCPAllowRemote: cfg.MCPRemote,
		Refine:         manager,
	}
	if f, ok := webui.FS(); ok {
		opts.Static = f
	}
	handler := server.New(st, opts)
	srv := &http.Server{Addr: cfg.Listen, Handler: handler, ReadHeaderTimeout: 10 * time.Second}

	errCh := make(chan error, 1)
	go func() { errCh <- srv.ListenAndServe() }()
	slog.Info("fuda server started", "listen", cfg.Listen, "data_dir", cfg.DataDir)

	select {
	case err := <-errCh:
		return err
	case <-sigCtx.Done():
	}
	slog.Info("shutting down")
	shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutCtx); err != nil {
		return err
	}
	if err := <-errCh; err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// newRefineManager builds the refine manager. A missing claude binary is not
// fatal: the manager reports the reason through the status endpoint instead.
func newRefineManager(st *store.Store, rc config.Refine) *refine.Manager {
	home, _ := os.UserHomeDir()
	path, err := refine.Resolve(rc.ClaudePath, exec.LookPath, home)
	reason := ""
	if err != nil {
		reason = err.Error()
		path = ""
		slog.Warn("refine is unavailable", "reason", reason)
	}
	return refine.NewManager(st,
		&refine.ClaudeRunner{Path: path, Timeout: time.Duration(rc.Timeout)},
		refine.Config{ClaudePath: path, Timeout: time.Duration(rc.Timeout), MaxConcurrent: rc.MaxConcurrent, Language: rc.Language},
		reason)
}

func newServerStatusCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Check that the server is reachable",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			h, err := a.client.Health(ctx(cmd))
			if err != nil {
				return fmt.Errorf("server at %s: %w", a.url, err)
			}
			if a.json {
				return printJSON(cmd.OutOrStdout(), h)
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "ok %s at %s\n", h.Version, a.url)
			return err
		},
	}
}
