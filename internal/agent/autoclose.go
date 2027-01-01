package agent

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"runtime/debug"
	"slices"
	"strings"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/refine"
	"github.com/ksoichiro/milepost/internal/store"
)

// AutoCloseActor is the actor of everything the automatic close writes.
const AutoCloseActor = "milepost-auto-close"

// LabelNeedsDeviceCheck is the label that says the owner checks the work on a
// device, so the task is never closed for them.
const LabelNeedsDeviceCheck = "needs-device-check"

// AutoClose says whether a task would be closed automatically and why.
type AutoClose struct {
	Enabled bool     `json:"enabled" doc:"False when the project does not close finished tasks or the task is closed; nothing was evaluated then"`
	Close   bool     `json:"close" doc:"True when nothing keeps the task open"`
	Reasons []string `json:"reasons" doc:"What keeps the task open"`
	Basis   []string `json:"basis" doc:"What the close rests on, as written in its record comment"`
}

// AutoClose evaluates the conditions of the automatic close for a task without
// closing it (design section 4).
func (m *Manager) AutoClose(ctx context.Context, id model.DisplayID) (*AutoClose, error) {
	return m.evaluateAutoClose(ctx, id, false)
}

// evaluateAutoClose reads the conditions. With quick it stops before git and
// GitHub when what milepost knows itself already keeps the task open, which is the
// usual answer of a sweep.
func (m *Manager) evaluateAutoClose(ctx context.Context, id model.DisplayID, quick bool) (*AutoClose, error) {
	res := &AutoClose{Reasons: []string{}, Basis: []string{}}
	d, err := m.st.GetTask(ctx, id)
	if err != nil {
		return nil, err
	}
	p, err := m.st.GetProject(ctx, d.Prefix)
	if err != nil {
		return nil, err
	}
	if !p.AutoCloseMerged || p.ArchivedAt != nil ||
		d.StatusCategory == model.CategoryDone || d.StatusCategory == model.CategoryCanceled {
		return res, nil
	}
	res.Enabled = true
	if d.StatusCategory == model.CategoryWaiting {
		res.Reasons = append(res.Reasons, "the task is waiting")
	}
	reasons, err := m.sessionsAtRest(ctx, d)
	if err != nil {
		return nil, err
	}
	res.Reasons = append(res.Reasons, reasons...)
	blanks := refine.FindBlanks(bodyOf(d))
	if slices.ContainsFunc(blanks, func(b refine.Blank) bool { return !b.DuringWork }) {
		res.Reasons = append(res.Reasons, "the description has open questions")
	}
	if slices.ContainsFunc(blanks, func(b refine.Blank) bool { return b.DuringWork }) {
		res.Reasons = append(res.Reasons, "the description has questions to ask during the work")
	}
	if slices.ContainsFunc(d.Labels, func(l model.TaskLabel) bool { return l.Name == LabelNeedsDeviceCheck }) {
		res.Reasons = append(res.Reasons, "the task has the label "+LabelNeedsDeviceCheck)
	}
	completed, reason, err := m.completion(ctx, d)
	if err != nil {
		return nil, err
	}
	if reason != "" {
		res.Reasons = append(res.Reasons, reason)
	}
	if quick && len(res.Reasons) > 0 {
		return res, nil
	}

	w := &closeWork{ctx: ctx, d: d, merged: map[string]bool{}}
	if w.pl, _, err = m.taskSource(ctx, d); err != nil {
		return nil, err
	}
	w.patterns = model.EffectiveInstructionPaths(p.InstructionPaths)
	if err := m.readPullRequests(w); err != nil {
		return nil, err
	}
	readBranches(w)
	m.readWorktrees(w)
	res.Reasons = append(res.Reasons, w.reasons...)
	if len(res.Reasons) > 0 {
		return res, nil
	}
	res.Close = true
	res.Basis = append(res.Basis, w.basis...)
	if len(w.basis) == 0 {
		res.Basis = append(res.Basis, "Nothing to merge: no branch or pull request holds work")
	}
	res.Basis = append(res.Basis, completed)
	return res, nil
}

// sessionsAtRest is condition 3: what says that an agent works on the task, or
// is about to, or waits for the owner.
func (m *Manager) sessionsAtRest(ctx context.Context, d *model.TaskDetail) ([]string, error) {
	if len(d.AgentSessions) == 0 {
		return []string{"no agent session worked on the task"}, nil
	}
	var out []string
	add := func(reason string) {
		if !slices.Contains(out, reason) {
			out = append(out, reason)
		}
	}
	for _, a := range d.AgentSessions {
		switch a.State {
		case model.AgentFinished:
			continue
		case model.AgentIdle, model.AgentStopped:
		case model.AgentFailed:
			add("an agent session failed")
			continue
		case model.AgentRequiresAction:
			add("an agent session waits for an answer")
			continue
		default:
			add("an agent session is " + string(a.State))
			continue
		}
		if a.Attention != "" {
			add("an agent session waits for the owner: " + a.Attention)
		}
		if a.ResumeAt != nil {
			add("an agent session will resume by itself")
		}
		m.mu.Lock()
		_, restarting := m.restartAfter[a.ID]
		m.mu.Unlock()
		if restarting {
			add("an agent session is about to restart")
		}
		msgs, err := m.st.OpenAgentMessages(ctx, a.ID)
		if err != nil {
			return nil, err
		}
		if len(msgs) > 0 {
			add("a message to an agent session is not delivered yet")
		}
	}
	return out, nil
}

func bodyOf(d *model.TaskDetail) string {
	if d.Body == nil {
		return ""
	}
	return *d.Body
}

// completionLine is the completion record (design section 6). It takes any
// text, so that a line that is not exactly "done" keeps the task open.
var completionLine = regexp.MustCompile(`(?m)^Completion:[ \t]*(.*?)[ \t]*\r?$`)

const completionDone = "done"

// completion is condition 8. It returns the line for the record comment, or
// why the task has no completion record that counts.
func (m *Manager) completion(ctx context.Context, d *model.TaskDetail) (basis, reason string, err error) {
	actors := map[string]bool{}
	for _, a := range d.AgentSessions {
		actors[model.RefineActorFor(a.Backend)] = true
	}
	var text, by string
	var at time.Time
	found := false
	for _, c := range d.Comments {
		if !actors[c.Actor] {
			continue
		}
		lines := completionLine.FindAllStringSubmatch(c.Body, -1)
		if len(lines) == 0 {
			continue
		}
		t := lines[len(lines)-1][1]
		// Editing a comment does not make an old "done" cover a newer request,
		// while a request to the owner counts from when it was written.
		when := c.CreatedAt
		if t != completionDone {
			when = c.UpdatedAt
		}
		if !found || !when.Before(at) {
			text, by, at, found = t, c.Actor, when, true
		}
	}
	switch {
	case !found:
		return "", "the agent recorded no completion", nil
	case text != completionDone:
		what := strings.TrimSpace(strings.TrimPrefix(text, "needs-owner"))
		if what == "" {
			return "", "the agent asks for the owner", nil
		}
		return "", "the agent asks for the owner: " + what, nil
	}
	said, err := m.st.LastOwnerMessageAt(ctx, d.ID)
	if err != nil {
		return "", "", err
	}
	if !said.IsZero() && !said.Before(at) {
		return "", "the agent got a message after its completion record", nil
	}
	if slices.ContainsFunc(d.AgentSessions, func(a model.AgentSession) bool { return !a.CreatedAt.Before(at) }) {
		return "", "an agent session started after the completion record", nil
	}
	return fmt.Sprintf("Completion record: `Completion: done` by %s", by), "", nil
}

// closeWork gathers the changes of a task (conditions 4, 5 and 7).
type closeWork struct {
	ctx      context.Context
	d        *model.TaskDetail
	pl       *place
	patterns []string
	reasons  []string
	basis    []string
	// merged holds the heads that were merged.
	merged map[string]bool
	// prs holds the state of the pull requests by their branch.
	prs []closePR
}

type closePR struct {
	branch string
	merged bool
}

func (w *closeWork) keep(format string, args ...any) {
	w.reasons = append(w.reasons, fmt.Sprintf(format, args...))
}

// addMerged takes a merged change that the owner did not merge, and judges it
// (design section 5).
func (w *closeWork) addMerged(name, head string, files []string, filesErr error) {
	w.merged[head] = true
	v := verdictFor(w.d, head)
	kind := model.ClassifyChange(files)
	switch {
	case v.result == verifyFail:
		w.keep("%s: verification failed", name)
	case v.result == verifySkip:
		w.keep("%s: verification skipped", name)
	case filesErr != nil:
		w.keep("%s: could not read the changed files: %s", name, firstLine(filesErr))
	case len(files) == 0:
		w.keep("%s: no changed files found", name)
	case len(model.MatchInstructionPaths(w.patterns, files)) > 0:
		w.keep("%s: changes agent instructions", name)
	case v.result != verifyPass && kind == model.ChangeCode:
		w.keep("%s: changes code without a verification result", name)
	default:
		line := fmt.Sprintf("%s: merged at %s, %s", name, shortSHA(head), kind)
		if v.line != "" {
			line += ", `" + v.line + "`"
		}
		w.basis = append(w.basis, line)
	}
}

// readPullRequests asks GitHub about every pull request of the task. The state
// milepost stored lags behind, so it is not used.
func (m *Manager) readPullRequests(w *closeWork) error {
	for _, pr := range w.d.PullRequests {
		s, err := w.pl.github.View(w.ctx, pr.URL)
		b, ok := prBranch(w.d, pr)
		if ok {
			w.prs = append(w.prs, closePR{b.Branch, err == nil && s.State == "MERGED"})
		}
		switch {
		case err != nil:
			w.keep("%s: could not check it: %s", pr.URL, firstLine(err))
			continue
		case s.State == "OPEN":
			w.keep("%s is open", pr.URL)
			continue
		case s.State != "MERGED":
			w.keep("%s was closed without merging", pr.URL)
			continue
		case s.HeadSHA == "":
			w.keep("%s: its head commit is unknown", pr.URL)
			continue
		}
		w.merged[s.HeadSHA] = true
		var commit string
		cerr := errors.New("not supported")
		if mc, ok := w.pl.github.(PRMergeCommit); ok {
			commit, cerr = mc.MergeCommit(w.ctx, pr.URL)
		}
		// Without the commit nobody can tell who merged it.
		if cerr != nil || commit == "" {
			w.keep("%s: its merge commit is unknown", pr.URL)
			continue
		}
		owners, err := m.st.OwnerMergedCommits(w.ctx, w.d.Prefix, []string{commit})
		if err != nil {
			return err
		}
		if owners[commit] {
			w.keep("%s was merged by the owner", pr.URL)
			continue
		}
		var files []string
		ferr := errFilesUnknown
		if lister, ok := w.pl.github.(PRFiles); ok {
			files, ferr = lister.Files(w.ctx, pr.URL)
		}
		w.addMerged(pr.URL, s.HeadSHA, files, ferr)
	}
	return nil
}

// readBranches goes through the recorded branches that no pull request
// explains.
func readBranches(w *closeWork) {
	for _, b := range w.d.Branches {
		tip := b.Merge.Tip
		if isEmptyBranch(w.d, b) || w.merged[tip] {
			continue
		}
		prs := slices.DeleteFunc(slices.Clone(w.prs), func(p closePR) bool { return p.branch != b.Branch })
		if slices.ContainsFunc(prs, func(p closePR) bool { return !p.merged }) {
			continue // The pull request keeps the task open already.
		}
		// A merged pull request whose branch was deleted or is in main.
		if len(prs) > 0 && (branchIsMerged(b) || !b.Merge.Known) {
			continue
		}
		name := "`" + b.Branch + "`"
		switch {
		case b.Merge.Error != "":
			w.keep("%s: could not check it: %s", name, b.Merge.Error)
		case !branchIsMerged(b):
			w.keep("%s is not merged", name)
		case b.Merge.OwnerMerged:
			w.keep("%s was merged by the owner", name)
		default:
			var files []string
			err := errFilesUnknown
			if lister, ok := w.pl.git.(MergeFiles); ok && b.Merge.MergeCommit != "" {
				files, err = lister.MergedFiles(w.ctx, w.pl.repo, b.Merge.MergeCommit)
			}
			w.addMerged(name, tip, files, err)
		}
	}
}

// isEmptyBranch tells a branch that still is where its session started. Every
// session has one, also when it changed nothing.
func isEmptyBranch(d *model.TaskDetail, b model.TaskBranch) bool {
	return b.Merge.Tip != "" && slices.ContainsFunc(d.AgentSessions, func(a model.AgentSession) bool {
		return branchBelongs(b, a) && a.BaseCommit == b.Merge.Tip
	})
}

// readWorktrees looks for work that would go with the worktrees: commits after
// the merge and files that were never committed.
func (m *Manager) readWorktrees(w *closeWork) {
	for _, a := range w.d.AgentSessions {
		pl, there, err := m.worktreeThere(w.ctx, &a)
		if err == nil && !there {
			continue
		}
		var tip string
		if err == nil {
			tip, err = pl.worktrees.BranchTip(w.ctx, a.WorktreePath, a.Branch)
		}
		if err != nil {
			w.keep("could not check the worktree of `%s`: %s", a.Branch, firstLine(err))
			continue
		}
		covered := tip == a.BaseCommit || w.merged[tip] || slices.ContainsFunc(w.d.Branches, func(b model.TaskBranch) bool {
			return b.Branch == a.Branch && branchIsMerged(b) && b.Merge.Tip == tip
		})
		if !covered {
			// The branch gave the reason, unless it is not recorded.
			if len(w.reasons) == 0 {
				w.keep("`%s` has commits that are not merged", a.Branch)
			}
			continue
		}
		clean, err := cleanAt(w, pl, a, tip)
		if err != nil {
			w.keep("could not check the worktree of `%s`: %s", a.Branch, firstLine(err))
		} else if !clean {
			w.keep("the worktree of `%s` has changes that are not committed", a.Branch)
		}
	}
}

// cleanAt tells whether the worktree holds exactly the branch or a merged
// head. An agent may have checked out what it merged.
func cleanAt(w *closeWork, pl *place, a model.AgentSession, tip string) (bool, error) {
	files, err := pl.worktrees.Changes(w.ctx, a.WorktreePath, tip)
	if err != nil || len(files) == 0 {
		return err == nil, err
	}
	for head := range w.merged {
		// A merged head that is not in this worktree's repository is no match.
		if files, err := pl.worktrees.Changes(w.ctx, a.WorktreePath, head); err == nil && len(files) == 0 {
			return true, nil
		}
	}
	return false, nil
}

type emptyBranchesKey struct{}

// leavesEmptyBranch tells whether a finish candidate is a branch without work
// that the automatic close may leave unmerged. It travels in ctx like the
// expected tips: the owner's finish keeps asking about every open branch.
func leavesEmptyBranch(ctx context.Context, d *model.TaskDetail, url string) bool {
	if ctx.Value(emptyBranchesKey{}) == nil {
		return false
	}
	name, ok := strings.CutPrefix(url, BranchURLPrefix)
	if !ok {
		return false
	}
	b, ok := sessionBranch(d, name)
	return ok && isEmptyBranch(d, b)
}

// closeKey is the busy key of the automatic close. It is not the one of the
// auto-merge, so that an evaluation of the close never makes the auto-merge
// miss its turn.
func closeKey(taskID string) string { return "close:" + taskID }

// AutoCloseTask closes the task when every condition holds (design section 8).
// It finishes the task like the owner's finish without merging, and reports
// whether it did. A call during another evaluation of the task returns at once
// and makes that one look again: it may have read the task before the change
// that led to the call.
func (m *Manager) AutoCloseTask(ctx context.Context, id model.DisplayID) (closed bool, err error) {
	d, err := m.st.GetTask(ctx, id)
	if err != nil {
		return false, err
	}
	key := closeKey(d.ID)
	if m.am.isBusy(d.ID) || !m.am.takeOrAsk(key) {
		return false, nil
	}
	released := false
	defer func() {
		if !released {
			m.am.release(key)
		}
	}()
	for {
		if closed, err = m.autoCloseOnce(ctx, id); closed || err != nil {
			return closed, err
		}
		if released = m.am.releaseUnlessAsked(key); released {
			return false, nil
		}
	}
}

// autoCloseOnce is one evaluation of AutoCloseTask and the close after it.
func (m *Manager) autoCloseOnce(ctx context.Context, id model.DisplayID) (bool, error) {
	res, err := m.evaluateAutoClose(ctx, id, true)
	if err != nil || !res.Close {
		return false, err
	}
	bg := context.WithValue(context.WithoutCancel(ctx), emptyBranchesKey{}, true)
	fd, _, _, unlock, err := m.prepareFinish(bg, id, nil, "")
	if err != nil {
		if errors.Is(err, store.ErrConflict) || errors.Is(err, store.ErrInvalid) {
			// Something changed meanwhile: the next evaluation sees what.
			return false, nil
		}
		return false, err
	}
	defer unlock()
	// Read again now that no session can start and no finish can run.
	if res, err = m.evaluateAutoClose(bg, id, true); err != nil || !res.Close {
		return false, err
	}
	body := closedComment + ": the work is finished and nothing is left for the owner.\n\n- " + strings.Join(res.Basis, "\n- ")
	job, err := m.st.CreateAgentJob(bg, AutoCloseActor, id, model.AgentJobFinish, nil, "")
	if err != nil {
		return false, err
	}
	if bg, err = m.planFinish(bg, fd, job, finishPlan{Closed: body}); err != nil {
		return false, err
	}
	return m.runAutoClose(bg, id, fd, body, job)
}

// runAutoClose is the running part of AutoCloseTask.
func (m *Manager) runAutoClose(bg context.Context, id model.DisplayID, d *model.TaskDetail, body string, job *model.AgentJob) (bool, error) {
	if _, err := m.runFinishJob(bg, AutoCloseActor, id, d, nil, nil, "", "", job); err != nil {
		// The finish wrote why. The mark keeps the sweep from trying again
		// until the owner looked.
		return false, errors.Join(err, m.markAutoCloseFailed(withoutWork(bg), d))
	}
	return true, m.recordAutoClose(withoutWork(bg), id, body)
}

func (m *Manager) markAutoCloseFailed(ctx context.Context, d *model.TaskDetail) error {
	i := slices.IndexFunc(d.AgentSessions, func(a model.AgentSession) bool { return a.State != model.AgentFinished })
	if i < 0 {
		return nil
	}
	sid := d.AgentSessions[i].ID
	if err := m.st.SetAgentAttentionBy(ctx, AutoCloseActor, sid, model.AttentionAutoCloseFailed, ""); err != nil {
		return err
	}
	m.Notify(sid)
	return nil
}

func (m *Manager) recordAutoClose(ctx context.Context, id model.DisplayID, body string) error {
	_, err := m.st.AddComment(ctx, AutoCloseActor, id, model.CreateCommentInput{Body: body})
	return err
}

// endsTurn tells the events after which a session may be idle.
func endsTurn(ev model.AgentEvent) bool {
	return ev.Type == "result" || strings.HasPrefix(ev.Type, "result/") || ev.Type == "system/session_state_changed"
}

// autoCloseAfterTurn evaluates the task of a session that ended or became
// idle.
func (m *Manager) autoCloseAfterTurn(sessionID string) {
	ctx := m.am.background()
	if ctx == nil {
		return
	}
	ids, err := m.st.AutoCloseTasks(ctx, sessionID)
	if err != nil {
		slog.Error("list tasks to close", "session", sessionID, "err", err)
		return
	}
	for _, id := range ids {
		m.goAutoClose(ctx, id)
	}
}

// AutoCloseSoon evaluates a task whose pull request was just seen merged.
func (m *Manager) AutoCloseSoon(taskID string) {
	ctx := m.am.background()
	if ctx == nil {
		return
	}
	id, err := m.st.TaskDisplayID(ctx, taskID)
	if err != nil {
		slog.Error("read task to close", "task", taskID, "err", err)
		return
	}
	m.goAutoClose(ctx, id)
}

// sweepAutoClose evaluates the tasks the auto-merge does not look at. It
// closes the others itself when it has nothing to merge, which keeps their
// order.
func (m *Manager) sweepAutoClose(ctx context.Context, merging []model.DisplayID) {
	ids, err := m.st.AutoCloseTasks(ctx, "")
	if err != nil {
		if ctx.Err() == nil {
			slog.Error("list tasks to close", "err", err)
		}
		return
	}
	for _, id := range ids {
		if !slices.Contains(merging, id) {
			m.goAutoClose(ctx, id)
		}
	}
}

func (m *Manager) goAutoClose(ctx context.Context, id model.DisplayID) {
	go func() {
		// Nothing above this goroutine recovers.
		defer func() {
			if r := recover(); r != nil {
				slog.Error("automatic close panicked", "task", id.String(), "panic", r, "stack", string(debug.Stack()))
			}
		}()
		m.autoCloseLogged(ctx, id)
	}()
}

func (m *Manager) autoCloseLogged(ctx context.Context, id model.DisplayID) {
	closed, err := m.AutoCloseTask(ctx, id)
	if err != nil {
		if ctx.Err() == nil {
			slog.Error("automatic close", "task", id.String(), "err", err)
		}
		return
	}
	if closed {
		slog.Info("closed a finished task", "task", id.String())
	}
}
