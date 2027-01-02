package agent

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/ksoichiro/milepost/internal/gitstate"
	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/runner"
	"github.com/ksoichiro/milepost/internal/store"
)

// place is the machine a session or a project's work is on: the server's own,
// or a Remote Runner's. The steps of the manager are the same on both.
type place struct {
	// repo is the repository's path on that machine. It is empty while no
	// runner has taken a start.
	repo      string
	worktrees WorktreeRunner
	repos     runner.RepoReader
	git       LocalGit
	github    GitHub
	check     BranchChecker
	// q is nil for the server's own machine.
	q *remoteCalls
	// chosen is the ID of the runner the owner named for a start.
	chosen string
	// planned is the ID of the runner a start is expected on, which another one
	// of the list may still take.
	planned string
}

func (p *place) remote() bool { return p.q != nil }

// here is the server's own machine.
func (m *Manager) here(repo string) *place {
	return &place{repo: repo, worktrees: m.withClosing(m.cfg.Worktrees, func() string { return model.LocalRunnerID }), repos: m.cfg.RepoReader, git: m.localGit(), github: m.github(), check: m.cfg.MergeCheck}
}

// there is a Remote Runner. An empty runnerID leaves it to the project's list
// which one does the work.
func (m *Manager) there(projectID, runnerID, repo string) *place {
	q := &remoteCalls{st: m.st, projectID: projectID, runnerID: runnerID, wait: m.cfg.RemoteWait}
	return &place{repo: repo, worktrees: m.withClosing(RemoteWorktrees{q}, q.runner), repos: RemoteRepo{q}, git: RemoteGit{q}, github: RemoteGitHub{q}, check: RemoteCheck{q}, q: q}
}

// sessionPlace is where a session's worktree and host are.
func (m *Manager) sessionPlace(ctx context.Context, a *model.AgentSession) (*place, error) {
	if a.RunnerID != model.LocalRunnerID {
		return m.there(a.ProjectID, a.RunnerID, a.RunnerRepoPath), nil
	}
	repo, err := m.st.AgentSessionRepo(ctx, a.ID)
	if err != nil {
		return nil, err
	}
	return m.here(repo), nil
}

// projectPlace is where new work of a project goes. tool is what the runner
// needs for it, empty when git is enough. A project without a runner list
// works on the server's own machine, without the queue.
func (m *Manager) projectPlace(ctx context.Context, p *model.Project, tool string) (*place, error) {
	if m.cfg.RemoteSessions {
		c, err := m.st.ChooseRunner(ctx, p.ID, tool, model.RunnerJobWorktreeCreate)
		if err != nil {
			return nil, err
		}
		if c.Queued {
			if c.RunnerID == "" {
				return nil, fmt.Errorf("%w: %s", store.ErrInvalid, c.Reason)
			}
			pl := m.there(p.ID, "", "")
			pl.q.tool, pl.planned = tool, c.RunnerID
			return pl, nil
		}
	}
	if p.RepoPath == nil || *p.RepoPath == "" {
		return nil, fmt.Errorf("%w: project %s has no repository path", store.ErrInvalid, p.Prefix)
	}
	return m.here(*p.RepoPath), nil
}

// startPlace is projectPlace for a start on a runner the owner may have named.
// The path is left to the job, which takes it from the project's list.
func (m *Manager) startPlace(ctx context.Context, p *model.Project, tool, runner string) (*place, error) {
	if runner == "" {
		return m.projectPlace(ctx, p, tool)
	}
	if !m.cfg.RemoteSessions && runner != model.LocalRunnerID {
		return nil, fmt.Errorf("%w: this server does not start agents on runners", store.ErrInvalid)
	}
	c, err := m.st.ChooseNamedRunner(ctx, p.ID, runner, tool, model.RunnerJobWorktreeCreate)
	if err != nil {
		return nil, err
	}
	if !c.Queued {
		pl, err := m.projectPlace(ctx, p, tool)
		if err == nil {
			pl.chosen = c.RunnerID
		}
		return pl, err
	}
	pl := m.there(p.ID, c.RunnerID, "")
	pl.q.tool, pl.chosen, pl.planned = tool, c.RunnerID, c.RunnerID
	return pl, nil
}

// sourcePlace is where the work on a project's repository itself is done, apart
// from its sessions: merges, checks and pull requests. Its repo is empty when
// the project has no checkout there.
func (m *Manager) sourcePlace(ctx context.Context, p *model.Project) (*place, error) {
	repo := ""
	if p.RepoPath != nil {
		repo = *p.RepoPath
	}
	return m.sourceOf(ctx, p.ID, repo)
}

// sourceOf is the sourcePlace of a project whose path on the server is repo.
func (m *Manager) sourceOf(ctx context.Context, projectID, repo string) (*place, error) {
	if !m.cfg.RemoteSessions {
		return m.here(repo), nil
	}
	c, err := m.st.ChooseRunner(ctx, projectID, "", model.RunnerJobGitReadReason)
	if err != nil {
		return nil, err
	}
	if !c.Queued {
		return m.here(repo), nil
	}
	if c.RunnerID != model.LocalRunnerID {
		repo = c.RepoPath
	}
	// Without a runner that could do it, each call says why.
	return m.there(projectID, c.RunnerID, repo), nil
}

// GitSource says what reads the repository of a project for the store.
func (m *Manager) GitSource(ctx context.Context, projectID, repo string) (gitstate.Evaluator, string, error) {
	pl, err := m.sourceOf(ctx, projectID, repo)
	if err != nil || !pl.remote() {
		return nil, repo, err
	}
	return RemoteState{pl.q}, pl.repo, nil
}

// taskSource is the sourcePlace of a task's project.
func (m *Manager) taskSource(ctx context.Context, d *model.TaskDetail) (*place, *model.Project, error) {
	p, err := m.st.GetProject(ctx, d.Prefix)
	if err != nil {
		return nil, nil, err
	}
	pl, err := m.sourcePlace(ctx, p)
	return pl, p, err
}

// checkPlace refuses a repository outside of the directory the server is
// limited to. The limit is about the server's own files.
func (m *Manager) checkPlace(p *place) error {
	if p.remote() {
		return nil
	}
	return m.checkRepoPath(p.repo)
}

// launchHost starts the host of a session, whose agent works in dir. It
// returns once the host's process exists, which on a Remote Runner can take
// until that machine is back.
func (m *Manager) launchHost(ctx context.Context, p *place, a *model.AgentSession, dir string) (HostProcess, error) {
	if !p.remote() {
		return m.spawnHost(a.ID)
	}
	m.awaitPoll(a.ID)
	hosts := RemoteHosts{p.q}
	// Asked for apart from the start, which may have been canceled.
	proc := HostProcess{Stop: func(ctx context.Context) bool {
		return RemoteHosts{m.there(a.ProjectID, p.q.runner(), p.repo).q}.Stop(ctx, a.ID) == nil
	}}
	if err := hosts.Launch(ctx, a.ID, dir, a.Backend); err != nil {
		m.mu.Lock()
		delete(m.awaitingPoll, a.ID)
		m.mu.Unlock()
		return proc, err
	}
	return proc, nil
}

// needSpawner says that this server cannot start hosts itself.
func (m *Manager) needSpawner(p *place) error {
	switch {
	case p.remote():
		return nil
	case m.cfg.Spawn == nil:
		return errors.New("agent sessions have no host spawner")
	}
	if why := m.localReason(); why != "" {
		return fmt.Errorf("%w: %s", store.ErrUnavailable, why)
	}
	return nil
}

func (m *Manager) localReason() string {
	if m.cfg.LocalReason == nil {
		return ""
	}
	return m.cfg.LocalReason()
}

// Unavailable says why no session can start anywhere, "" when the server or a
// Remote Runner that the owner listed can run one. Which of them a project uses
// is looked at when a session starts.
func (m *Manager) Unavailable(ctx context.Context) string {
	why := m.localReason()
	if why == "" || !m.cfg.RemoteSessions {
		return why
	}
	listed, err := m.st.RemoteRunnerListed(ctx)
	if err != nil {
		slog.Error("look for a listed runner", "err", err)
	}
	if listed {
		return ""
	}
	return why
}

// needHost says that the machine of a session cannot start a host now, for what
// first stops the one that runs.
func (m *Manager) needHost(ctx context.Context, a *model.AgentSession) error {
	pl, err := m.sessionPlace(ctx, a)
	if err != nil {
		return err
	}
	if err := m.needSpawner(pl); err != nil || !pl.remote() {
		return err
	}
	if err := m.st.CheckRunnerNotRevoked(ctx, a.RunnerID); err != nil {
		return err
	}
	why, err := m.st.RunnerUnavailable(ctx, a.ProjectID, a.RunnerID, model.RunnerJobSessionLaunch)
	if err == nil && why != "" {
		err = fmt.Errorf("%w: %s", store.ErrUnavailable, why)
	}
	return err
}

// offline reports whether err means that the runner could not be asked now.
func offline(err error) bool { return errors.Is(err, store.ErrUnavailable) }
