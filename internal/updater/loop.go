package updater

import (
	"context"
	"log/slog"
	"time"
)

// Loop runs the requests that appear in the state directory until ctx ends.
// A status left in a running state means the updater was killed in the middle
// of an update (launchd restarted it, or the machine did), so it is marked
// failed first: the Web UI must not show a build that nothing runs.
func Loop(ctx context.Context, u *Updater, interval time.Duration) {
	dir := u.cfg.StateDir
	if st := ReadStatus(dir); !st.State.Final() {
		st.Message = "interrupted by an updater restart (check the previous binary and backups in the data directory)"
		now := u.cfg.Now().UTC()
		st.FinishedAt = &now
		st.State = StateFailed
		if err := WriteStatus(dir, st); err != nil {
			slog.Error("mark interrupted update failed", "err", err)
		}
	}
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		if req, ok := ReadRequest(dir); ok {
			// Remove first: a crash during the run must not replay the request.
			if err := RemoveRequest(dir); err != nil {
				slog.Error("remove update request", "err", err)
			} else if err := u.Run(ctx, req); err != nil {
				slog.Error("update", "sha", req.SHA, "err", err)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
