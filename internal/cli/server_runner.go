package cli

import (
	"context"
	"log/slog"
	"path/filepath"
	"sync"
	"time"

	"github.com/ksoichiro/milepost/internal/agent"
	"github.com/ksoichiro/milepost/internal/binaries"
	"github.com/ksoichiro/milepost/internal/config"
	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/refine"
	"github.com/ksoichiro/milepost/internal/runner/worker"
	"github.com/ksoichiro/milepost/internal/server"
	"github.com/ksoichiro/milepost/internal/store"
)

// localRunnerStopGrace is short: the server's own stop waits for it.
const localRunnerStopGrace = 5 * time.Second

// startRunners recovers the runner queue and starts its sweep and the worker
// that is the runner "local". The returned function stops both and waits, and
// must be called before the store closes.
func startRunners(parent context.Context, st *store.Store, cfg config.Config, det *binaries.Detector, login []string, logDir string, taskImages refine.ImageLoader) (func(), error) {
	if err := st.RecoverRunnerJobs(parent); err != nil {
		return nil, err
	}
	if err := agent.ReleaseRemoteCalls(parent, st); err != nil {
		return nil, err
	}
	exec := newRunnerOps(cfg, det, login)
	// The server looked for the CLIs when it started, and the owner can repeat it.
	exec.KeepDetection = true
	w := worker.New(worker.Options{
		API:      worker.Local{Store: st, Log: server.RunnerLogAppender(logDir), Images: taskImages},
		Exec:     exec,
		StateDir: filepath.Join(cfg.DataDir, "runner-spool"),
		Version:  Version, MaxAI: max(cfg.Refine.MaxConcurrent, 1), MaxOps: model.DefaultRunnerMaxOps,
		StopGrace: localRunnerStopGrace,
	})
	ctx, cancel := context.WithCancel(parent)
	var wg sync.WaitGroup
	wg.Go(func() { sweepRunnerJobs(ctx, st, runnerSweepEvery, time.Now) })
	wg.Go(func() {
		if err := w.Run(ctx); err != nil {
			slog.Error("the server's own runner stopped, so its jobs wait until a restart", "err", err)
		}
	})
	return func() { cancel(); wg.Wait() }, nil
}
