package agent

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/store"
)

// Sweep marks the sessions whose host vanished without a host/exit event
// (design 4.3): starting, running and requires_action become failed, idle
// becomes stopped.
func (m *Manager) Sweep(ctx context.Context) error {
	live, err := m.st.LiveAgentSessions(ctx)
	if err != nil {
		return err
	}
	m.forgetAnswersOfEnded(live)
	now := time.Now()
	for i := range live {
		a := &live[i]
		if !m.hostGone(a, now) || m.hostAlive(a.ID) || m.isProvisioning(a.ID) || onRemote(a) && m.isResuming(a.ID) {
			continue
		}
		upd := model.AgentSessionUpdate{}
		if a.State == model.AgentIdle {
			stopped := model.AgentStopped
			upd.State = &stopped
		} else {
			failed, detail := model.AgentFailed, "The agent process ended unexpectedly"
			upd.State, upd.StateDetail = &failed, &detail
		}
		if err := m.st.UpdateAgentSession(ctx, a.ID, upd); err != nil {
			return err
		}
		m.callOffRewind(ctx, a.ID, false)
		m.Notify(a.ID)
	}
	return nil
}

// forgetAnswersOfEnded drops the answering entries of sessions that are not in
// live. They are kept after a delivery to block a second answer until the
// host stores its owner event, which is long over once the session ended.
func (m *Manager) forgetAnswersOfEnded(live []model.AgentSession) {
	ids := make(map[string]struct{}, len(live))
	for i := range live {
		ids[live[i].ID] = struct{}{}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for key := range m.answering {
		sid, _, _ := strings.Cut(key, "/")
		if _, ok := ids[sid]; !ok {
			delete(m.answering, key)
		}
	}
}

// RunSweeper sweeps every interval until ctx ends.
func (m *Manager) RunSweeper(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := m.Sweep(ctx); err != nil && ctx.Err() == nil {
				slog.Error("sweep agent sessions", "err", err)
			}
			if err := m.SweepTerminals(ctx); err != nil && ctx.Err() == nil {
				slog.Error("sweep terminals", "err", err)
			}
		}
	}
}

// sessionFileSuffixes are the files a session leaves in LogDir: the host's
// spool, a spool being rewritten, the messages it took, and the host's log.
var sessionFileSuffixes = []string{".jsonl", ".jsonl.tmp", ".taken", ".log"}

// RemoveOldFiles removes the spools and logs of sessions finished more than
// LogRetention ago, and those of sessions the store no longer has (their task
// was deleted) once the files are as old (design 4.3). A chat counts once it
// has been stopped or failed for as long. Image directories follow the same
// rule whether or not a spool is left.
func (m *Manager) RemoveOldFiles(ctx context.Context) error {
	if m.cfg.LogDir == "" || m.cfg.LogRetention <= 0 {
		return nil
	}
	entries, err := os.ReadDir(m.cfg.LogDir)
	if err != nil {
		return err
	}
	cutoff := time.Now().Add(-m.cfg.LogRetention)
	byID := map[string][]os.DirEntry{}
	for _, e := range entries {
		id, rest, ok := strings.Cut(e.Name(), ".")
		if !ok || id == "" || !e.Type().IsRegular() || !slices.Contains(sessionFileSuffixes, "."+rest) {
			continue
		}
		byID[id] = append(byID[id], e)
	}
	for id, files := range byID {
		if err := m.removeSessionFiles(ctx, id, files, cutoff); err != nil {
			return err
		}
	}
	return m.removeOldImages(ctx, cutoff)
}

func (m *Manager) removeSessionFiles(ctx context.Context, sessionID string, files []os.DirEntry, cutoff time.Time) error {
	// Held from the check to the removal: a resume registers in resuming under
	// mu before it reads the session, so it either is seen here or starts its
	// host after the files are gone.
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, busy := m.resuming[sessionID]; busy {
		return nil
	}
	orphan, expired, err := m.filesExpired(ctx, sessionID, cutoff)
	if err != nil || !expired {
		return err
	}
	removed := false
	for _, f := range files {
		if orphan {
			// No finish time to go by, so each file's own age decides.
			fi, err := f.Info()
			if err != nil || !fi.ModTime().Before(cutoff) {
				continue
			}
		}
		removed = true
		if err := os.Remove(filepath.Join(m.cfg.LogDir, f.Name())); err != nil && !errors.Is(err, os.ErrNotExist) {
			slog.Warn("remove agent session file", "session", sessionID, "file", f.Name(), "err", err)
		}
	}
	// The plugin copy written for the session holds the server token in its
	// wrapper script, so it goes with the spool.
	if removed && m.cfg.LogDir != "" {
		if err := os.RemoveAll(filepath.Join(m.cfg.LogDir, "plugin", sessionID)); err != nil {
			slog.Warn("remove agent session plugin copy", "session", sessionID, "err", err)
		}
	}
	// The attached images share the spool's lifetime: they only matter while
	// the conversation can still be shown or resumed.
	if removed && m.cfg.Images != nil {
		if err := m.cfg.Images.RemoveSession(sessionID); err != nil {
			slog.Warn("remove agent session images", "session", sessionID, "err", err)
		}
	}
	return nil
}

// filesExpired reports whether the session's files may go. orphan means the
// store no longer has the session, so only the files' own age can decide.
// The caller holds m.mu.
func (m *Manager) filesExpired(ctx context.Context, sessionID string, cutoff time.Time) (orphan, expired bool, err error) {
	a, err := m.st.GetAgentSession(ctx, sessionID)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return true, true, nil
	case err != nil:
		return false, false, err
	case a.Kind == model.AgentKindChat:
		return false, chatFilesExpired(a, cutoff), nil
	}
	return false, a.State == model.AgentFinished && a.FinishedAt != nil && a.FinishedAt.Before(cutoff), nil
}

// removeOldImages removes the image directories that outlived their session's
// retention. removeSessionFiles only reaches a directory when it also removes
// a spool file, so images uploaded after the spool was gone are handled here.
func (m *Manager) removeOldImages(ctx context.Context, cutoff time.Time) error {
	if m.cfg.Images == nil {
		return nil
	}
	ids, err := m.cfg.Images.Sessions()
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err := m.removeSessionImages(ctx, id, cutoff); err != nil {
			return err
		}
	}
	return nil
}

func (m *Manager) removeSessionImages(ctx context.Context, sessionID string, cutoff time.Time) error {
	// Same lock as removeSessionFiles, for the same resume race.
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, busy := m.resuming[sessionID]; busy {
		return nil
	}
	orphan, expired, err := m.filesExpired(ctx, sessionID, cutoff)
	if err != nil || !expired {
		return err
	}
	if orphan {
		files, err := m.cfg.Images.List(sessionID)
		if err != nil {
			return err
		}
		for _, f := range files {
			if !f.ModTime.Before(cutoff) {
				return nil
			}
		}
	}
	if err := m.cfg.Images.RemoveSession(sessionID); err != nil {
		slog.Warn("remove agent session images", "session", sessionID, "err", err)
	}
	return nil
}

// RunFileCleaner runs RemoveOldFiles once now and then every interval until
// ctx ends.
func (m *Manager) RunFileCleaner(ctx context.Context, every time.Duration) {
	clean := func() {
		if err := m.RemoveOldFiles(ctx); err != nil && ctx.Err() == nil {
			slog.Error("remove old agent session files", "err", err)
		}
		m.removePendingImages(pendingImageGrace)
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

// OmitOldEvents replaces the long text in the events of sessions that ended
// more than the stored retention ago (see Store.OmitOldAgentEvents). The
// retention is read on every call so a change in Preferences applies at once.
func (m *Manager) OmitOldEvents(ctx context.Context, now time.Time) error {
	days, err := m.st.AgentEventsRetentionDays(ctx)
	if err != nil || days <= 0 {
		return err
	}
	res, err := m.st.OmitOldAgentEvents(ctx, now, time.Duration(days)*24*time.Hour)
	if err != nil {
		return err
	}
	if res.Events > 0 {
		slog.Info("omitted old agent events", "sessions", res.Sessions, "events", res.Events, "freed_bytes", res.FreedBytes)
	}
	return nil
}

// RunEventOmitter runs OmitOldEvents once now and then every interval until
// ctx ends, the same cadence as RunFileCleaner.
func (m *Manager) RunEventOmitter(ctx context.Context, every time.Duration) {
	run := func() {
		if err := m.OmitOldEvents(ctx, time.Now()); err != nil && ctx.Err() == nil {
			slog.Error("omit old agent events", "err", err)
		}
	}
	run()
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			run()
		}
	}
}
