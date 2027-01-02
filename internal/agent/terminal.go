package agent

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/store"
	"github.com/ksoichiro/milepost/internal/terminal"
)

const (
	// terminalUnseen ends a terminal that no browser showed for this long.
	terminalUnseen = 24 * time.Hour
	// A host that is silent for longer is taken for gone. A runner may sleep
	// with its shells, the server's own machine cannot.
	terminalSilentHere  = 2 * time.Minute
	terminalSilentThere = 24 * time.Hour
	terminalStartLimit  = 10 * time.Minute
	// terminalQuiet is longer than a poll takes, so the machine is away.
	terminalQuiet     = 45 * time.Second
	terminalCloseWait = 3 * time.Second
	terminalRetention = 7 * 24 * time.Hour
)

// terminalLaunch is the payload of terminal.open. The token is filled in when a
// runner claims the job.
type terminalLaunch struct {
	TerminalID string `json:"terminal_id"`
	Dir        string `json:"dir"`
	Token      string `json:"token,omitempty"`
}

// terminals is the manager's part of the terminals.
type terminals struct {
	mu sync.Mutex
	// why holds the reason of each terminal that is being closed, since its
	// host only knows that it was told to.
	why map[string]string
}

// Terminals returns the hub, nil when this server has no terminals.
func (m *Manager) Terminals() *terminal.Hub { return m.cfg.Terminals }

// OpenTerminal starts a shell in the worktree of a session or in the repository
// of a project. It returns once the host process was started, which on a runner
// means that the runner took the job.
func (m *Manager) OpenTerminal(ctx context.Context, actor string, in model.TerminalOpen) (*model.Terminal, error) {
	if m.cfg.Terminals == nil {
		return nil, fmt.Errorf("%w: this server has no terminals", store.ErrUnavailable)
	}
	pl, create, err := m.terminalPlace(ctx, in)
	if err != nil {
		return nil, err
	}
	if err := m.canOpenTerminal(ctx, pl, create); err != nil {
		return nil, err
	}
	t, err := m.st.CreateTerminal(ctx, actor, create)
	if err != nil {
		return nil, err
	}
	// The first thing its host hears.
	if in.Cols > 0 && in.Rows > 0 {
		_ = m.cfg.Terminals.Send(t.ID, model.TerminalEvent{Cols: in.Cols, Rows: in.Rows})
	}
	err = m.launchTerminal(ctx, pl, t)
	// The browser can have gone away meanwhile.
	bg := context.WithoutCancel(ctx)
	now, gerr := m.st.Terminal(bg, t.ID)
	switch {
	case err != nil && gerr == nil && now.State == model.TerminalRunning:
		// Only the answer was lost.
		return now, nil
	case err != nil:
		m.terminalOver(bg, t.ID, err.Error(), nil)
		return nil, err
	}
	return now, gerr
}

// terminalPlace says where a terminal goes.
func (m *Manager) terminalPlace(ctx context.Context, in model.TerminalOpen) (*place, model.TerminalCreate, error) {
	var none model.TerminalCreate
	if (in.SessionID == "") == (in.Project == "") {
		return nil, none, fmt.Errorf("%w: give either session_id or project", store.ErrInvalid)
	}
	if in.SessionID != "" {
		a, err := m.st.GetAgentSession(ctx, in.SessionID)
		if err != nil {
			return nil, none, err
		}
		if a.WorktreePath == "" || a.State == model.AgentFinished {
			return nil, none, fmt.Errorf("%w: the session has no worktree", store.ErrInvalid)
		}
		pl, err := m.sessionPlace(ctx, a)
		return pl, model.TerminalCreate{ProjectID: a.ProjectID, SessionID: a.ID, RunnerID: a.RunnerID, Dir: a.WorktreePath}, err
	}
	p, err := m.st.GetProject(ctx, in.Project)
	if err != nil {
		return nil, none, err
	}
	pl, err := m.sourcePlace(ctx, p)
	if err != nil {
		return nil, none, err
	}
	runnerID := model.LocalRunnerID
	if pl.remote() {
		if runnerID = pl.q.runner(); runnerID == "" {
			c, err := m.st.ChooseRunner(ctx, p.ID, "", model.RunnerJobTerminalOpen)
			if err == nil {
				err = fmt.Errorf("%w: %s", store.ErrUnavailable, c.Reason)
			}
			return nil, none, err
		}
	}
	if pl.repo == "" {
		return nil, none, fmt.Errorf("%w: project %s has no repository path", store.ErrInvalid, p.Prefix)
	}
	return pl, model.TerminalCreate{ProjectID: p.ID, RunnerID: runnerID, Dir: pl.repo}, nil
}

// canOpenTerminal says why a terminal cannot open now.
func (m *Manager) canOpenTerminal(ctx context.Context, pl *place, in model.TerminalCreate) error {
	if in.RunnerID == model.LocalRunnerID {
		switch {
		case m.cfg.SpawnTerminal == nil:
			return fmt.Errorf("%w: this server cannot start terminals on its own machine", store.ErrUnavailable)
		case !isDir(in.Dir):
			return fmt.Errorf("%w: %s is not on this machine", store.ErrNotFound, in.Dir)
		}
		// Not through the queue, whatever the project's other work uses.
		return m.checkPlace(m.here(in.Dir))
	}
	if err := m.st.CheckRunnerNotRevoked(ctx, in.RunnerID); err != nil {
		return err
	}
	why, err := m.st.RunnerUnavailable(ctx, in.ProjectID, in.RunnerID, model.RunnerJobTerminalOpen)
	if err == nil && why != "" {
		err = fmt.Errorf("%w: %s", store.ErrUnavailable, why)
	}
	return err
}

func (m *Manager) launchTerminal(ctx context.Context, pl *place, t *model.Terminal) error {
	if t.RunnerID != model.LocalRunnerID {
		q := m.there(t.ProjectID, t.RunnerID, pl.repo).q
		_, err := ask[none](ctx, q, model.RunnerJobTerminalOpen, terminalLaunch{TerminalID: t.ID, Dir: t.Dir})
		return err
	}
	token, err := m.st.IssueTerminalToken(ctx, t.ID)
	if err != nil {
		return err
	}
	proc, err := m.cfg.SpawnTerminal(SessionLaunch{SessionID: t.ID, Dir: t.Dir, Token: token})
	if err != nil {
		return fmt.Errorf("start the terminal: %w", err)
	}
	if proc.Done != nil {
		go func() {
			<-proc.Done
			// A host that could say how it ended has done so by now.
			m.terminalOver(context.Background(), t.ID, "The terminal process ended unexpectedly", nil)
		}()
	}
	return nil
}

// terminalOver records the end of a terminal and tells the browsers.
func (m *Manager) terminalOver(ctx context.Context, id, reason string, code *int) {
	if _, err := m.st.EndTerminal(ctx, id, reason, code); err != nil {
		slog.Error("end a terminal", "terminal", id, "err", err)
	}
	m.cfg.Terminals.End(id)
}

// TerminalExited is called when the host says that its shell is over.
func (m *Manager) TerminalExited(ctx context.Context, id string, in model.TerminalExit) {
	m.terms.mu.Lock()
	reason := m.terms.why[id]
	m.terms.mu.Unlock()
	if in.Error != "" {
		reason = in.Error
	}
	var code *int
	// Negative when a signal ended it or it never ran.
	if in.Code >= 0 {
		code = &in.Code
	}
	m.terminalOver(ctx, id, reason, code)
}

// CloseTerminal ends the shell. It waits a moment for the host to say that it is
// gone. One that does not answer is told by its token, which ends here.
func (m *Manager) CloseTerminal(ctx context.Context, id, reason string) error {
	hub := m.cfg.Terminals
	if hub == nil {
		return fmt.Errorf("%w: terminal %s", store.ErrNotFound, id)
	}
	t, err := m.st.Terminal(ctx, id)
	if err != nil || t.State == model.TerminalEnded {
		return err
	}
	m.terms.mu.Lock()
	if m.terms.why == nil {
		m.terms.why = map[string]string{}
	}
	m.terms.why[id] = reason
	m.terms.mu.Unlock()
	defer func() {
		m.terms.mu.Lock()
		delete(m.terms.why, id)
		m.terms.mu.Unlock()
	}()
	ctx = context.WithoutCancel(ctx)
	if hub.Send(id, model.TerminalEvent{Close: true}) == nil && t.State == model.TerminalRunning && hub.Silence(id) < terminalQuiet {
		wait, cancel := context.WithTimeout(ctx, terminalCloseWait)
		hub.WaitEnd(wait, id)
		cancel()
	}
	m.terminalOver(ctx, id, reason, nil)
	return nil
}

// OpenTerminals returns the open terminals. Silent ones are on a machine that
// does not answer.
func (m *Manager) OpenTerminals(ctx context.Context) ([]model.Terminal, error) {
	if m.cfg.Terminals == nil {
		return []model.Terminal{}, nil
	}
	list, err := m.st.OpenTerminals(ctx)
	for i := range list {
		list[i].Silent = m.TerminalSilent(list[i].ID)
	}
	return list, err
}

// TerminalSilent says whether the machine of a terminal does not answer.
func (m *Manager) TerminalSilent(id string) bool {
	return m.cfg.Terminals.Silence(id) > terminalQuiet
}

// SweepTerminals ends the terminals that nobody uses or whose host is gone.
func (m *Manager) SweepTerminals(ctx context.Context) error {
	hub := m.cfg.Terminals
	if hub == nil {
		return nil
	}
	list, err := m.st.OpenTerminals(ctx)
	if err != nil {
		return err
	}
	open := map[string]bool{}
	for i := range list {
		t := &list[i]
		limit := terminalSilentThere
		if t.State == model.TerminalStarting {
			limit = terminalStartLimit
		} else if t.RunnerID == model.LocalRunnerID {
			limit = terminalSilentHere
		}
		switch {
		case hub.Silence(t.ID) > limit:
			m.terminalOver(ctx, t.ID, "The machine has not answered for too long", nil)
		case hub.Unseen(t.ID) > terminalUnseen:
			if err := m.CloseTerminal(ctx, t.ID, "Nobody had it open for a day"); err != nil {
				return err
			}
		default:
			open[t.ID] = true
		}
	}
	hub.Sweep(open)
	return m.st.PruneTerminals(ctx, time.Now().Add(-terminalRetention))
}

// closing ends the terminals in a worktree before it is removed. A shell whose
// directory is gone is of no use, and a program in it could still write there.
type closing struct {
	WorktreeRunner
	m      *Manager
	runner func() string
}

func (c closing) end(ctx context.Context, path string) {
	list, err := c.m.st.OpenTerminals(ctx)
	if err != nil {
		slog.Error("look for the terminals in a worktree", "path", path, "err", err)
		return
	}
	runner := c.runner()
	list = slices.DeleteFunc(list, func(t model.Terminal) bool { return t.SessionID == "" || t.RunnerID != runner })
	if len(list) == 0 {
		return
	}
	// The disk screen has the resolved path.
	paths := []string{path}
	for _, t := range list {
		paths = append(paths, t.Dir)
	}
	if got, err := c.ResolvePaths(ctx, paths); err == nil && len(got) == len(paths) {
		paths = got
	}
	var wg sync.WaitGroup
	for i, t := range list {
		if filepath.Clean(paths[i+1]) != filepath.Clean(paths[0]) {
			continue
		}
		wg.Go(func() {
			if err := c.m.CloseTerminal(ctx, t.ID, "The worktree was removed"); err != nil && !errors.Is(err, store.ErrNotFound) {
				slog.Error("end a terminal", "terminal", t.ID, "err", err)
			}
		})
	}
	wg.Wait()
}

// Remove implements WorktreeRunner, like the three below.
func (c closing) Remove(ctx context.Context, repo, path, branch string, deleteBranch bool) error {
	c.end(ctx, path)
	return c.WorktreeRunner.Remove(ctx, repo, path, branch, deleteBranch)
}

func (c closing) RemovePRMerged(ctx context.Context, repo, path, branch, head string) error {
	c.end(ctx, path)
	return c.WorktreeRunner.RemovePRMerged(ctx, repo, path, branch, head)
}

func (c closing) RemoveMerged(ctx context.Context, repo, path, branch, into string) error {
	c.end(ctx, path)
	return c.WorktreeRunner.RemoveMerged(ctx, repo, path, branch, into)
}

func (c closing) RemoveForce(ctx context.Context, repo, path, branch string) error {
	c.end(ctx, path)
	return c.WorktreeRunner.RemoveForce(ctx, repo, path, branch)
}

// withClosing is worktrees unchanged on a server without terminals.
func (m *Manager) withClosing(w WorktreeRunner, runner func() string) WorktreeRunner {
	if m.cfg.Terminals == nil {
		return w
	}
	return closing{WorktreeRunner: w, m: m, runner: runner}
}
