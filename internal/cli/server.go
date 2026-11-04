package cli

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/ksoichiro/fuda/internal/agent/images"
	"github.com/ksoichiro/fuda/internal/autoresume"
	"github.com/ksoichiro/fuda/internal/autostart"
	"github.com/ksoichiro/fuda/internal/config"
	"github.com/ksoichiro/fuda/internal/model"
	"github.com/ksoichiro/fuda/internal/paseo"
	"github.com/ksoichiro/fuda/internal/prwatch"
	"github.com/ksoichiro/fuda/internal/push"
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
	var listen, dataDir, basePath, instanceLabel string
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
			if err := applyServerFlags(cmd, &cfg); err != nil {
				return err
			}
			return runServer(cmd, cfg)
		},
	}
	cmd.Flags().StringVar(&listen, "listen", "", "address to listen on (env FUDA_LISTEN)")
	cmd.Flags().StringVar(&dataDir, "data-dir", "", "data directory (env FUDA_DATA_DIR)")
	cmd.Flags().StringVar(&basePath, "base-path", "", "URL prefix to serve under, e.g. /pv/ (env FUDA_BASE_PATH)")
	cmd.Flags().StringVar(&instanceLabel, "instance-label", "", "label shown in the web UI (env FUDA_INSTANCE_LABEL)")
	return cmd
}

// applyServerFlags lets --base-path and --instance-label override the config
// and environment, normalizing the base path like Load does.
func applyServerFlags(cmd *cobra.Command, cfg *config.Config) error {
	if cmd.Flags().Changed("base-path") {
		v, _ := cmd.Flags().GetString("base-path")
		bp, err := config.NormalizeBasePath(v)
		if err != nil {
			return fmt.Errorf("--base-path: %w", err)
		}
		cfg.BasePath = bp
	}
	if cmd.Flags().Changed("instance-label") {
		cfg.InstanceLabel, _ = cmd.Flags().GetString("instance-label")
	}
	return nil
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

	// The notifier must exist before any agent session can raise attention, and
	// its keys must be stored before the server hands out the public key.
	notifier, err := push.New(sigCtx, st, cfg.Push.Subject)
	if err != nil {
		return fmt.Errorf("web push: %w", err)
	}
	st.SetAgentNotifier(notifier.Enqueue)
	st.SetRefineNotifier(notifier.EnqueueRefine)
	go notifier.Run(sigCtx)

	manager := newRefineManager(st, cfg.Refine, cfg.Agent)
	defer manager.Close()
	if err := manager.Recover(sigCtx); err != nil {
		return fmt.Errorf("recover refinements: %w", err)
	}

	// Persisted on every start so task reads show the right resume time at once.
	if err := st.SetAgentAutoResumeDefault(cfg.Agent.AutoResume); err != nil {
		return fmt.Errorf("set auto resume default: %w", err)
	}

	// One client for finishing tasks and, from the watcher, checking PRs.
	gh := newGitHub(cfg)
	runner, paseoReason := newPaseoRunner(cfg.Paseo)
	agentMgr, agentReason, err := newAgentManager(st, cfg, gh)
	if err != nil {
		return err
	}
	// A finish job runs in this process, so one still running was cut off by
	// the restart. Mark it before the server takes requests.
	if n, err := st.FailRunningAgentJobs(sigCtx, "interrupted by a server restart"); err != nil {
		slog.Error("fail interrupted agent jobs", "err", err)
	} else if n > 0 {
		slog.Info("marked interrupted agent jobs failed", "count", n)
	}
	// Hosts that vanished while the server was down are marked once now, then
	// every 30 seconds.
	if err := agentMgr.Sweep(sigCtx); err != nil {
		slog.Error("sweep agent sessions", "err", err)
	}
	go agentMgr.RunSweeper(sigCtx, 30*time.Second)
	watcher := prwatch.New(sigCtx, st, gh, time.Now)
	// The stub GitHub has nothing to rerun and stub agents nothing to fix.
	if !cfg.Agent.Stub && agentMgr != nil {
		watcher.EnableReactions(agentMgr, gh)
	}
	go watcher.Run(prwatch.Interval)
	go agentMgr.RunFileCleaner(sigCtx, time.Hour)
	hasToken := cfg.Token != ""
	agentUnavailable := func() string {
		return server.AgentUnavailableReason(hasToken, cfg.Agent.Stub, agentMgr != nil, agentReason)
	}
	sched := autostart.New(st, agentMgr, agentUnavailable, time.Now)
	go sched.Run(sigCtx, time.Minute)
	// A nil *Manager in the interface would not be nil, so pass a nil interface.
	// The manager treats every session as having a live host for hostStaleAfter
	// (60 s) after a start and sweeps every 30 s, so wait for one sweep past it.
	const resumeStartDelay = 90 * time.Second
	var resumeSender autoresume.Sender
	if agentMgr != nil {
		resumeSender = agentMgr
	}
	go autoresume.New(st, resumeSender, agentUnavailable, time.Now).Run(sigCtx, resumeStartDelay, time.Minute)
	// Recover has already marked runs cut off by the last shutdown, so the loop
	// never sees them as candidates.
	go refine.NewAutoStarter(st, manager, manager.AutoStartDelay, manager.AutoStartLimit, time.Now).Run(sigCtx, 30*time.Second)
	opts := server.Options{
		Version:        Version,
		Token:          cfg.Token,
		BackupDir:      filepath.Join(cfg.DataDir, "backups"),
		MCPAllowRemote: cfg.MCPRemote,
		Refine:         manager,
		Paseo:          runner,
		PaseoReason:    paseoReason,
		Agent:          agentMgr,
		AgentReason:    agentReason,
		AgentStub:      cfg.Agent.Stub,
		PRWatch:        watcher,
		PushPublicKey:  notifier.PublicKey(),
		AutoStart:      sched,
		BasePath:       cfg.BasePath,
		InstanceLabel:  cfg.InstanceLabel,
		TaskImages:     images.NewTaskStore(cfg.DataDir),
	}
	if f, ok := webui.FS(); ok {
		opts.Static = f
	}
	handler := server.New(st, opts)
	// BaseContext ends open streams (SSE) when a signal arrives, so Shutdown
	// does not wait for them until its deadline.
	srv := &http.Server{Addr: cfg.Listen, Handler: handler, ReadHeaderTimeout: 10 * time.Second,
		BaseContext: func(net.Listener) context.Context { return sigCtx }}

	errCh := make(chan error, 1)
	go func() { errCh <- srv.ListenAndServe() }()
	slog.Info("fuda server started", "version", Version, "listen", cfg.Listen, "data_dir", cfg.DataDir, "base_path", cfg.BasePath)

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

// newRefineManager builds the refine manager. A missing CLI binary is not
// fatal: the manager reports the reason through the status endpoint instead.
func newRefineManager(st *store.Store, rc config.Refine, ac config.Agent) *refine.Manager {
	home, _ := os.UserHomeDir()
	timeout := time.Duration(rc.Timeout)
	var (
		path   string
		err    error
		runner refine.Runner
	)
	if rc.Backend == model.RefineBackendCodex {
		path, err = refine.ResolveCodex(rc.CodexPath, exec.LookPath, home)
		runner = &refine.CodexRunner{Path: path, Timeout: timeout}
	} else {
		path, err = refine.Resolve(rc.ClaudePath, exec.LookPath, home)
		runner = &refine.ClaudeRunner{Path: path, Timeout: timeout}
	}
	reason := ""
	if err != nil {
		reason = err.Error()
		path = ""
		slog.Warn("refine is unavailable", "reason", reason)
	}
	return refine.NewManager(st, runner,
		refine.Config{ClaudePath: path, Backend: rc.Backend, Timeout: timeout, MaxConcurrent: rc.MaxConcurrent, Language: rc.Language, Model: rc.Model, CheckModel: rc.CheckModel, AutoStartDelay: time.Duration(rc.AutoStartDelay), AutoStartLimit: rc.AutoStartLimit,
			AgentDefaults: model.AgentDefaults{Model: ac.Model, Effort: ac.Effort, Mode: ac.Mode}, AgentAutoResume: ac.AutoResume},
		reason)
}

// newPaseoRunner resolves the paseo binary. A missing binary is not fatal: the
// runner is nil and the reason is reported through the status endpoint.
func newPaseoRunner(pc config.Paseo) (paseo.Runner, string) {
	path, err := paseo.Resolve(pc.Path, exec.LookPath)
	if err != nil {
		slog.Warn("paseo is unavailable", "reason", err.Error())
		// A nil interface, not a nil *paseo.CLI, so the server sees no runner.
		return nil, err.Error()
	}
	return paseo.NewCLI(path), ""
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
