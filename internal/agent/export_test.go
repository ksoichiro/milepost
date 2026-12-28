package agent

import (
	"context"
	"strings"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
)

// Finish is the synchronous form of StartFinish, for tests that check the
// result directly instead of reading the job.
func (m *Manager) Finish(ctx context.Context, actor string, id model.DisplayID, merge []string, status string) (*FinishResult, error) {
	d, toMerge, merged, unlock, err := m.prepareFinish(ctx, id, merge, status)
	if err != nil {
		return nil, err
	}
	defer unlock()
	method, err := m.mergeMethod(ctx, d, "")
	if err != nil {
		return nil, err
	}
	return m.runFinish(ctx, actor, id, d, toMerge, merged, status, method)
}

// SpoolMaxSeq exposes spoolMaxSeq.
func (m *Manager) SpoolMaxSeq(sessionID string) int64 { return m.spoolMaxSeq(sessionID) }

// AnsweringCount reports how many answering entries the session holds.
func (m *Manager) AnsweringCount(sessionID string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for k := range m.answering {
		if strings.HasPrefix(k, sessionID+"/") {
			n++
		}
	}
	return n
}

// RemovePendingImages runs the sweep of unsent first-prompt images.
func (m *Manager) RemovePendingImages(maxAge time.Duration) { m.removePendingImages(maxAge) }

// MergeCheck returns the checker the manager runs auto-merge checks with.
func (m *Manager) MergeCheck() BranchChecker { return m.cfg.MergeCheck }

func (m *Manager) SetMergeCheck(c MergeCheck) { m.cfg.MergeCheck = c }

// SetAutoMergeClock replaces the clock the auto-merge reads its wait times from.
func (m *Manager) SetAutoMergeClock(now func() time.Time) {
	m.am.mu.Lock()
	defer m.am.mu.Unlock()
	m.am.now = now
}
