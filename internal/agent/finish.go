package agent

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/preview"
	"github.com/ksoichiro/milepost/internal/store"
)

// ErrMergeFailed means gh could not merge a pull request. Pull requests
// merged before it stay merged; FinishError lists them.
var ErrMergeFailed = errors.New("merging the pull request failed")

// FinishError is a Finish that failed after merging some pull requests, so
// the caller can tell the owner which ones are already merged.
type FinishError struct {
	Err    error
	Merged []string
}

func (e *FinishError) Error() string { return e.Err.Error() }
func (e *FinishError) Unwrap() error { return e.Err }

func mergedNote(merged []string) string {
	if len(merged) == 0 {
		return ""
	}
	return " (already merged: " + strings.Join(merged, ", ") + ")"
}

// PreviewURL returns the URL of the running preview of the worktree, or nil.
func (m *Manager) PreviewURL(worktree string) *string {
	reg := m.cfg.Previews
	if reg.Root == "" {
		reg = preview.DefaultRegistry()
	}
	entries, err := reg.List()
	if err != nil {
		return nil
	}
	worktree = canonical(worktree)
	for _, e := range entries {
		if canonical(e.Worktree) == worktree && e.Running() {
			u := preview.PublicURL(reg, e)
			return &u
		}
	}
	return nil
}

// Changes lists the files that differ from the session's base. A session
// whose worktree is gone has none.
func (m *Manager) Changes(ctx context.Context, sessionID string) ([]Change, error) {
	a, pl, there, err := m.sessionWorktree(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	if !there {
		return []Change{}, nil
	}
	return pl.worktrees.Changes(ctx, a.WorktreePath, a.BaseCommit)
}

// Files lists every file of the session's worktree, changed or not. A session
// whose worktree is gone has none.
func (m *Manager) Files(ctx context.Context, sessionID string) (WorktreeFiles, error) {
	a, pl, there, err := m.sessionWorktree(ctx, sessionID)
	if err != nil {
		return WorktreeFiles{}, err
	}
	if !there {
		return WorktreeFiles{Files: []string{}}, nil
	}
	return pl.worktrees.Files(ctx, a.WorktreePath)
}

// sessionWorktree is worktreeThere for a session ID. A chat is an error.
func (m *Manager) sessionWorktree(ctx context.Context, sessionID string) (*model.AgentSession, *place, bool, error) {
	a, err := m.st.GetAgentSession(ctx, sessionID)
	if err != nil {
		return nil, nil, false, err
	}
	if a.Kind == model.AgentKindChat {
		return nil, nil, false, fmt.Errorf("%w: agent session %s is a chat, it has no worktree", store.ErrInvalid, sessionID)
	}
	pl, there, err := m.worktreeThere(ctx, a)
	return a, pl, there, err
}

// worktreeThere reports whether the session still has a worktree to read, and
// where.
func (m *Manager) worktreeThere(ctx context.Context, a *model.AgentSession) (*place, bool, error) {
	if a.State == model.AgentFinished || a.RunnerID == "" {
		return nil, false, nil
	}
	pl, err := m.sessionPlace(ctx, a)
	if err != nil {
		return nil, false, err
	}
	st, err := pl.worktrees.Check(ctx, a.WorktreePath)
	return pl, st.Dir, err
}

func (m *Manager) github() GitHub {
	if m.cfg.GitHub == nil {
		return UnavailableGitHub{Err: errors.New("gh is not available")}
	}
	return m.cfg.GitHub
}

// sessionPRs returns the task's pull requests that belong to the session:
// recorded with its ID or on its branch (design 4.10).
func sessionPRs(d *model.TaskDetail, a model.AgentSession) []model.PullRequest {
	var out []model.PullRequest
	for _, pr := range d.PullRequests {
		if belongsTo(pr, a) {
			out = append(out, pr)
		}
	}
	return out
}

func belongsTo(pr model.PullRequest, a model.AgentSession) bool {
	return pr.AgentID == a.ID || (a.Branch != "" && pr.Branch == a.Branch)
}

// FinishCandidates returns the task's pull requests that are open on GitHub
// and belong to any of its sessions, with their check state (design 4.10).
// A pull request GitHub does not know is left out; one gh could not check is
// listed as not mergeable with the error as its reason.
func (m *Manager) FinishCandidates(ctx context.Context, id model.DisplayID) ([]PRStatus, error) {
	d, err := m.st.GetTask(ctx, id)
	if err != nil {
		return nil, err
	}
	return m.candidates(ctx, d)
}

func (m *Manager) candidates(ctx context.Context, d *model.TaskDetail) ([]PRStatus, error) {
	pl, proj, err := m.taskSource(ctx, d)
	if err != nil {
		return nil, err
	}
	local, err := m.mergesLocally(pl, proj)
	if err != nil {
		return nil, err
	}
	patterns := model.EffectiveInstructionPaths(proj.InstructionPaths)
	if local {
		return m.withAutoMergeFailure(ctx, d, m.branchCandidates(ctx, d, pl, proj.AutoMerge, patterns)), nil
	}
	// Only the auto-merge gates use the prerequisite here: pull requests have
	// never been held back by it.
	var first string
	if autoMergeOn(proj.AutoMerge) {
		first = m.unmergedPrerequisite(ctx, d)
	}
	out := []PRStatus{}
	// In the order the PRs were recorded, whichever session found them.
	for _, pr := range d.PullRequests {
		if !slices.ContainsFunc(d.AgentSessions, func(a model.AgentSession) bool { return belongsTo(pr, a) }) {
			continue
		}
		s, err := pl.github.View(ctx, pr.URL)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			// One pull request gh cannot check must not block finishing:
			// it is listed as not mergeable and the rest stay usable.
			u := uncheckedPR(pr.URL, err)
			u.AutoMerge = evaluateAutoMerge(autoMergeInput{mode: proj.AutoMerge, filesErr: err, mergeReason: u.Reason})
			out = append(out, u)
			continue
		}
		if s.State == "OPEN" {
			s.InstructionFiles = []string{}
			mergeReason := s.Reason
			lister, canList := pl.github.(PRFiles)
			var files []string
			filesErr := errFilesUnknown
			if canList && (s.Mergeable || autoMergeOn(proj.AutoMerge)) {
				files, filesErr = lister.Files(ctx, pr.URL)
			}
			if canList && s.Mergeable {
				if filesErr != nil {
					// Not knowing what the pull request changes must not let it through.
					s.Reason, s.Mergeable = "Could not check: "+firstLine(filesErr), false
				}
				s.InstructionFiles = model.MatchInstructionPaths(patterns, files)
			}
			size := s.Size
			var check *model.BranchCheck
			if b, ok := prBranch(d, pr); ok {
				check = checkFor(b, s.HeadSHA)
			}
			s.AutoMerge = evaluateAutoMerge(autoMergeInput{mode: proj.AutoMerge, files: files, filesErr: filesErr,
				patterns: patterns, prerequisite: first, mergeReason: mergeReason,
				size: func() (model.DiffSize, error) { return size, nil }, check: check,
				verdict: verdictFor(d, s.HeadSHA), checkSource: proj.AutoMergeCheckSource, ci: s.Checks,
				author: &prAuthor{login: s.Author, owner: s.Owner}})
			out = append(out, s)
		}
	}
	return m.withAutoMergeFailure(ctx, d, out), nil
}

// firstLine is the first line of err, cut to maxCheckErr runes.
func firstLine(err error) string {
	msg, _, _ := strings.Cut(strings.TrimSpace(err.Error()), "\n")
	if r := []rune(msg); len(r) > maxCheckErr {
		msg = string(r[:maxCheckErr]) + "..."
	}
	return msg
}

// MergeOption changes how a finish or merge request is checked.
type MergeOption func(*mergeOpts)

type mergeOpts struct{ confirmInstructions bool }

// ConfirmInstructionChanges says the owner saw which instruction files a
// candidate changes and accepts merging it.
func ConfirmInstructionChanges() MergeOption {
	return func(o *mergeOpts) { o.confirmInstructions = true }
}

func newMergeOpts(opts []MergeOption) mergeOpts {
	var o mergeOpts
	for _, f := range opts {
		f(&o)
	}
	return o
}

// maxCheckErr bounds the gh error quoted in a PRStatus reason.
const maxCheckErr = 200

// uncheckedPR is a pull request whose status gh could not report.
func uncheckedPR(url string, err error) PRStatus {
	msg, _, _ := strings.Cut(strings.TrimSpace(err.Error()), "\n")
	if r := []rune(msg); len(r) > maxCheckErr {
		msg = string(r[:maxCheckErr]) + "..."
	}
	s := PRStatus{URL: url, Reason: "Could not check: " + msg, InstructionFiles: []string{}}
	if i := strings.LastIndex(url, "/pull/"); i >= 0 {
		s.Number, _ = strconv.ParseInt(strings.TrimSuffix(url[i+len("/pull/"):], "/"), 10, 64)
	}
	return s
}

// FinishResult is what a finish job did.
type FinishResult struct {
	Task          *model.TaskDetail `json:"task"`
	Merged        []string          `json:"merged"`
	KeptWorktrees []string          `json:"kept_worktrees" doc:"Worktrees that were not removed, for example because they have uncommitted changes"`
}

// SetFinishHook sets the function the finish goroutine calls after its job row
// is completed, whether the job succeeded or failed.
func (m *Manager) SetFinishHook(fn func(job model.AgentJob)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.finishHook = fn
}

// StartFinish checks the request, takes the task lock, records a running job
// and runs the rest in a goroutine (design 4.10): it merges the selected pull
// requests, moves the task to the status, stops the hosts of its unfinished
// sessions, removes their worktrees and finishes them. It returns the running
// job. A pull request that is not one of the FinishCandidates, or cannot be
// merged, is store.ErrInvalid, except one that is already merged: a retry after
// a partial failure counts it as merged and skips it. The errors before the job
// exists are store.ErrNotFound, store.ErrInvalid and store.ErrConflict. A
// failure afterwards is recorded on the job and as a comment on the task.
func (m *Manager) StartFinish(ctx context.Context, actor string, id model.DisplayID, merge []string, status, method string, opts ...MergeOption) (*model.AgentJob, error) {
	d, toMerge, merged, unlock, err := m.prepareFinish(ctx, id, merge, status, opts...)
	if err != nil {
		return nil, err
	}
	// Checked before the job exists, like the merge URLs: a merge cannot be undone.
	if method, err = m.mergeMethod(ctx, d, method); err != nil {
		unlock()
		return nil, err
	}
	// The request may end any moment after this returns, and a merge cannot be
	// undone, so the job must not depend on its context.
	bg := context.WithoutCancel(ctx)
	job, err := m.st.CreateAgentJob(bg, actor, id, model.AgentJobFinish, merge, status)
	if err != nil {
		unlock()
		return nil, err
	}
	if bg, err = m.planFinish(bg, d, job, finishPlan{ToMerge: toMerge, Merged: merged, Status: status, Method: method}); err != nil {
		unlock()
		return nil, err
	}
	go func() {
		defer unlock()
		// runFinishRecovered covers the merge steps. This covers the rest of the
		// job (recording, notifying), where a panic would still end the server.
		defer func() {
			if r := recover(); r != nil {
				slog.Error("finish job panicked after the merge steps", "job", job.ID, "panic", r, "stack", string(debug.Stack()))
			}
		}()
		_, _ = m.runFinishJob(bg, actor, id, d, toMerge, merged, status, method, job)
	}()
	return job, nil
}

// runFinishJob runs the finish and completes job with its outcome, which it
// also returns.
func (m *Manager) runFinishJob(ctx context.Context, actor string, id model.DisplayID, d *model.TaskDetail, toMerge, merged []string, status, method string, job *model.AgentJob) (*FinishResult, error) {
	res, err := m.runFinishRecovered(ctx, actor, id, d, toMerge, merged, status, method)
	var done []string
	var kept []string
	var jobErr string
	if err != nil {
		jobErr = err.Error()
		done = mergedBefore(err)
		if _, cerr := m.st.AddComment(ctx, actor, id, model.CreateCommentInput{Body: "Finish failed: " + jobErr}); cerr != nil {
			slog.Error("record finish failure", "task", d.DisplayID, "err", cerr)
		}
	} else {
		done, kept = res.Merged, res.KeptWorktrees
	}
	// Only the merges were for as long as it takes.
	ctx = withoutWork(ctx)
	defer m.releaseWork(ctx, finishWork(job.ID))
	completed, cerr := m.st.CompleteAgentJob(ctx, job.ID, done, kept, jobErr)
	if cerr != nil {
		slog.Error("complete agent job", "job", job.ID, "task", d.DisplayID, "err", cerr)
		// Left running, the row would disable Merge and finish and keep the UI
		// polling until a restart. Record a failure for this job instead, with
		// what was merged, so the owner sees it and can retry.
		reason := "could not record the result: " + cerr.Error()
		if jobErr != "" {
			reason = jobErr + "; " + reason
		}
		completed, cerr = m.st.CompleteAgentJob(ctx, job.ID, done, kept, reason)
		if cerr != nil {
			slog.Error("fail agent job", "job", job.ID, "task", d.DisplayID, "err", cerr)
			return res, err
		}
	}
	// Only a failure pushes: the owner starts a finish by hand and sees it
	// succeed, but may have closed the tab by the time it fails.
	if completed.State == model.AgentJobFailed {
		m.st.NotifyAgent(model.AgentAttention{SessionID: job.ID, DisplayID: d.DisplayID, ProjectPrefix: id.Prefix, Title: d.Title, Badge: "finish_failed", Reason: completed.Error})
	}
	m.callFinishHook(*completed)
	return res, err
}

// mergedBefore returns what was merged before a finish or a merge failed.
func mergedBefore(err error) []string {
	var fe *FinishError
	if errors.As(err, &fe) {
		return fe.Merged
	}
	return nil
}

// runFinishRecovered is runFinish with a panic turned into an error. The job
// runs in its own goroutine, where net/http's recovery does not reach, so an
// unrecovered panic would take the whole server down.
func (m *Manager) runFinishRecovered(ctx context.Context, actor string, id model.DisplayID, d *model.TaskDetail, toMerge, merged []string, status, method string) (res *FinishResult, err error) {
	defer func() {
		if r := recover(); r != nil {
			slog.Error("finish job panicked", "task", d.DisplayID, "panic", r, "stack", string(debug.Stack()))
			res, err = nil, fmt.Errorf("finish panicked: %v", r)
		}
	}()
	return m.runFinish(ctx, actor, id, d, toMerge, merged, status, method)
}

// mergeMethod is the method to merge the task's pull requests with: the one
// the request names, else the project's, else the server-wide one (design:
// merge method). An unknown requested method is store.ErrInvalid.
func (m *Manager) mergeMethod(ctx context.Context, d *model.TaskDetail, requested string) (string, error) {
	if requested != "" {
		if !model.ValidMergeMethod(requested) {
			return "", fmt.Errorf("%w: merge_method %q must be merge, squash or rebase", store.ErrInvalid, requested)
		}
		return requested, nil
	}
	return m.st.EffectiveMergeMethod(ctx, d.ProjectID)
}

// prepareFinish is the checking part of Finish: everything up to and including
// validating the merge URLs. On success the caller holds the task lock and
// must call unlock.
func (m *Manager) prepareFinish(ctx context.Context, id model.DisplayID, merge []string, status string, opts ...MergeOption) (d *model.TaskDetail, toMerge, merged []string, unlock func(), err error) {
	d, err = m.st.GetTask(ctx, id)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	// Checked before any merge, which cannot be undone.
	if status != "" {
		statuses, err := m.st.ListStatuses(ctx, d.Prefix)
		if err != nil {
			return nil, nil, nil, nil, err
		}
		if !slices.ContainsFunc(statuses, func(s model.Status) bool { return s.Name == status }) {
			return nil, nil, nil, nil, fmt.Errorf("%w: unknown status %q", store.ErrInvalid, status)
		}
	}
	unlock, ok := m.lockStart(d.ID)
	if !ok {
		return nil, nil, nil, nil, fmt.Errorf("%w: an agent session is being started or finished on %s", store.ErrConflict, d.DisplayID)
	}
	// Nothing to merge and no session to tidy up: finishing would only move the
	// task to Done and write a comment. Same rule as Merge with an empty list.
	if len(merge) == 0 && !slices.ContainsFunc(d.AgentSessions, func(a model.AgentSession) bool { return a.State != model.AgentFinished }) {
		unlock()
		return nil, nil, nil, nil, fmt.Errorf("%w: nothing to finish: no unfinished agent session on %s and nothing to merge", store.ErrInvalid, d.DisplayID)
	}
	toMerge, merged, err = m.checkMergeList(ctx, d, merge, opts...)
	if err != nil {
		unlock()
		return nil, nil, nil, nil, err
	}
	if err := m.checkNoOpenLeft(ctx, d, toMerge); err != nil {
		unlock()
		return nil, nil, nil, nil, err
	}
	return d, toMerge, merged, unlock, nil
}

// checkNoOpenLeft rejects a finish that would leave a session pull request
// open on GitHub: its work would be orphaned once the worktree is gone. Only a
// pull request gh confirmed OPEN counts, so one gh could not check does not
// block finishing (design 4.10). It reads GitHub again instead of trusting the
// state saved on the task, which lags behind the watcher.
func (m *Manager) checkNoOpenLeft(ctx context.Context, d *model.TaskDetail, toMerge []string) error {
	cands, err := m.candidates(ctx, d)
	if err != nil {
		return err
	}
	var left []string
	for _, c := range cands {
		if c.State == "OPEN" && !slices.Contains(toMerge, c.URL) && !leavesEmptyBranch(ctx, d, c.URL) {
			left = append(left, c.URL)
		}
	}
	if len(left) > 0 {
		return fmt.Errorf("%w: merge or close the open pull request(s) first: %s", store.ErrInvalid, strings.Join(left, ", "))
	}
	return nil
}

// checkMergeList checks that every URL in merge is a mergeable finish
// candidate, or a session pull request merged already (a retry after a partial
// merge). It returns the URLs still to merge and the ones merged already,
// shared by finish and merge only.
func (m *Manager) checkMergeList(ctx context.Context, d *model.TaskDetail, merge []string, opts ...MergeOption) (toMerge, merged []string, err error) {
	if len(merge) == 0 {
		return nil, nil, nil
	}
	o := newMergeOpts(opts)
	cands, err := m.candidates(ctx, d)
	if err != nil {
		return nil, nil, err
	}
	for _, u := range merge {
		if slices.Contains(toMerge, u) || slices.Contains(merged, u) {
			continue
		}
		i := slices.IndexFunc(cands, func(c PRStatus) bool { return c.URL == u })
		if i < 0 {
			// A retry after a partial merge lists PRs that are merged now.
			if m.isMergedSessionPR(ctx, d, u) {
				merged = append(merged, u)
				continue
			}
			return nil, nil, fmt.Errorf("%w: %s is not an open pull request of this task's agent sessions", store.ErrInvalid, u)
		}
		if !cands[i].Mergeable {
			return nil, nil, fmt.Errorf("%w: %s cannot be merged: %s", store.ErrInvalid, u, cands[i].Reason)
		}
		// Checked before any merge, which cannot be undone.
		if files := cands[i].InstructionFiles; len(files) > 0 && !o.confirmInstructions {
			return nil, nil, fmt.Errorf("%w: %s changes files that alter what agents are told or allowed to do (%s); confirm_instruction_changes is required", store.ErrInvalid, u, strings.Join(files, ", "))
		}
		toMerge = append(toMerge, u)
	}
	return toMerge, merged, nil
}

// mergeLoop merges toMerge in order after the already merged ones, then
// restarts the sibling watches. stopped starts the comment that names the pull
// requests merged before a failure. It returns a non-nil slice, and a
// *FinishError carrying the merged URLs when a merge fails.
func (m *Manager) mergeLoop(bg context.Context, actor string, id model.DisplayID, d *model.TaskDetail, toMerge, merged []string, stopped, method string) ([]string, error) {
	mergedNow := 0
	for _, u := range toMerge {
		var err error
		if strings.HasPrefix(u, BranchURLPrefix) {
			err = m.mergeBranch(bg, d, u)
		} else {
			err = m.mergePR(bg, d, u, method)
		}
		if err != nil {
			if mergedNow > 0 {
				note := fmt.Sprintf("%s: merged %s, then merging %s failed.", stopped, strings.Join(merged, ", "), u)
				if _, cerr := m.st.AddComment(bg, actor, id, model.CreateCommentInput{Body: note}); cerr != nil {
					slog.Error("record partial merge", "task", d.DisplayID, "merged", merged, "err", cerr)
				}
			}
			m.restartSiblingWatches(bg, d, merged)
			// An empty list, not nil, so the API never answers "merged": null.
			if merged == nil {
				merged = []string{}
			}
			return nil, &FinishError{Err: fmt.Errorf("%w: %s: %v%s", ErrMergeFailed, u, err, mergedNote(merged)), Merged: merged}
		}
		m.recordOwnerMerge(withoutWork(bg), id, d, u)
		merged = append(merged, u)
		mergedNow++
	}
	m.restartSiblingWatches(bg, d, merged)
	if merged == nil {
		merged = []string{}
	}
	return merged, nil
}

// recordOwnerMerge remembers the merge commit of the merge the owner just made
// at u, so the Merged view does not ask them to review it. Best effort, like
// the auto-merge record: the merge is done, and a commit that cannot be read
// only leaves the row in the review list.
func (m *Manager) recordOwnerMerge(ctx context.Context, id model.DisplayID, d *model.TaskDetail, u string) {
	commit := ""
	if strings.HasPrefix(u, BranchURLPrefix) {
		after, err := m.st.GetTask(ctx, id)
		if err != nil {
			return
		}
		if b, ok := sessionBranch(after, strings.TrimPrefix(u, BranchURLPrefix)); ok {
			commit = b.Merge.MergeCommit
		}
	} else if pl, _, err := m.taskSource(ctx, d); err == nil {
		if mc, ok := pl.github.(PRMergeCommit); ok {
			commit, _ = mc.MergeCommit(ctx, u)
		}
	}
	if commit != "" {
		if err := m.st.RecordOwnerMerge(ctx, id, commit); err != nil {
			slog.Warn("record owner merge", "task", id, "url", u, "err", err)
		}
	}
}

// runFinish is the running part of Finish: merges, status, hosts and
// worktrees, and the comment.
func (m *Manager) runFinish(ctx context.Context, actor string, id model.DisplayID, d *model.TaskDetail, toMerge, merged []string, status, method string) (*FinishResult, error) {
	// From the first merge on, a client leaving must not stop the cleanup.
	bg := context.WithoutCancel(ctx)
	merged, err := m.mergeLoop(bg, actor, id, d, toMerge, merged, "Finishing with agent sessions stopped", method)
	if err != nil {
		return nil, err
	}

	// Finishing works without the runners of the sessions.
	bg = withoutWork(bg)
	kept := []string{}
	for _, a := range d.AgentSessions {
		if a.State == model.AgentFinished {
			continue
		}
		if m.finishSession(bg, id, d, a, merged) {
			continue
		}
		if a.WorktreePath != "" {
			kept = append(kept, a.WorktreePath)
		}
	}

	comment := finishedComment + " without merging."
	if len(merged) > 0 {
		comment = finishedComment + ": merged " + strings.Join(merged, ", ") + "."
	}
	// Same wording as close cleanup: the Job history popover is the only other
	// place that lists these, and it is easy to miss.
	comment += m.keptNote(bg, d.AgentSessions, kept)
	comment += m.laterNote(bg, d.AgentSessions)
	t, err := m.st.RecordAgentFinish(bg, actor, id, comment, status)
	if err != nil {
		slog.Error("record agent finish", "task", d.DisplayID, "merged", merged, "err", err)
		if len(merged) > 0 {
			return nil, &FinishError{Err: fmt.Errorf("%w%s", err, mergedNote(merged)), Merged: merged}
		}
		return nil, err
	}
	for _, a := range d.AgentSessions {
		m.Notify(a.ID)
	}
	if len(kept) > 0 {
		// An exception to "a finish that succeeds does not push": the owner sees
		// the toast only if the tab is still open, and a kept worktree needs
		// cleaning up by hand.
		m.st.NotifyAgent(model.AgentAttention{
			SessionID: d.AgentSessions[len(d.AgentSessions)-1].ID, DisplayID: d.DisplayID, ProjectPrefix: id.Prefix,
			Title: d.Title, Badge: "worktree_kept", Reason: strings.Join(kept, ", "),
		})
	}
	return &FinishResult{Task: t, Merged: merged, KeptWorktrees: kept}, nil
}

// MergeResult is what Merge did.
type MergeResult struct {
	Task   *model.TaskDetail `json:"task"`
	Merged []string          `json:"merged"`
}

// Merge merges the selected pull requests of the task's agent sessions and
// nothing else: sessions, worktrees and the task status stay as they are, so
// the owner can deploy and check before finishing (design: merge only). The
// rules for the URLs and for failures are Finish's, and an empty list is
// store.ErrInvalid because there is nothing else to do.
func (m *Manager) Merge(ctx context.Context, actor string, id model.DisplayID, merge []string, method string, opts ...MergeOption) (*MergeResult, error) {
	if len(merge) == 0 {
		return nil, fmt.Errorf("%w: merge must list at least one pull request", store.ErrInvalid)
	}
	d, err := m.st.GetTask(ctx, id)
	if err != nil {
		return nil, err
	}
	unlock, ok := m.lockStart(d.ID)
	if !ok {
		return nil, fmt.Errorf("%w: an agent session is being started or finished on %s", store.ErrConflict, d.DisplayID)
	}
	handedOver := false
	defer func() {
		if !handedOver {
			unlock()
		}
	}()

	toMerge, merged, err := m.checkMergeList(ctx, d, merge, opts...)
	if err != nil {
		return nil, err
	}
	if method, err = m.mergeMethod(ctx, d, method); err != nil {
		return nil, err
	}
	bg := context.WithoutCancel(ctx)
	pl, _, err := m.taskSource(bg, d)
	if err != nil {
		return nil, err
	}
	if pl.remote() && len(toMerge) > 0 {
		handedOver = true
		return m.mergeRemote(ctx, actor, id, d, finishPlan{ToMerge: toMerge, Merged: merged, Method: method}, unlock)
	}
	return m.runMerge(bg, actor, id, d, toMerge, merged, method)
}

// runMerge is the running part of Merge.
func (m *Manager) runMerge(bg context.Context, actor string, id model.DisplayID, d *model.TaskDetail, toMerge, merged []string, method string) (*MergeResult, error) {
	merged, err := m.mergeLoop(bg, actor, id, d, toMerge, merged, "Merging pull requests from agent sessions stopped", method)
	if err != nil {
		return nil, err
	}
	bg = withoutWork(bg)
	// A retry whose pull requests were all merged already merged nothing now,
	// and the earlier call commented on them.
	if len(toMerge) > 0 {
		comment := mergedComment + strings.Join(merged, ", ") + " from agent sessions."
		if _, err := m.st.AddComment(bg, actor, id, model.CreateCommentInput{Body: comment}); err != nil {
			slog.Error("record merge", "task", d.DisplayID, "merged", merged, "err", err)
			return nil, &FinishError{Err: fmt.Errorf("%w%s", err, mergedNote(merged)), Merged: merged}
		}
	}
	t, err := m.st.GetTask(bg, id)
	if err != nil {
		return nil, &FinishError{Err: fmt.Errorf("%w%s", err, mergedNote(merged)), Merged: merged}
	}
	return &MergeResult{Task: t, Merged: merged}, nil
}

// restartSiblingWatches restarts the watch of the other agent pull requests
// in the project after merges: the base branch moved, and GitHub recomputes
// their mergeability only some time later.
func (m *Manager) restartSiblingWatches(ctx context.Context, d *model.TaskDetail, merged []string) {
	for _, u := range merged {
		i := slices.IndexFunc(d.PullRequests, func(p model.PullRequest) bool { return p.URL == u })
		if i < 0 {
			continue
		}
		if err := m.st.RestartSiblingPullRequestWatches(ctx, d.ID, d.PullRequests[i].ID); err != nil {
			slog.Error("restart sibling pull request watches", "task", d.DisplayID, "url", u, "err", err)
		}
	}
}

// isMergedSessionPR reports whether u is a PR of one of the task's sessions
// that GitHub says is merged.
func (m *Manager) isMergedSessionPR(ctx context.Context, d *model.TaskDetail, u string) bool {
	pl, p, err := m.taskSource(ctx, d)
	if err != nil {
		return false
	}
	if local, err := m.mergesLocally(pl, p); err == nil && local {
		b, ok := sessionBranch(d, strings.TrimPrefix(u, BranchURLPrefix))
		return ok && strings.HasPrefix(u, BranchURLPrefix) && branchIsMerged(b)
	}
	for _, pr := range d.PullRequests {
		if pr.URL != u || !slices.ContainsFunc(d.AgentSessions, func(a model.AgentSession) bool { return belongsTo(pr, a) }) {
			continue
		}
		s, err := pl.github.View(ctx, u)
		return err == nil && s.State == "MERGED"
	}
	return false
}

// finishSession stops the session's host and removes its worktree. It reports
// false when the worktree stays.
func (m *Manager) finishSession(ctx context.Context, id model.DisplayID, d *model.TaskDetail, a model.AgentSession, mergedNow []string) bool {
	if !m.stopAndWait(ctx, a) {
		// A live writer may still be in the tree.
		slog.Warn("agent host did not exit at finish", "session", a.ID)
		return false
	}
	pl, err := m.sessionPlace(ctx, &a)
	if err == nil && !pl.remote() && pl.repo == "" {
		err = errors.New("its project has no repository")
	}
	if err != nil {
		slog.Warn("find repository of agent session", "session", a.ID, "err", err)
		return false
	}
	if err := m.checkPlace(pl); err != nil {
		slog.Warn("refuse worktree removal", "session", a.ID, "err", err)
		return false
	}
	if pl.remote() && a.WorktreePath == "" {
		// No runner had made one.
		return true
	}
	m.recordBranchTip(ctx, id, pl, a)
	c := model.RunnerCleanup{RunnerID: a.RunnerID, ProjectID: a.ProjectID, SessionID: a.ID, RepoPath: pl.repo,
		WorktreePath: a.WorktreePath, Branch: a.Branch, Step: model.CleanupKeepBranch, Reason: "The task was finished"}
	if m.branchMergedLocally(d, a, mergedNow) {
		// Commits made after the merge must survive the removal.
		c.Step = model.CleanupMerged
	} else if head, merged := m.prMerged(ctx, d, a, mergedNow); merged {
		// Commits that never reached the pull request must survive.
		c.Step, c.Target = model.CleanupPRMerged, head
	}
	if pl.remote() {
		return m.removeRemote(ctx, c)
	}
	err = removeByStep(ctx, pl, &c)
	switch {
	case err == nil:
		return true
	case errors.Is(err, ErrWorktreeDirty):
		slog.Warn("worktree of agent session kept", "session", a.ID, "path", a.WorktreePath, "err", err)
	default:
		slog.Warn("remove worktree of agent session", "session", a.ID, "path", a.WorktreePath, "err", err)
	}
	return false
}

// recordBranchTip records the session's branch with its current tip. Removing
// the worktree may delete the branch, and the tip is then the only way to tell
// later whether it was merged. A failure only logs: finishing goes on.
func (m *Manager) recordBranchTip(ctx context.Context, id model.DisplayID, pl *place, a model.AgentSession) {
	if a.Branch == "" {
		return
	}
	tip, err := pl.worktrees.BranchTip(ctx, a.WorktreePath, a.Branch)
	if err != nil {
		slog.Warn("read tip of agent session branch", "session", a.ID, "branch", a.Branch, "err", err)
		return
	}
	// The worktree is gone for a session whose directory was removed by hand.
	if tip == "" {
		return
	}
	in := model.RecordBranchInput{Branch: a.Branch, HeadSHA: tip, AgentID: a.ID}
	if _, err := m.st.RecordBranch(ctx, a.Actor, id, in); err != nil {
		slog.Warn("record branch tip of agent session", "session", a.ID, "branch", a.Branch, "err", err)
	}
}

// stopAndWait tells the host of a live session to stop and waits up to
// StopGrace for it to exit. It reports false when the host may still run.
func (m *Manager) stopAndWait(ctx context.Context, a model.AgentSession) bool {
	if a.RunnerID != model.LocalRunnerID {
		return m.stopRemoteAndWait(ctx, a)
	}
	live := false
	switch a.State {
	case model.AgentStarting, model.AgentRunning, model.AgentRequiresAction, model.AgentIdle:
		live = true
	}
	var wake <-chan struct{}
	if live {
		// Subscribed before the stop, so the host's exit cannot slip by.
		ch, unsub := m.Subscribe(a.ID)
		defer unsub()
		wake = ch
		m.Stop(a.ID)
	}
	m.mu.Lock()
	p, ok := m.procs[a.ID]
	m.mu.Unlock()
	switch {
	case ok && p.Done != nil:
		t := time.NewTimer(m.cfg.StopGrace)
		defer t.Stop()
		select {
		case <-p.Done:
		case <-t.C:
			return false
		}
	case live:
		// A host this server did not start (it ran before a restart) can only
		// be seen through the store: its host/exit event, or its silence.
		return m.waitHostGone(ctx, a.ID, wake)
	}
	return true
}

// hostPollEvery is how often waitHostGone looks at the session besides the
// wake-ups from stored events; staleness has no event of its own.
const hostPollEvery = 250 * time.Millisecond

// waitHostGone waits up to StopGrace for the session's host to count as gone
// (hostGone): its host/exit event was stored, or it fell silent past
// hostStaleAfter. It reports whether that happened.
func (m *Manager) waitHostGone(ctx context.Context, sessionID string, wake <-chan struct{}) bool {
	deadline := time.NewTimer(m.cfg.StopGrace)
	defer deadline.Stop()
	tick := time.NewTicker(hostPollEvery)
	defer tick.Stop()
	for {
		cur, err := m.st.GetAgentSession(ctx, sessionID)
		if errors.Is(err, store.ErrNotFound) {
			// A start that was canceled leaves no session.
			return true
		}
		if err != nil {
			slog.Warn("read agent session at finish", "session", sessionID, "err", err)
			return false
		}
		if m.hostGone(cur, time.Now()) {
			return true
		}
		select {
		case <-wake:
		case <-tick.C:
		case <-deadline.C:
			return false
		case <-ctx.Done():
			return false
		}
	}
}

// branchMergedLocally reports whether the session's branch was merged by a
// local merge (recorded as merged, or merged by this finish).
func (m *Manager) branchMergedLocally(d *model.TaskDetail, a model.AgentSession, mergedNow []string) bool {
	for _, b := range d.Branches {
		if branchBelongs(b, a) && (branchIsMerged(b) || slices.Contains(mergedNow, BranchURLPrefix+b.Branch)) {
			return true
		}
	}
	return false
}

// prMerged reports whether one of the session's pull requests was merged now
// or already is on GitHub, which is the only time the local branch may go.
// A pull request GitHub cannot report counts as not merged. head is the merged
// pull request's head commit, empty when GitHub could not tell.
func (m *Manager) prMerged(ctx context.Context, d *model.TaskDetail, a model.AgentSession, mergedNow []string) (head string, merged bool) {
	for _, b := range d.Branches {
		if branchBelongs(b, a) && (branchIsMerged(b) || slices.Contains(mergedNow, BranchURLPrefix+b.Branch)) {
			return "", true
		}
	}
	prs := sessionPRs(d, a)
	if len(prs) == 0 {
		return "", false
	}
	pl, _, err := m.taskSource(ctx, d)
	if err != nil {
		slog.Warn("find where to ask for a pull request", "task", d.DisplayID, "err", err)
		pl = m.here("")
	}
	for _, pr := range prs {
		s, err := pl.github.View(ctx, pr.URL)
		if err == nil && s.State == "MERGED" {
			return s.HeadSHA, true
		}
		if slices.Contains(mergedNow, pr.URL) {
			return "", true
		}
	}
	return "", false
}

// mapRepoDirs returns the repository directories of the projects that have a
// task in the map, other than the chat's own project, so the host can let the
// chat read them. Directories are not fetched or checked out, and a project
// whose repository is not a directory on the server is skipped without an
// error. A chat on a Remote Runner reads the checkouts of that machine. The
// result is sorted so the argv is stable across resumes.
func (m *Manager) mapRepoDirs(ctx context.Context, runnerID, own string, tasks []model.Task) []string {
	seen := map[string]bool{own: true}
	var dirs []string
	remote := runnerID != model.LocalRunnerID
	var there map[string]store.ProjectRunnerPaths
	if remote {
		var err error
		if there, err = m.st.RunnerPaths(ctx); err != nil {
			slog.Warn("read repository paths of runners", "err", err)
		}
	}
	for _, t := range tasks {
		if seen[t.Prefix] {
			continue
		}
		seen[t.Prefix] = true
		if remote {
			// The runner checks its paths itself, when they are saved.
			for _, rp := range there[t.Prefix] {
				if rp.RunnerID == runnerID && !slices.Contains(dirs, rp.Path) {
					dirs = append(dirs, rp.Path)
				}
			}
			continue
		}
		p, err := m.st.GetProject(ctx, t.Prefix)
		if err != nil || p.RepoPath == nil {
			continue
		}
		if m.cfg.RepoReader.CheckDir(ctx, *p.RepoPath) == nil && !slices.Contains(dirs, *p.RepoPath) {
			dirs = append(dirs, *p.RepoPath)
		}
	}
	slices.Sort(dirs)
	return dirs
}
