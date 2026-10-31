package agent

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/ksoichiro/fuda/internal/model"
	"github.com/ksoichiro/fuda/internal/store"
)

// ErrSessionFinished is returned to a host polling a finished session, so it
// stops claude.
var ErrSessionFinished = errors.New("the agent session is finished")

// ManagerConfig configures a Manager. A nil Queue gets a new one.
type ManagerConfig struct {
	Queue *Queue
}

// Manager is the server side of agent sessions.
type Manager struct {
	st    *store.Store
	queue *Queue
}

// NewManager returns a manager over st.
func NewManager(st *store.Store, cfg ManagerConfig) *Manager {
	q := cfg.Queue
	if q == nil {
		q = NewQueue()
	}
	return &Manager{st: st, queue: q}
}

// HostInfo returns what the session's host needs to start claude.
func (m *Manager) HostInfo(ctx context.Context, sessionID string) (*model.AgentHostInfo, error) {
	return m.st.AgentHostInfo(ctx, sessionID)
}

// AppendEvents stores events uploaded by the session's host.
func (m *Manager) AppendEvents(ctx context.Context, sessionID string, evs []model.AgentEvent) (int, error) {
	return m.st.AppendAgentEvents(ctx, sessionID, evs)
}

// PollCommands records that the host is alive and returns its pending
// commands, waiting up to wait for one. A finished session returns
// ErrSessionFinished.
func (m *Manager) PollCommands(ctx context.Context, sessionID string, wait time.Duration) ([]Command, error) {
	a, err := m.st.GetAgentSession(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	if a.State == model.AgentFinished {
		return nil, ErrSessionFinished
	}
	now := time.Now()
	if err := m.st.UpdateAgentSession(ctx, sessionID, model.AgentSessionUpdate{HostSeenAt: &now}); err != nil {
		return nil, err
	}
	return m.queue.Poll(ctx, sessionID, wait), nil
}

// AckCommand confirms that the host wrote a command to claude. A command that
// is no longer queued is store.ErrNotFound.
func (m *Manager) AckCommand(sessionID, commandID string) error {
	if !m.queue.Ack(sessionID, commandID) {
		return fmt.Errorf("%w: command %s", store.ErrNotFound, commandID)
	}
	return nil
}
