package updater

import (
	"context"
	"log/slog"
	"os"
	"time"
)

// Loop runs the requests that appear in the state directory until ctx ends.
func Loop(ctx context.Context, u *Updater, interval time.Duration) {
	u.settle(ctx)
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		u.handle(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Once handles the request that is there, if any, and returns. systemd starts
// it for each request and after a boot.
func Once(ctx context.Context, u *Updater) {
	u.settle(ctx)
	u.handle(ctx)
}

// settle ends an update that the updater was killed in (the service manager
// restarted it, or the machine did). Its status is still a running one, and the
// Web UI must not show an update that nothing runs, nor refuse the next one.
func (u *Updater) settle(ctx context.Context) {
	st := ReadStatus(u.cfg.StateDir)
	if st.State.Final() {
		return
	}
	// Only after the lock: a script may be repairing the same server now.
	unlock, err := lock(u.cfg.LockPath)
	if err != nil {
		slog.Error("mark interrupted update failed", "err", err)
		return
	}
	defer unlock()
	msg := "interrupted by an updater restart, nothing was changed"
	switch st.State {
	case StateSwapping, StateVerifying, StateRollingBack:
		// The server may be stopped. Starting a running one changes nothing.
		_ = u.cfg.Service.Start(ctx, u.shell(os.Stderr))
		msg = "interrupted by an updater restart while the binary was being replaced. " +
			"Check the running version. The previous binary is " + u.cfg.BinaryPath + ".prev and the database from before is " + u.cfg.PreUpdateDB
	}
	u.end(st, msg)
}

func (u *Updater) handle(ctx context.Context) {
	dir := u.cfg.StateDir
	req, ok := ReadRequest(dir)
	// Remove first: a crash during the run must not replay the request. A file
	// that is no request goes too, or it would block every later one and make
	// systemd start the updater again and again.
	if err := RemoveRequest(dir); err != nil {
		slog.Error("remove update request", "err", err)
		return
	}
	if !ok {
		return
	}
	unlock, err := lock(u.cfg.LockPath)
	if err != nil {
		now := u.cfg.Now().UTC()
		u.end(Status{SHA: req.SHA, StartedAt: &now}, err.Error())
		return
	}
	defer unlock()
	if err := u.Run(ctx, req); err != nil {
		slog.Error("update", "sha", req.SHA, "err", err)
	}
}

// end writes st as a failed update.
func (u *Updater) end(st Status, msg string) {
	now := u.cfg.Now().UTC()
	st.State, st.Message, st.FinishedAt = StateFailed, msg, &now
	if err := WriteStatus(u.cfg.StateDir, st); err != nil {
		slog.Error("write the update status", "err", err)
	}
}
