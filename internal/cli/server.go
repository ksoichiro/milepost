package cli

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/ksoichiro/milepost/internal/agent"
	"github.com/ksoichiro/milepost/internal/agent/images"
	"github.com/ksoichiro/milepost/internal/autoresume"
	"github.com/ksoichiro/milepost/internal/autostart"
	"github.com/ksoichiro/milepost/internal/backupprune"
	"github.com/ksoichiro/milepost/internal/binaries"
	"github.com/ksoichiro/milepost/internal/config"
	"github.com/ksoichiro/milepost/internal/gitenv"
	"github.com/ksoichiro/milepost/internal/mcpoauth"
	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/prwatch"
	"github.com/ksoichiro/milepost/internal/push"
	"github.com/ksoichiro/milepost/internal/refine"
	"github.com/ksoichiro/milepost/internal/repos"
	"github.com/ksoichiro/milepost/internal/runner"
	"github.com/ksoichiro/milepost/internal/schedule"
	"github.com/ksoichiro/milepost/internal/server"
	"github.com/ksoichiro/milepost/internal/store"
	"github.com/ksoichiro/milepost/internal/usageprobe"
	"github.com/ksoichiro/milepost/internal/webui"
)

func newServerCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{Use: "server", Short: "Run or check the milepost server"}
	cmd.AddCommand(newServerRunCmd(), newServerStatusCmd(a))
	return cmd
}

func newServerRunCmd() *cobra.Command {
	var listen, dataDir, basePath, instanceLabel string
	cmd := &cobra.Command{
		Use:         "run",
		Short:       "Run the milepost server",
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
	cmd.Flags().StringVar(&listen, "listen", "", "address to listen on (env MILEPOST_LISTEN)")
	cmd.Flags().StringVar(&dataDir, "data-dir", "", "data directory (env MILEPOST_DATA_DIR)")
	cmd.Flags().StringVar(&basePath, "base-path", "", "URL prefix to serve under, e.g. /pv/ (env MILEPOST_BASE_PATH)")
	cmd.Flags().StringVar(&instanceLabel, "instance-label", "", "label shown in the web UI (env MILEPOST_INSTANCE_LABEL)")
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

// failInterruptedAgentJobs marks the jobs still running as failed. It runs
// before the server takes requests, so none of them can be a live one.
func failInterruptedAgentJobs(ctx context.Context, st *store.Store) {
	if n, err := st.FailRunningAgentJobs(ctx, "interrupted by a server restart"); err != nil {
		slog.Error("fail interrupted agent jobs", "err", err)
	} else if n > 0 {
		slog.Info("marked interrupted agent jobs failed", "count", n)
	}
}

// notifyContext works like signal.NotifyContext but logs which signal ended
// the context. A CI run once stopped the server during startup with only
// "context canceled" in the log, so the sender could not be narrowed down.
func notifyContext(parent context.Context, sigs ...os.Signal) (context.Context, context.CancelFunc) {
	c, cancel := context.WithCancel(parent)
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, sigs...)
	go func() {
		select {
		case sig := <-ch:
			slog.Info("received signal", "signal", sig.String())
			cancel()
		case <-c.Done():
		}
	}()
	return c, func() {
		signal.Stop(ch)
		cancel()
	}
}

func runServer(cmd *cobra.Command, cfg config.Config) error {
	if err := os.MkdirAll(cfg.DataDir, 0o755); err != nil {
		return fmt.Errorf("create data dir: %w", err)
	}
	sigCtx, stop := notifyContext(ctx(cmd), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	st, err := store.Open(sigCtx, cfg.DBPath())
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()

	var oauthServer *mcpoauth.Server
	if cfg.MCPOAuthOrigin != "" {
		if !cfg.MCPRemote || (cfg.BasePath != "" && cfg.BasePath != "/") {
			return fmt.Errorf("MCP OAuth requires mcp_remote and a root base path")
		}
		host, _, splitErr := net.SplitHostPort(cfg.Listen)
		ip := net.ParseIP(host)
		if splitErr != nil || (host != "localhost" && (ip == nil || !ip.IsLoopback())) {
			return fmt.Errorf("MCP OAuth requires a loopback listener behind the HTTPS proxy")
		}
		oauthServer, err = mcpoauth.New(st, cfg.MCPOAuthOrigin, cfg.Token)
		if err != nil {
			return err
		}
	}

	// The notifier must exist before any agent session can raise attention, and
	// its keys must be stored before the server hands out the public key.
	notifier, err := push.New(sigCtx, st, cfg.Push.Subject)
	if err != nil {
		return fmt.Errorf("web push: %w", err)
	}
	st.SetAgentNotifier(notifier.Enqueue)
	st.SetRefineNotifier(notifier.EnqueueRefine)
	go notifier.Run(sigCtx)

	// Both features read the same detection, and the Preferences screen can
	// run it again.
	det := newDetector(cfg.Refine)
	det.Detect(sigCtx)
	taskImages := images.NewTaskStore(cfg.DataDir)
	manager := newRefineManager(st, cfg.DataDir, cfg.Refine, cfg.Agent, cfg.Sort, cfg.Language, taskImages, det)
	defer manager.Close()
	manager.SetAnalysisNotifier(notifier.EnqueueAnalysis)
	if err := manager.Recover(sigCtx); err != nil {
		return fmt.Errorf("recover refinements: %w", err)
	}

	// Persisted on every start so task reads show the right resume time at once.
	if err := st.SetAgentAutoResumeDefault(cfg.Agent.AutoResume); err != nil {
		return fmt.Errorf("set auto resume default: %w", err)
	}

	// gh and milepost's own git commands (Create repository, worktrees, local
	// merges) run in the owner's login shell environment.
	login := serverLoginEnv(cfg)
	gitenv.Set(login)
	// One client for finishing tasks and, from the watcher, checking PRs.
	gh := newGitHub(cfg, login)
	// One manager for Create repository and session starts, so they share the
	// per-project lock.
	repoMgr := repos.New(cfg.Repos.Dir)
	agentMgr, err := newAgentManager(st, cfg, gh, det, repoMgr)
	if err != nil {
		return err
	}
	// A finish job runs in this process, so one still running was cut off by
	// the restart. Mark it before the server takes requests.
	failInterruptedAgentJobs(sigCtx, st)
	// Work that waits for a Remote Runner goes on from its saved step instead.
	// The jobs nobody waits for any more go first, or they would take the new
	// ones with them. The sweep comes after, so that it finds the sessions that
	// are still being started in the hands of this process.
	if err := agent.ReleaseRemoteCalls(sigCtx, st); err != nil {
		return fmt.Errorf("release runner calls: %w", err)
	}
	if err := agentMgr.ResumeWork(sigCtx); err != nil {
		slog.Error("go on with agent jobs", "err", err)
	}
	// Hosts that vanished while the server was down are marked once now, then
	// every 30 seconds.
	if err := agentMgr.Sweep(sigCtx); err != nil {
		slog.Error("sweep agent sessions", "err", err)
	}
	go agentMgr.RunSweeper(sigCtx, 30*time.Second)
	// Worktrees that were left on a runner that was away go when it is back.
	go agentMgr.RunCleaner(sigCtx, 30*time.Second)
	go agentMgr.RunDeliverer(sigCtx)
	// The gated auto-merge evaluates when a session ends and on this sweep,
	// which picks up work that waited on the main checkout.
	go agentMgr.RunAutoMerger(sigCtx, agent.AutoMergeSweepInterval)
	watcher := prwatch.New(sigCtx, st, gh, time.Now)
	// The stub GitHub has nothing to rerun and stub agents nothing to fix.
	if !cfg.Agent.Stub && agentMgr != nil {
		watcher.EnableReactions(agentMgr, gh)
	}
	if agentMgr != nil {
		watcher.SetClient(agentMgr.TaskPRClient)
		watcher.OnMerged(agentMgr.AutoCloseSoon)
		st.SetGitSource(agentMgr.GitSource)
	}
	go watcher.Run(prwatch.Interval)
	go agentMgr.RunFileCleaner(sigCtx, time.Hour)
	go agentMgr.RunEventOmitter(sigCtx, time.Hour)
	// Ignored files of stopped sessions' worktrees go after an hour, long
	// before the task is closed.
	go agentMgr.RunWorktreeCleaner(sigCtx, agent.AutoMergeSweepInterval)
	runLogDir := filepath.Join(cfg.DataDir, "refine-logs")
	stopRunners, err := startRunners(sigCtx, st, cfg, det, login, runLogDir, taskImages.Open)
	if err != nil {
		return fmt.Errorf("recover runner jobs: %w", err)
	}
	defer stopRunners()
	go cleanRefineLogs(sigCtx, runLogDir, time.Duration(cfg.Agent.LogRetention), time.Hour)
	hasToken := cfg.Token != ""
	agentReason := func() string { return agentMgr.Unavailable(sigCtx) }
	agentUnavailable := func() string {
		return server.AgentUnavailableReason(hasToken, cfg.Agent.Stub, agentMgr != nil, agentReason())
	}
	var agentSlots sync.Mutex
	sched := autostart.New(st, agentMgr, agentUnavailable, time.Now)
	sched.SetSlotMutex(&agentSlots)
	sched.SetRepoReader(runner.Local{})
	sched.SetDefaultLanguage(cfg.Language)
	sched.SetSwitchNotifier(notifier.EnqueueSwitch)
	if agentMgr != nil {
		sched.SetRemote(agentMgr.StartPlace, agentMgr.ResumePlace)
	}
	go sched.Run(sigCtx, time.Minute)
	// A nil *Manager in the interface would not be nil, so pass a nil interface.
	// The manager treats every session as having a live host for hostStaleAfter
	// (60 s) after a start and sweeps every 30 s, so wait for one sweep past it.
	const resumeStartDelay = 90 * time.Second
	var resumeSender autoresume.Sender
	if agentMgr != nil {
		resumeSender = agentMgr
	}
	resumer := autoresume.New(st, resumeSender, agentUnavailable, time.Now)
	if agentMgr != nil {
		resumer.SetStarter(agentMgr)
		resumer.SetPlace(agentMgr.ResumePlace)
	}
	resumer.SetSlotMutex(&agentSlots)
	go resumer.Run(sigCtx, resumeStartDelay, time.Minute)
	// Recover has already marked runs cut off by the last shutdown, so the loop
	// never sees them as candidates.
	go refine.NewAutoStarter(st, manager, manager.AutoStartDelay, manager.AutoStartLimit, time.Now).Run(sigCtx, 30*time.Second)
	// Sorts of the inbox share the tick and the per-tick limit but count their own runs.
	go refine.NewSortAutoStarter(st, manager, time.Duration(cfg.Sort.Delay), manager.AutoStartLimit, time.Now).Run(sigCtx, 30*time.Second)
	// Recover has also failed the analyses the last shutdown cut off.
	go refine.NewAnalysisScheduler(st, manager, time.Now).Run(sigCtx, 10*time.Minute)
	go schedule.New(st, time.Now).Run(sigCtx, time.Minute)
	opts := server.Options{
		Version:   Version,
		Commit:    cleanCommit(),
		Token:     cfg.Token,
		BackupDir: filepath.Join(cfg.DataDir, "backups"),
		PruneBackups: func() error {
			_, err := backupprune.Prune(cfg.DataDir, filepath.Join(cfg.DataDir, "backups"), backupPolicy(cfg), time.Now(), false)
			return err
		},
		MCPAllowRemote:  cfg.MCPRemote,
		MCPOAuth:        oauthServer,
		Refine:          manager,
		Agent:           agentMgr,
		AgentReasonFunc: agentReason,
		Binaries:        det,
		UsageProbe: usageprobe.Prober{
			Path:   det.Path,
			Reason: det.Reason,
		}.Probe,
		AgentStub:     cfg.Agent.Stub,
		PRWatch:       watcher,
		PushPublicKey: notifier.PublicKey(),
		PushMessage:   notifier.EnqueueMessage,
		AutoStart:     sched,
		BasePath:      cfg.BasePath,
		InstanceLabel: cfg.InstanceLabel,
		TaskImages:    images.NewTaskStore(cfg.DataDir),
		SpoolDir:      cfg.DataDir, // /tmp can be a file system in memory
		Repos:         repoMgr,
		RepoReader:    runner.Local{},
		RunnerLogDir:  runLogDir,
		SessionFiles:  time.Duration(cfg.Agent.LogRetention),
		UpdaterDir:    cfg.UpdaterDir(),
		UpdaterRepo:   cfg.Updater.RepoPath,
	}
	if f, ok := webui.FS(); ok {
		opts.Static = f
	}
	handler := server.New(st, opts)
	// BaseContext ends open streams (SSE) when a signal arrives, so Shutdown
	// does not wait for them until its deadline.
	srv := &http.Server{Addr: cfg.Listen, Handler: handler, ReadHeaderTimeout: 10 * time.Second,
		BaseContext: func(net.Listener) context.Context { return sigCtx }}

	drain := newDrainer(srv)

	errCh := make(chan error, 1)
	go func() { errCh <- srv.ListenAndServe() }()
	slog.Info("milepost server started", "version", Version, "listen", cfg.Listen, "data_dir", cfg.DataDir, "base_path", cfg.BasePath)

	select {
	case err := <-errCh:
		return err
	case <-sigCtx.Done():
	}
	slog.Info("shutting down")
	if err := drain.shutdown(5 * time.Second); err != nil {
		return err
	}
	if err := <-errCh; err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// newRefineManager builds the refine manager from the detected CLIs, so each
// run can pick one. A missing binary is not fatal: the manager reports the
// reason through the status endpoint and refuses runs on that backend. A later
// detection swaps the runners in, so a CLI installed after the start is used
// by the next run.
func newRefineManager(st *store.Store, dataDir string, rc config.Refine, ac config.Agent, sc config.Sort, language string, taskImages *images.Store, det *binaries.Detector) *refine.Manager {
	timeout := time.Duration(rc.Timeout)
	// The read step of an inbox sort runs this binary's sort-guard as its tool
	// guard. Without the path the step does not run.
	guard, err := os.Executable()
	if err != nil {
		slog.Warn("inbox sort: the read step is off, the milepost binary was not found", "err", err)
		guard = ""
	}
	readTools, dropped := refine.CleanReadTools(sc.ReadTools)
	if len(dropped) > 0 {
		slog.Warn("sort.read_tools: entries the read step must never get were dropped", "dropped", dropped)
	}
	mk := func(name, path string) refine.Runner {
		if name == model.RefineBackendCodex {
			return &refine.CodexRunner{Path: path, Timeout: timeout}
		}
		return &refine.ClaudeRunner{Path: path, Timeout: timeout, GuardPath: guard}
	}
	type cli struct {
		runner refine.Runner
		path   string
		reason string
	}
	resolve := func(name string) cli {
		c := cli{path: det.Path(name), reason: det.Reason(name)}
		c.runner = mk(name, c.path)
		if c.reason != "" {
			slog.Warn("refine backend is unavailable", "backend", name, "reason", c.reason)
		}
		return c
	}
	claude, codex := resolve(model.RefineBackendClaude), resolve(model.RefineBackendCodex)
	def, other, otherName := claude, codex, model.RefineBackendCodex
	if rc.Backend == model.RefineBackendCodex {
		def, other, otherName = codex, claude, model.RefineBackendClaude
	}
	m := refine.NewManager(st, def.runner,
		refine.Config{ClaudePath: def.path, Backend: rc.Backend, Timeout: timeout, MaxConcurrent: rc.MaxConcurrent, Language: language,
			Model: rc.Model, CheckModel: rc.CheckModel, CodexModel: rc.CodexModel, CodexCheckModel: rc.CodexCheckModel, LightModel: &rc.LightModel, CodexLightModel: &rc.CodexLightModel,
			AutoStartDelay: time.Duration(rc.AutoStartDelay), AutoStartLimit: rc.AutoStartLimit,
			AgentDefaults: model.AgentDefaults{Model: ac.Model, Effort: ac.Effort, Mode: ac.Mode}, AgentAutoResume: ac.AutoResume,
			SortReadTools: readTools, SortCodexRead: sc.CodexRead, LogDir: filepath.Join(dataDir, "refine-logs")},
		def.reason)
	m.AddBackend(otherName, other.runner, other.path, other.reason)
	m.SetImageLoader(taskImages.Open)
	det.OnChange(func(infos []binaries.Info) {
		for _, i := range infos {
			m.SetBackend(i.Name, mk(i.Name, i.Path), i.Path, i.Reason)
		}
	})
	return m
}

func newServerStatusCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Check that the server is reachable",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			h, err := a.client.Health(ctx(cmd))
			if err != nil {
				// scripts/vps-remote.sh looks for these words.
				if store.MigrationPID(a.dbPath) != 0 {
					return fmt.Errorf("server at %s: the database is being migrated: %w", a.url, err)
				}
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

// cleanRefineLogs removes run logs older than retention, once now and then
// every interval until ctx ends. They share the agent sessions' retention.
func cleanRefineLogs(ctx context.Context, dir string, retention, every time.Duration) {
	clean := func() {
		if err := refine.RemoveOldRunLogs(dir, retention, time.Now()); err != nil {
			slog.Error("remove old refine run logs", "err", err)
		}
	}
	clean()
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			clean()
		}
	}
}
