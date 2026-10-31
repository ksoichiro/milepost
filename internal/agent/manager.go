package agent

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/ksoichiro/fuda/internal/agent/host"
	"github.com/ksoichiro/fuda/internal/model"
	"github.com/ksoichiro/fuda/internal/store"
)

// DefaultStartWait is how long Start waits for claude's system/init event.
const DefaultStartWait = 30 * time.Second

// logTailBytes is how much of a host's log goes into a start failure reason.
const logTailBytes = 2048

// ErrStartFailed means the host did not get claude running. The message is
// the reason; the session is already marked failed and the worktree removed.
var ErrStartFailed = errors.New("the agent session did not start")

// HostProcess is a started host. Done is closed once the process has exited
// and been reaped; a nil Done means the spawner cannot tell.
type HostProcess struct {
	PID  int
	Done <-chan struct{}
}

// Spawner starts the detached host process of a session.
type Spawner func(sessionID string) (HostProcess, error)

// DefaultStopGrace is how long a host gets to exit after SIGTERM before
// SIGKILL, and again after SIGKILL. It exceeds the host's own grace for
// claude, so the host can kill claude's process group before it is killed.
const DefaultStopGrace = host.StopGrace + 5*time.Second

// PermissionModes are the values Start accepts for StartInput.PermissionMode,
// besides the empty string (claude's default).
var PermissionModes = []string{"auto", "acceptEdits", "manual", "plan"}

// StartInput is what the owner chooses when starting a session. Empty Model,
// Effort and PermissionMode mean claude's defaults.
type StartInput struct {
	Prompt, Model, Effort, PermissionMode string
}

// ErrSessionFinished is returned to a host polling a finished session, so it
// stops claude.
var ErrSessionFinished = errors.New("the agent session is finished")

// ManagerConfig configures a Manager. A nil Queue gets a new one, and a zero
// StartWait means DefaultStartWait.
type ManagerConfig struct {
	Queue     *Queue
	Worktrees Worktrees
	Spawn     Spawner
	// Kill sends a signal to a host pid; nil means syscall.Kill. StopGrace
	// zero means DefaultStopGrace.
	Kill      func(pid int, sig syscall.Signal)
	StopGrace time.Duration
	StartWait time.Duration
	// LogDir holds the hosts' logs, <session>.log; a start failure quotes the
	// tail of the log.
	LogDir string
}

// Manager is the server side of agent sessions.
type Manager struct {
	st    *store.Store
	queue *Queue
	cfg   ManagerConfig

	mu       sync.Mutex
	starting map[string]struct{}
	subs     map[string]map[chan struct{}]struct{}
}

// NewManager returns a manager over st.
func NewManager(st *store.Store, cfg ManagerConfig) *Manager {
	q := cfg.Queue
	if q == nil {
		q = NewQueue()
	}
	if cfg.Kill == nil {
		cfg.Kill = func(pid int, sig syscall.Signal) { _ = syscall.Kill(pid, sig) }
	}
	if cfg.StopGrace <= 0 {
		cfg.StopGrace = DefaultStopGrace
	}
	if cfg.StartWait <= 0 {
		cfg.StartWait = DefaultStartWait
	}
	return &Manager{st: st, queue: q, cfg: cfg, starting: map[string]struct{}{}, subs: map[string]map[chan struct{}]struct{}{}}
}

// Subscribe returns a channel that gets a signal after events were stored for
// the session, and a function that ends the subscription. Signals coalesce:
// the reader reads the events itself.
func (m *Manager) Subscribe(sessionID string) (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	m.mu.Lock()
	if m.subs[sessionID] == nil {
		m.subs[sessionID] = map[chan struct{}]struct{}{}
	}
	m.subs[sessionID][ch] = struct{}{}
	m.mu.Unlock()
	return ch, func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		delete(m.subs[sessionID], ch)
		if len(m.subs[sessionID]) == 0 {
			delete(m.subs, sessionID)
		}
	}
}

// Notify wakes the session's subscribers.
func (m *Manager) Notify(sessionID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for ch := range m.subs[sessionID] {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

// HostInfo returns what the session's host needs to start claude.
func (m *Manager) HostInfo(ctx context.Context, sessionID string) (*model.AgentHostInfo, error) {
	return m.st.AgentHostInfo(ctx, sessionID)
}

// AppendEvents stores events uploaded by the session's host.
func (m *Manager) AppendEvents(ctx context.Context, sessionID string, evs []model.AgentEvent) (int, error) {
	n, err := m.st.AppendAgentEvents(ctx, sessionID, evs)
	if err != nil {
		return 0, err
	}
	m.Notify(sessionID)
	return n, nil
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

func newClaudeSessionID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}

func orDefault(s string) string {
	if s == "" {
		return "default"
	}
	return s
}

// lockStart marks a start on taskID as in flight, so a double click or two
// devices cannot start two sessions at once.
func (m *Manager) lockStart(taskID string) (unlock func(), ok bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, busy := m.starting[taskID]; busy {
		return nil, false
	}
	m.starting[taskID] = struct{}{}
	return func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		delete(m.starting, taskID)
	}, true
}

// Start makes a worktree for the task, records a session, starts its host and
// waits for claude's system/init (design 4.7). A host that does not get there
// leaves a failed session, no worktree, and ErrStartFailed with the reason.
func (m *Manager) Start(ctx context.Context, actor string, id model.DisplayID, in StartInput) (*model.AgentSession, error) {
	if strings.TrimSpace(in.Prompt) == "" {
		return nil, fmt.Errorf("%w: prompt must not be blank", store.ErrInvalid)
	}
	if in.PermissionMode != "" && !slices.Contains(PermissionModes, in.PermissionMode) {
		return nil, fmt.Errorf("%w: permission_mode must be one of %s", store.ErrInvalid, strings.Join(PermissionModes, ", "))
	}
	d, p, err := m.st.AgentStartableTask(ctx, id)
	if err != nil {
		return nil, err
	}
	repo := *p.RepoPath
	// The path was checked when it was saved, but the directory may have
	// moved since. This is a filesystem fact, not a store rule.
	if fi, err := os.Stat(repo); err != nil || !fi.IsDir() {
		return nil, fmt.Errorf("%w: repository path %s is not a directory on the server", store.ErrInvalid, repo)
	}
	unlock, ok := m.lockStart(d.ID)
	if !ok {
		return nil, fmt.Errorf("%w: an agent session is already being started on %s", store.ErrConflict, d.DisplayID)
	}
	defer unlock()
	// CreateAgentSession enforces this too, but only after a worktree exists.
	for _, other := range d.AgentSessions {
		switch other.State {
		case model.AgentStarting, model.AgentRunning, model.AgentRequiresAction, model.AgentIdle:
			return nil, fmt.Errorf("%w: task %s already has a live agent session", store.ErrConflict, d.DisplayID)
		}
	}
	if m.cfg.Spawn == nil {
		return nil, errors.New("agent sessions have no host spawner")
	}

	wt, err := m.cfg.Worktrees.Create(ctx, repo, p.Prefix)
	if err != nil {
		return nil, fmt.Errorf("%w: create worktree: %v", ErrStartFailed, err)
	}
	// From here on a client disconnect must not leave a half-started session.
	bg := context.WithoutCancel(ctx)
	a, err := m.st.CreateAgentSession(ctx, actor, id, model.NewAgentSession{
		ClaudeSessionID: newClaudeSessionID(), WorktreePath: wt.Path, Branch: wt.Branch, BaseCommit: wt.BaseCommit,
		Model: in.Model, Effort: in.Effort, PermissionMode: in.PermissionMode, Prompt: in.Prompt})
	if err != nil {
		m.removeWorktree(bg, repo, wt)
		return nil, err
	}
	// Subscribe before the host exists so its first events cannot be missed.
	wake, unsub := m.Subscribe(a.ID)
	defer unsub()
	proc, err := m.cfg.Spawn(a.ID)
	if err != nil {
		return nil, m.failStart(bg, repo, wt, a.ID, HostProcess{}, fmt.Sprintf("start host: %v", err))
	}
	if err := m.st.UpdateAgentSession(bg, a.ID, model.AgentSessionUpdate{HostPID: &proc.PID}); err != nil {
		return nil, m.failStart(bg, repo, wt, a.ID, proc, err.Error())
	}
	if reason := m.waitForInit(ctx, a.ID, wake); reason != "" {
		return nil, m.failStart(bg, repo, wt, a.ID, proc, reason)
	}

	comment := fmt.Sprintf("Started agent session `%s` (%s / %s / %s), worktree `%s`, branch `%s`.",
		a.ID, orDefault(in.Model), orDefault(in.Effort), orDefault(in.PermissionMode), wt.Path, wt.Branch)
	if _, err := m.st.RecordAgentStart(bg, actor, id, comment); err != nil {
		// The session is running; only the bookkeeping failed.
		slog.Error("record agent start", "task", d.DisplayID, "session", a.ID, "err", err)
		return nil, err
	}
	return m.st.GetAgentSession(bg, a.ID)
}

// waitForInit returns "" once claude's system/init event is stored, or the
// reason why it will not come: the host exited, the wait ran out, or ctx ended.
func (m *Manager) waitForInit(ctx context.Context, sessionID string, wake <-chan struct{}) string {
	timer := time.NewTimer(m.cfg.StartWait)
	defer timer.Stop()
	var after int64
	for {
		evs, err := m.st.AgentEvents(ctx, sessionID, after, 0)
		if err != nil {
			return err.Error()
		}
		for _, ev := range evs {
			after = ev.Seq
			switch {
			case ev.Source == "claude" && ev.Type == "system/init":
				return ""
			case ev.Source == "host" && ev.Type == "host/exit":
				var x struct {
					Message string `json:"message"`
				}
				_ = json.Unmarshal(ev.Payload, &x)
				if x.Message == "" {
					x.Message = "the host exited before claude started"
				}
				return x.Message
			}
		}
		select {
		case <-wake:
		case <-timer.C:
			return fmt.Sprintf("claude did not start within %s", m.cfg.StartWait)
		case <-ctx.Done():
			return "start was canceled"
		}
	}
}

// failStart marks the session failed with the reason (the host log's tail
// when there is one), stops the host and removes the worktree.
func (m *Manager) failStart(ctx context.Context, repo string, wt Worktree, sessionID string, proc HostProcess, reason string) error {
	if tail := m.logTail(sessionID); tail != "" {
		reason = reason + "\n" + tail
	}
	failed := model.AgentFailed
	if err := m.st.UpdateAgentSession(ctx, sessionID, model.AgentSessionUpdate{State: &failed, StateDetail: &reason}); err != nil {
		slog.Error("mark agent session failed", "session", sessionID, "err", err)
	}
	// The host (and a claude it has not yet stopped) may still write into the
	// tree, so it has to be gone before the tree is removed.
	if !m.stopHost(proc) {
		// A live writer may still be in the tree: keep it for the owner.
		reason += "\nThe host did not exit, so the worktree was kept: " + wt.Path
		if err := m.st.UpdateAgentSession(ctx, sessionID, model.AgentSessionUpdate{StateDetail: &reason}); err != nil {
			slog.Error("update agent session detail", "session", sessionID, "err", err)
		}
		return fmt.Errorf("%w: %s", ErrStartFailed, reason)
	}
	m.removeWorktree(ctx, repo, wt)
	return fmt.Errorf("%w: %s", ErrStartFailed, reason)
}

// removeWorktree forces the removal: a session that never started holds no
// owner work, and a claude that is still dying may have left files behind.
func (m *Manager) removeWorktree(ctx context.Context, repo string, wt Worktree) {
	if err := m.cfg.Worktrees.RemoveForce(ctx, repo, wt.Path, wt.Branch); err != nil {
		slog.Warn("remove worktree of a failed start", "path", wt.Path, "err", err)
	}
}

// logTail returns the end of the session's host log, or "".
func (m *Manager) logTail(sessionID string) string {
	if m.cfg.LogDir == "" {
		return ""
	}
	f, err := os.Open(filepath.Join(m.cfg.LogDir, sessionID+".log"))
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()
	fi, err := f.Stat()
	if err != nil {
		return ""
	}
	off := max(fi.Size()-logTailBytes, 0)
	buf := make([]byte, fi.Size()-off)
	if _, err := f.ReadAt(buf, off); err != nil {
		return ""
	}
	return strings.TrimSpace(string(buf))
}

// Session returns one session.
func (m *Manager) Session(ctx context.Context, sessionID string) (*model.AgentSession, error) {
	return m.st.GetAgentSession(ctx, sessionID)
}

// stopHost ends a host that failed to start and waits until it has exited:
// SIGTERM, then SIGKILL after StopGrace. A host that already exited is left
// alone, since its pid may be reused. It reports false when the host is
// known to still be running afterwards.
func (m *Manager) stopHost(proc HostProcess) bool {
	if proc.PID <= 0 {
		return true
	}
	exited := func(wait time.Duration) bool {
		if proc.Done == nil {
			return false
		}
		// Check first: with wait 0 the timer and Done would race in select.
		select {
		case <-proc.Done:
			return true
		default:
		}
		t := time.NewTimer(wait)
		defer t.Stop()
		select {
		case <-proc.Done:
			return true
		case <-t.C:
			return false
		}
	}
	if exited(0) {
		return true
	}
	m.cfg.Kill(proc.PID, syscall.SIGTERM)
	if exited(m.cfg.StopGrace) {
		return true
	}
	m.cfg.Kill(proc.PID, syscall.SIGKILL)
	if exited(m.cfg.StopGrace) {
		return true
	}
	slog.Warn("agent host did not exit", "pid", proc.PID)
	// Without a Done channel the exit cannot be observed; carry on.
	return proc.Done == nil
}
