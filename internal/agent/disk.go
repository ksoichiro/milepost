package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"sort"
	"sync"

	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/store"
)

// diskWalkers bounds how many worktrees the disk screen measures at once: the
// work is disk bound and a wider fan-out only slows the owner's machine.
const diskWalkers = 4

// diskEntry is one worktree found for the disk screen, before it is measured.
type diskEntry struct {
	path       string
	branch     string
	repo       string
	prefix     string
	localFiles []string
	registered bool
}

// diskEntries lists the linked worktrees of every project's repository, then
// the directories under the worktree root that no repository lists.
func (m *Manager) diskEntries(ctx context.Context) ([]diskEntry, error) {
	projects, err := m.st.ListProjects(ctx, false)
	if err != nil {
		return nil, err
	}
	var repos []string
	var owners []*model.Project
	for i := range projects {
		p := &projects[i]
		if p.RepoPath == nil || *p.RepoPath == "" {
			continue
		}
		repos, owners = append(repos, *p.RepoPath), append(owners, p)
	}
	if repos, err = m.cfg.Worktrees.ResolvePaths(ctx, repos); err != nil {
		return nil, err
	}
	var out []diskEntry
	seenRepo := map[string]bool{}
	known := map[string]bool{}
	for i, repo := range repos {
		p := owners[i]
		if seenRepo[repo] || m.cfg.RepoReader.CheckDir(ctx, repo) != nil {
			continue
		}
		seenRepo[repo] = true
		list, err := m.cfg.Worktrees.ListLinked(ctx, repo)
		if err != nil {
			// One broken repository must not hide the others.
			slog.Warn("list worktrees for the disk screen", "project", p.Prefix, "err", err)
			continue
		}
		paths := make([]string, len(list))
		for j, w := range list {
			paths[j] = w.Path
		}
		if paths, err = m.cfg.Worktrees.ResolvePaths(ctx, paths); err != nil {
			return nil, err
		}
		for j, c := range paths {
			if known[c] {
				continue
			}
			known[c] = true
			out = append(out, diskEntry{path: c, branch: list[j].Branch, repo: repo, prefix: p.Prefix,
				localFiles: p.AgentLocalFiles, registered: true})
		}
	}
	// <root>/<project>/<name>: a directory there that git does not list is a
	// leftover of a removed worktree.
	dirs, err := m.cfg.Worktrees.ListUnderRoot(ctx)
	if err != nil {
		return nil, err
	}
	for _, c := range dirs {
		if !known[c] {
			out = append(out, diskEntry{path: c})
		}
	}
	return out, nil
}

// sessionsByPath returns the newest task session of each worktree, by its
// resolved path.
func (m *Manager) sessionsByPath(ctx context.Context) (map[string]model.WorktreeSession, error) {
	sessions, err := m.st.WorktreeSessions(ctx)
	if err != nil {
		return nil, err
	}
	paths := slices.Collect(maps.Keys(sessions))
	resolved, err := m.cfg.Worktrees.ResolvePaths(ctx, paths)
	if err != nil {
		return nil, err
	}
	out := make(map[string]model.WorktreeSession, len(sessions))
	for i, p := range resolved {
		out[p] = sessions[paths[i]]
	}
	return out, nil
}

// WorktreeDisk measures every worktree of every project for the disk screen,
// largest first.
func (m *Manager) WorktreeDisk(ctx context.Context) (*model.DiskReport, error) {
	entries, err := m.diskEntries(ctx)
	if err != nil {
		return nil, err
	}
	sessions, err := m.sessionsByPath(ctx)
	if err != nil {
		return nil, err
	}
	branches, err := m.branchStates(ctx, entries)
	if err != nil {
		return nil, err
	}
	rows := make([]model.DiskWorktree, len(entries))
	errs := make([]error, len(entries))
	var wg sync.WaitGroup
	sem := make(chan struct{}, diskWalkers)
	for i := range entries {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			rows[i], errs[i] = m.measure(ctx, entries[i], sessions)
			rows[i].BranchState = branches[i]
		}()
	}
	wg.Wait()
	if err := errors.Join(append(errs, ctx.Err())...); err != nil {
		return nil, err
	}
	sort.SliceStable(rows, func(a, b int) bool { return rows[a].SizeBytes > rows[b].SizeBytes })
	free, total := m.cfg.Worktrees.FreeSpace(ctx)
	return &model.DiskReport{FreeBytes: free, TotalBytes: total, Worktrees: rows}, nil
}

// branchStates returns the branch state of each entry, empty for one without a
// branch. The branches of a repository are judged together.
func (m *Manager) branchStates(ctx context.Context, entries []diskEntry) ([]string, error) {
	byRepo := map[string][]int{}
	for i, e := range entries {
		if e.branch != "" {
			byRepo[e.repo] = append(byRepo[e.repo], i)
		}
	}
	out := make([]string, len(entries))
	for repo, idx := range byRepo {
		names := make([]string, len(idx))
		for j, i := range idx {
			names[j] = entries[i].branch
		}
		states, err := m.st.BranchStates(ctx, repo, names)
		if err != nil {
			return nil, err
		}
		for j, i := range idx {
			out[i] = states[j]
		}
	}
	return out, nil
}

func (m *Manager) measure(ctx context.Context, e diskEntry, sessions map[string]model.WorktreeSession) (model.DiskWorktree, error) {
	u, err := m.cfg.Worktrees.Measure(ctx, e.path, e.registered)
	if err != nil {
		return model.DiskWorktree{}, err
	}
	row := model.DiskWorktree{Path: e.path, ProjectPrefix: e.prefix, Branch: e.branch, Registered: e.registered,
		SizeBytes: u.SizeBytes, IgnoredBytes: u.IgnoredBytes, Dirty: u.Dirty}
	working := false
	if s, ok := sessions[e.path]; ok {
		row.Session = &s
		switch s.State {
		case model.AgentStarting, model.AgentRunning, model.AgentRequiresAction:
			working = true
		}
	}
	if !e.registered {
		switch {
		case working:
			row.BlockedReason = "The agent is working"
		case u.HoldsFiles:
			row.BlockedReason = "Not a git worktree and not empty: remove it by hand"
		case row.Session != nil && row.Session.State != model.AgentFinished:
			// RemoveWorktreeNow refuses it, and finishing would keep the
			// directory because git does not know it.
			row.BlockedReason = "The session of " + row.Session.TaskDisplayID + " is not finished: finish it on the task first"
		default:
			row.CanRemove = true
		}
		return row, nil
	}
	row.CanClean, row.CanRemove = !working, !working
	if working {
		row.BlockedReason = "The agent is working"
	}
	if row.CanRemove && row.Dirty {
		row.CanRemove = false
		row.BlockedReason = "Uncommitted changes: commit or discard them first"
	}
	return row, nil
}

// findDiskEntry returns the entry for path from a fresh listing. Only a path
// that the listing contains is ever acted on.
func (m *Manager) findDiskEntry(ctx context.Context, path string) (diskEntry, error) {
	resolved, err := m.cfg.Worktrees.ResolvePaths(ctx, []string{path})
	if err != nil {
		return diskEntry{}, err
	}
	want := resolved[0]
	entries, err := m.diskEntries(ctx)
	if err != nil {
		return diskEntry{}, err
	}
	for _, e := range entries {
		if e.path == want {
			return e, nil
		}
	}
	return diskEntry{}, fmt.Errorf("%w: worktree %s", store.ErrNotFound, path)
}

// sessionAt returns the newest task session that owns path.
func (m *Manager) sessionAt(ctx context.Context, path string) (*model.WorktreeSession, error) {
	sessions, err := m.sessionsByPath(ctx)
	if err != nil {
		return nil, err
	}
	if s, ok := sessions[path]; ok {
		return &s, nil
	}
	return nil, nil
}

// StopHost ends the host of an idle session and keeps its worktree, so the
// session shows stopped and Continue resumes it. Only an idle session may be
// stopped: no turn is cut off.
func (m *Manager) StopHost(ctx context.Context, sessionID string) error {
	a, err := m.st.GetAgentSession(ctx, sessionID)
	if err != nil {
		return err
	}
	if err := m.stoppable(a); err != nil {
		return err
	}
	release, err := m.lockResume(ctx, sessionID)
	if err != nil {
		return err
	}
	defer release()
	return m.stopLocked(context.WithoutCancel(ctx), sessionID)
}

func (m *Manager) stoppable(a *model.AgentSession) error {
	if a.State != model.AgentIdle {
		return fmt.Errorf("%w: only an idle session can be stopped (it is %s)", store.ErrConflict, a.State)
	}
	return nil
}

// stopLocked stops the host of the idle session. The caller holds lockResume.
func (m *Manager) stopLocked(bg context.Context, sessionID string) error {
	cur, err := m.st.GetAgentSession(bg, sessionID)
	if err != nil {
		return err
	}
	if err := m.stoppable(cur); err != nil {
		return err
	}
	if !m.stopAndWait(bg, *cur) || !m.waitHostGone(bg, sessionID, nil) {
		slog.Warn("agent host did not stop", "session", sessionID)
		return errHostWillNotStop
	}
	// The owner took the session over: a pending auto resume would otherwise
	// start a host in a tree that was just cleaned.
	if err := m.st.ClearAgentResume(bg, sessionID); err != nil {
		return err
	}
	m.Notify(sessionID)
	return nil
}

// CleanWorktreeNow deletes the ignored files of the worktree at path for the
// disk screen and returns the bytes freed. A session's worktree is claimed like
// a Continue or a finish, so no host starts in the tree meanwhile. An idle
// session's host is stopped first, a working one is store.ErrConflict.
func (m *Manager) CleanWorktreeNow(ctx context.Context, path string) (int64, error) {
	e, err := m.findDiskEntry(ctx, path)
	if err != nil {
		return 0, err
	}
	if !e.registered {
		return 0, fmt.Errorf("%w: %s is not a git worktree", store.ErrConflict, e.path)
	}
	if err := m.checkRepoPath(e.repo); err != nil {
		return 0, err
	}
	ws, err := m.sessionAt(ctx, e.path)
	if err != nil {
		return 0, err
	}
	files := e.localFiles
	var a *model.AgentSession
	if ws != nil {
		if a, err = m.st.GetAgentSession(ctx, ws.SessionID); err != nil {
			return 0, err
		}
		if err := cleanableState(a); err != nil {
			return 0, err
		}
		var unlock func()
		if unlock, err = m.claimTask(ctx, ws.TaskID, a.ID); err != nil {
			return 0, err
		}
		defer unlock()
		// Read again under the claims: it may have been resumed or finished
		// while this waited.
		if a, err = m.st.GetAgentSession(ctx, a.ID); err != nil {
			return 0, err
		}
		if err := cleanableState(a); err != nil {
			return 0, err
		}
		if a.State == model.AgentIdle {
			if err := m.stopLocked(context.WithoutCancel(ctx), a.ID); err != nil {
				return 0, err
			}
		}
		// The task's own setting wins over the project list read above.
		if _, fs, ok := m.localFilesOf(ctx, a.ID); ok {
			files = fs
		}
	}
	cctx, cancel := context.WithTimeout(ctx, worktreeCleanTimeout)
	defer cancel()
	freed, found, err := m.cfg.Worktrees.CleanIgnored(cctx, e.path, files)
	// A clean that failed or timed out may have removed local files already.
	if found {
		warn := m.cfg.Worktrees.CopyLocalFiles(ctx, e.repo, e.path, files)
		if a != nil {
			m.appendWarnings(ctx, a.ID, warn)
		}
	}
	if err != nil {
		return 0, err
	}
	if found && a != nil {
		payload, _ := json.Marshal(map[string]any{
			"worktree":    e.path,
			"freed_bytes": freed,
			"message":     fmt.Sprintf("Removed ignored files from the worktree to free %s. Your commits and other files are kept, and local files were copied in again.", humanBytes(freed)),
		})
		if err := m.st.AppendHostEvent(ctx, a.ID, "host/worktree_cleaned", payload, m.spoolMaxSeq(a.ID)); err != nil {
			slog.Error("record worktree cleanup", "session", a.ID, "err", err)
		} else {
			m.Notify(a.ID)
		}
	}
	return freed, nil
}

// cleanableState refuses a session whose agent is working or starting.
func cleanableState(a *model.AgentSession) error {
	switch a.State {
	case model.AgentStarting, model.AgentRunning, model.AgentRequiresAction:
		return fmt.Errorf("%w: the agent is working (%s)", store.ErrConflict, a.State)
	}
	return nil
}

// claimTask takes the claims cleanWorktree takes, so no start, finish,
// auto merge or Continue runs in the tree meanwhile.
func (m *Manager) claimTask(ctx context.Context, taskID, sessionID string) (func(), error) {
	unlockStart, ok := m.lockStart(taskID)
	if !ok {
		return nil, fmt.Errorf("%w: the task is busy, try again in a moment", store.ErrConflict)
	}
	if !m.am.take(taskID) {
		unlockStart()
		return nil, fmt.Errorf("%w: the task is being merged, try again in a moment", store.ErrConflict)
	}
	release, err := m.lockResume(ctx, sessionID)
	if err != nil {
		m.am.release(taskID)
		unlockStart()
		return nil, err
	}
	return func() {
		release()
		m.am.release(taskID)
		unlockStart()
	}, nil
}

// RemoveWorktreeNow removes a worktree no session owns, or an empty directory
// git does not list. A dirty worktree is store.ErrConflict and stays. The
// branch is kept. The worktree of a session that is not finished goes through
// Finish instead.
func (m *Manager) RemoveWorktreeNow(ctx context.Context, path string) error {
	e, err := m.findDiskEntry(ctx, path)
	if err != nil {
		return err
	}
	ws, err := m.sessionAt(ctx, e.path)
	if err != nil {
		return err
	}
	// A finished session keeps its worktree only when the finish could not
	// remove it, and a second finish would find nothing to do.
	if ws != nil && ws.State != model.AgentFinished {
		return fmt.Errorf("%w: the worktree belongs to %s, finish the task instead", store.ErrConflict, ws.TaskDisplayID)
	}
	if !e.registered {
		return m.cfg.Worktrees.RemoveEmpty(ctx, e.path)
	}
	if err := m.checkRepoPath(e.repo); err != nil {
		return err
	}
	err = m.cfg.Worktrees.Remove(ctx, e.repo, e.path, e.branch, false)
	if errors.Is(err, ErrWorktreeDirty) {
		return fmt.Errorf("%w: %v", store.ErrConflict, err)
	}
	return err
}
