package agent

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/store"
)

// AutoMergeActor is the actor of everything the gated auto-merge writes: the
// finish, its comments and the activity they leave, so a query by actor lists
// every auto-merge (design section 8).
const AutoMergeActor = "milepost-auto-merge"

// AutoMergeSweepInterval is how often the server evaluates the candidates
// again. The gates before the checks only read git, and a candidate waiting on
// the main checkout needs picking up once the owner tidied it, not at once.
const AutoMergeSweepInterval = 5 * time.Minute

// AutoMergeWaitNotice is how long a candidate waits on the main checkout
// before the task gets a comment saying why (design section 6).
const AutoMergeWaitNotice = time.Hour

// maxAutoMergeChecks bounds the check runs of one evaluation. A tip that moves
// on every run is left to the next sweep instead of being checked forever.
const maxAutoMergeChecks = 2

// AutoMergeOutcome is what one evaluation of a task did.
type AutoMergeOutcome string

const (
	// AutoMergeSkipped: the task or a candidate is out of scope, or there is
	// nothing to merge. The owner merges as before.
	AutoMergeSkipped AutoMergeOutcome = "skipped"
	// AutoMergeWaiting: the main checkout is not ready (gate 5); the sweep
	// tries again.
	AutoMergeWaiting AutoMergeOutcome = "waiting"
	// AutoMergeNeedsYou: the checks or the merge failed and the session is
	// marked for the owner.
	AutoMergeNeedsYou AutoMergeOutcome = "needs_you"
	// AutoMergeMerged: every candidate was merged and the task finished.
	AutoMergeMerged AutoMergeOutcome = "merged"
)

// AutoMergeResult is the outcome of one evaluation and why.
type AutoMergeResult struct {
	Outcome AutoMergeOutcome
	Reason  string
}

// autoMergeState is the manager's auto-merge bookkeeping. None of it is
// stored: after a restart the sweep evaluates every task again, and a wait
// starts over (its notice may then be written once more).
type autoMergeState struct {
	mu sync.Mutex
	// ctx is the server's; set by RunAutoMerger. Without it the triggers
	// besides the sweep do nothing.
	ctx context.Context
	// busy holds the tasks being evaluated, by task ID, and by closeKey for
	// the automatic close.
	busy map[string]struct{}
	// again holds the busy keys asked for once more meanwhile.
	again map[string]struct{}
	// waits holds the tasks waiting on the main checkout, by task ID.
	waits map[string]autoMergeWait
	now   func() time.Time
}

type autoMergeWait struct {
	since time.Time
	noted bool
}

func (s *autoMergeState) clock() time.Time {
	s.mu.Lock()
	now := s.now
	s.mu.Unlock()
	if now == nil {
		return time.Now()
	}
	return now()
}

// background is the context of evaluations no caller waits for, nil when the
// server does not run any.
func (s *autoMergeState) background() context.Context {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ctx == nil || s.ctx.Err() != nil {
		return nil
	}
	return s.ctx
}

func (s *autoMergeState) isBusy(taskID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.busy[taskID]
	return ok
}

func (s *autoMergeState) take(taskID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.busy == nil {
		s.busy = map[string]struct{}{}
	}
	if _, ok := s.busy[taskID]; ok {
		return false
	}
	s.busy[taskID] = struct{}{}
	return true
}

func (s *autoMergeState) release(taskID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.busy, taskID)
	delete(s.again, taskID)
}

// takeOrAsk is take, and asks the holder to look again when it fails. Both are
// one step, so the holder cannot let go in between and miss it.
func (s *autoMergeState) takeOrAsk(key string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.busy[key]; ok {
		if s.again == nil {
			s.again = map[string]struct{}{}
		}
		s.again[key] = struct{}{}
		return false
	}
	if s.busy == nil {
		s.busy = map[string]struct{}{}
	}
	s.busy[key] = struct{}{}
	return true
}

// releaseUnlessAsked lets go of key and returns true, or keeps it and returns
// false when the holder was asked to look again.
func (s *autoMergeState) releaseUnlessAsked(key string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.again[key]; ok {
		delete(s.again, key)
		return false
	}
	delete(s.busy, key)
	return true
}

// wait records that the task waits on the main checkout and reports whether
// the wait just passed AutoMergeWaitNotice, which happens once per wait.
func (s *autoMergeState) wait(taskID string, now time.Time) (since time.Time, notice bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.waits == nil {
		s.waits = map[string]autoMergeWait{}
	}
	w, ok := s.waits[taskID]
	if !ok {
		w = autoMergeWait{since: now}
	}
	if !w.noted && now.Sub(w.since) >= AutoMergeWaitNotice {
		w.noted, notice = true, true
	}
	s.waits[taskID] = w
	return w.since, notice
}

func (s *autoMergeState) endWait(taskID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.waits, taskID)
}

// RunAutoMerger evaluates the auto-merge candidates now and every interval
// until ctx ends, and enables the evaluation when a session ends.
func (m *Manager) RunAutoMerger(ctx context.Context, every time.Duration) {
	m.am.mu.Lock()
	m.am.ctx = ctx
	m.am.mu.Unlock()
	m.SweepAutoMerge(ctx)
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			m.SweepAutoMerge(ctx)
		}
	}
}

// SweepAutoMerge starts an evaluation of every task with a stopped session
// in a project that has auto-merge on. It does not wait for them: a check
// may take half an hour.
func (m *Manager) SweepAutoMerge(ctx context.Context) {
	ids, err := m.st.AutoMergeTasks(ctx, "")
	if err != nil {
		if ctx.Err() == nil {
			slog.Error("list auto-merge tasks", "err", err)
		}
		return
	}
	for _, id := range ids {
		m.goAutoMerge(ctx, id)
	}
	m.sweepAutoClose(ctx, ids)
}

// autoMergeAfterExit evaluates the task of a session whose host just exited
// (design section 6: evaluation runs when a session ends).
func (m *Manager) autoMergeAfterExit(sessionID string) {
	ctx := m.am.background()
	if ctx == nil {
		return
	}
	ids, err := m.st.AutoMergeTasks(ctx, sessionID)
	if err != nil {
		slog.Error("list auto-merge tasks", "session", sessionID, "err", err)
		return
	}
	for _, id := range ids {
		m.goAutoMerge(ctx, id)
	}
}

func (m *Manager) goAutoMerge(ctx context.Context, id model.DisplayID) {
	go func() {
		// Nothing above this goroutine recovers, and a panic would end the
		// server.
		defer func() {
			if r := recover(); r != nil {
				slog.Error("auto-merge panicked", "task", id.String(), "panic", r, "stack", string(debug.Stack()))
			}
		}()
		res, err := m.AutoMergeTask(ctx, id)
		if err != nil {
			if ctx.Err() == nil {
				slog.Error("auto-merge", "task", id.String(), "err", err)
			}
			return
		}
		if res.Outcome != AutoMergeSkipped {
			slog.Info("auto-merge", "task", id.String(), "outcome", res.Outcome, "reason", res.Reason)
			return
		}
		// Nothing for the auto-merge to do, so the work may be merged already.
		m.autoCloseLogged(ctx, id)
	}()
}

// AutoMergeTask evaluates the gates for the task's finish candidates and,
// when every candidate passes all of them, merges them with the same code as
// Merge and finish (design sections 2 and 6). It runs the checks (gate 7) when
// none ran for the current tips, which may take up to DefaultCheckTimeout. A
// second call for a task that is being evaluated is skipped.
func (m *Manager) AutoMergeTask(ctx context.Context, id model.DisplayID) (AutoMergeResult, error) {
	d, err := m.st.GetTask(ctx, id)
	if err != nil {
		return AutoMergeResult{}, err
	}
	if !m.am.take(d.ID) {
		return AutoMergeResult{AutoMergeSkipped, "an evaluation is running"}, nil
	}
	defer m.am.release(d.ID)
	res, err := m.autoMerge(ctx, id)
	if err != nil || res.Outcome != AutoMergeWaiting {
		m.am.endWait(d.ID)
		return res, err
	}
	since, notice := m.am.wait(d.ID, m.am.clock())
	if notice {
		body := fmt.Sprintf("Auto-merge is waiting since %s: %s. It tries again every %s.",
			since.UTC().Format(time.RFC3339), res.Reason, AutoMergeSweepInterval)
		if _, err := m.st.AddComment(ctx, AutoMergeActor, id, model.CreateCommentInput{Body: body}); err != nil {
			return res, err
		}
	}
	return res, nil
}

// autoMergeCandidate is a finish candidate with the branch record its checks
// are stored on and the tip they must have run for.
type autoMergeCandidate struct {
	PRStatus
	branch model.TaskBranch
	tip    string
}

func skip(format string, args ...any) AutoMergeResult {
	return AutoMergeResult{AutoMergeSkipped, fmt.Sprintf(format, args...)}
}

func (m *Manager) autoMerge(ctx context.Context, id model.DisplayID) (AutoMergeResult, error) {
	for checks := 0; ; {
		d, err := m.st.GetTask(ctx, id)
		if err != nil {
			return AutoMergeResult{}, err
		}
		p, err := m.st.GetProject(ctx, d.Prefix)
		if err != nil {
			return AutoMergeResult{}, err
		}
		// Gate 1 is read again on every pass, so switching auto-merge off
		// stops an evaluation that is still under way.
		if !autoMergeOn(p.AutoMerge) {
			return skip("auto-merge is off"), nil
		}
		if r := autoMergeTaskReason(d); r != "" {
			return skip("%s", r), nil
		}
		cands, err := m.candidates(ctx, d)
		if err != nil {
			return AutoMergeResult{}, err
		}
		if len(cands) == 0 {
			return skip("nothing to merge"), nil
		}
		// A finish merges every open candidate, so one that is out of scope
		// keeps the others for the owner too. That is the common case and
		// raises no alarm.
		list := make([]autoMergeCandidate, 0, len(cands))
		for _, c := range cands {
			ev := c.AutoMerge
			if ev == nil {
				return skip("%s: not evaluated", c.URL), nil
			}
			// CI that has not run or is still running is a wait like a busy
			// checkout: the sweep looks again, and the owner is not called.
			if ev.waitingCI {
				return skip("%s: %s", c.URL, ev.Reason), nil
			}
			waiting := ev.Gate == GateMergeable && waitingOnCheckout(c.Reason)
			if ev.Gate != 0 && ev.Gate != GateChecks && !ev.verifyFailed && !waiting {
				return skip("%s: %s", c.URL, ev.Reason), nil
			}
			b, tip, ok := candidateBranch(d, c)
			if !ok {
				return skip("%s: no recorded branch to check", c.URL), nil
			}
			list = append(list, autoMergeCandidate{PRStatus: c, branch: b, tip: tip})
		}
		// A fail result is the agent saying the change does not work: it is
		// reported before any check would run for it.
		for _, c := range list {
			if c.AutoMerge.verifyFailed {
				body := fmt.Sprintf("Auto-merge stopped: the verification of `%s` at %s says fail (%s). Merge it by hand or fix it.",
					c.branch.Branch, shortSHA(c.tip), c.AutoMerge.Reason)
				return m.autoMergeNeedsYou(ctx, d, model.AttentionAutoMergeVerification, body, c.AutoMerge.Reason)
			}
		}
		for _, c := range list {
			if c.AutoMerge.Gate == GateChecks {
				detail := c.AutoMerge.Reason
				if ch := checkFor(c.branch, c.tip); ch != nil {
					detail = checkDetail(*ch)
				}
				body := fmt.Sprintf("Auto-merge stopped: the checks of `%s` at %s failed: %s. Merge it by hand or fix it.",
					c.branch.Branch, shortSHA(c.tip), detail)
				return m.autoMergeNeedsYou(ctx, d, model.AttentionAutoMergeChecks, body, c.AutoMerge.Reason)
			}
		}
		for _, c := range list {
			if c.AutoMerge.Gate == GateMergeable {
				return AutoMergeResult{AutoMergeWaiting, c.Reason}, nil
			}
		}
		var unchecked []autoMergeCandidate
		for _, c := range list {
			if !c.AutoMerge.ready {
				unchecked = append(unchecked, c)
			}
		}
		if len(unchecked) == 0 {
			return m.autoMergeFinish(ctx, id, d, list)
		}
		if checks == maxAutoMergeChecks {
			return skip("the branch moved while its checks ran"), nil
		}
		checks++
		for _, c := range unchecked {
			if _, err := m.RunAutoMergeCheck(ctx, id, c.branch.Branch); err != nil {
				return AutoMergeResult{}, err
			}
		}
		// The checks took a while: everything is evaluated again, and a tip
		// that moved meanwhile makes its check not count.
	}
}

// autoMergeTaskReason is why the task's work is left to the owner whatever
// its candidates are, or "". Every session must have ended: finishing stops
// the live ones, and a session that asked the owner something is waiting for
// the answer, not done.
func autoMergeTaskReason(d *model.TaskDetail) string {
	switch d.StatusCategory {
	case model.CategoryDone, model.CategoryCanceled, model.CategoryWaiting:
		return "the task is " + string(d.StatusCategory)
	}
	ended := false
	for _, a := range d.AgentSessions {
		if a.State == model.AgentFinished {
			continue
		}
		if a.State != model.AgentStopped {
			return "an agent session is " + string(a.State)
		}
		if a.Attention != "" {
			return "an agent session waits for the owner: " + a.Attention
		}
		ended = true
	}
	if !ended {
		return "no agent session ended"
	}
	return ""
}

// waitingOnCheckout tells the gate 5 reasons that clear up by themselves once
// the owner is done in the main checkout (design section 6).
func waitingOnCheckout(reason string) bool {
	return reason == ReasonDirtyMain || reason == ReasonMergeInProgress || strings.HasPrefix(reason, reasonNotOn(""))
}

// candidateBranch returns the branch record behind a finish candidate and the
// tip its checks must have run for: the local branch for local-merge, the
// pull request's head for a pull request.
func candidateBranch(d *model.TaskDetail, c PRStatus) (model.TaskBranch, string, bool) {
	if name, ok := strings.CutPrefix(c.URL, BranchURLPrefix); ok {
		b, ok := sessionBranch(d, name)
		return b, b.Merge.Tip, ok && b.Merge.Tip != ""
	}
	i := slices.IndexFunc(d.PullRequests, func(p model.PullRequest) bool { return p.URL == c.URL })
	if i < 0 {
		return model.TaskBranch{}, "", false
	}
	b, ok := prBranch(d, d.PullRequests[i])
	return b, c.HeadSHA, ok && c.HeadSHA != ""
}

// prBranch returns the branch record of a pull request: the branch it was
// linked with, else the branch of the session it belongs to.
func prBranch(d *model.TaskDetail, pr model.PullRequest) (model.TaskBranch, bool) {
	name := pr.Branch
	if name == "" {
		for _, a := range d.AgentSessions {
			if belongsTo(pr, a) && a.Branch != "" {
				name = a.Branch
				break
			}
		}
	}
	if name == "" {
		return model.TaskBranch{}, false
	}
	i := slices.IndexFunc(d.Branches, func(b model.TaskBranch) bool { return b.Branch == name })
	if i < 0 {
		return model.TaskBranch{}, false
	}
	return d.Branches[i], true
}

// checkDetail describes a check for a comment: its reason, and the command
// with its exit status when it ran.
func checkDetail(c model.BranchCheck) string {
	if c.Command == "" {
		return c.Reason
	}
	return fmt.Sprintf("%s (`%s` exited %d)", c.Reason, c.Command, c.ExitCode)
}

// autoMergeNeedsYou marks the task's newest open session for the owner with
// reason and writes comment (none when it is empty).
func (m *Manager) autoMergeNeedsYou(ctx context.Context, d *model.TaskDetail, reason, comment, why string) (AutoMergeResult, error) {
	// Sessions are newest first, and the newest open one is the one the
	// task's badge describes.
	for _, a := range d.AgentSessions {
		if a.State == model.AgentFinished {
			continue
		}
		if err := m.st.SetAgentAttentionBy(ctx, AutoMergeActor, a.ID, reason, comment); err != nil {
			return AutoMergeResult{}, err
		}
		m.Notify(a.ID)
		break
	}
	return AutoMergeResult{AutoMergeNeedsYou, why}, nil
}

// autoMergeRecord is what the record comment says about one merged candidate,
// gathered before the merge: afterwards the branch has no diff left to read.
type autoMergeRecord struct {
	URL    string            `json:"url"`
	Branch string            `json:"branch"`
	Tip    string            `json:"tip"`
	Author string            `json:"author"`
	Kind   model.ChangeKind  `json:"kind"`
	Size   model.DiffSize    `json:"size"`
	Sized  bool              `json:"sized"`
	Check  model.BranchCheck `json:"check"`
	// Verification is the verification line a code change was merged on.
	Verification string `json:"verification"`
}

func (m *Manager) autoMergeFinish(ctx context.Context, id model.DisplayID, d *model.TaskDetail, list []autoMergeCandidate) (AutoMergeResult, error) {
	records := make([]autoMergeRecord, 0, len(list))
	urls := make([]string, 0, len(list))
	tips := map[string]string{}
	for _, c := range list {
		records = append(records, m.describeCandidate(ctx, d, c))
		urls = append(urls, c.URL)
		tips[c.URL] = c.tip
	}
	// The expected tips make the merge itself refuse a branch that moved
	// after the checks, inside the same lock as the merge (design section 6).
	bg := withExpectedTips(context.WithoutCancel(ctx), tips)
	fd, toMerge, merged, unlock, err := m.prepareFinish(bg, id, urls, "")
	if err != nil {
		if errors.Is(err, store.ErrConflict) || errors.Is(err, store.ErrInvalid) {
			// The owner started a finish meanwhile, or a candidate changed
			// since it was evaluated: the next evaluation sees why.
			return skip("%s", firstLine(err)), nil
		}
		return AutoMergeResult{}, err
	}
	defer unlock()
	method, err := m.mergeMethod(bg, fd, "")
	if err != nil {
		return AutoMergeResult{}, err
	}
	job, err := m.st.CreateAgentJob(bg, AutoMergeActor, id, model.AgentJobFinish, urls, "")
	if err != nil {
		return AutoMergeResult{}, err
	}
	plan := finishPlan{ToMerge: toMerge, Merged: merged, Method: method, Records: records}
	if bg, err = m.planFinish(bg, fd, job, plan); err != nil {
		return AutoMergeResult{}, err
	}
	return m.runAutoMerge(bg, id, fd, plan, job)
}

// runAutoMerge is the running part of autoMergeFinish.
func (m *Manager) runAutoMerge(bg context.Context, id model.DisplayID, fd *model.TaskDetail, plan finishPlan, job *model.AgentJob) (AutoMergeResult, error) {
	// The finish writes "Finish failed: ..." itself, so the mark needs no
	// comment of its own.
	if _, err := m.runFinishJob(bg, AutoMergeActor, id, fd, plan.ToMerge, plan.Merged, "", plan.Method, job); err != nil {
		return m.autoMergeNeedsYou(bg, fd, model.AttentionAutoMergeFailed, "", firstLine(err))
	}
	if err := m.recordAutoMerge(withoutWork(bg), id, fd, plan.Method, plan.Records); err != nil {
		return AutoMergeResult{}, err
	}
	urls := make([]string, 0, len(plan.Records))
	for _, r := range plan.Records {
		urls = append(urls, r.URL)
	}
	return AutoMergeResult{AutoMergeMerged, strings.Join(urls, ", ")}, nil
}

func (m *Manager) recordAutoMerge(ctx context.Context, id model.DisplayID, d *model.TaskDetail, method string, records []autoMergeRecord) error {
	body := m.autoMergeComment(ctx, id, d, method, records)
	_, err := m.st.AddComment(ctx, AutoMergeActor, id, model.CreateCommentInput{Body: body})
	return err
}

// describeCandidate gathers the change kind and size of a candidate for the
// record. What cannot be read is left out of the comment rather than failing
// a merge the gates already allowed.
func (m *Manager) describeCandidate(ctx context.Context, d *model.TaskDetail, c autoMergeCandidate) autoMergeRecord {
	r := autoMergeRecord{URL: c.URL, Branch: c.branch.Branch, Tip: c.tip, Author: c.Author, Verification: c.AutoMerge.verification}
	if ch := checkFor(c.branch, c.tip); ch != nil {
		r.Check = *ch
	}
	pl, _, err := m.taskSource(ctx, d)
	if err != nil {
		return r
	}
	if branch, ok := strings.CutPrefix(c.URL, BranchURLPrefix); ok {
		if lister, ok := pl.git.(BranchFiles); ok {
			if files, err := lister.ChangedFiles(ctx, pl.repo, branch); err == nil {
				r.Kind = model.ClassifyChange(files)
			}
		}
		if sizer, ok := pl.git.(BranchSize); ok {
			if size, err := sizer.DiffSize(ctx, pl.repo, branch); err == nil {
				r.Size, r.Sized = size, true
			}
		}
		return r
	}
	r.Size, r.Sized = c.Size, true
	if lister, ok := pl.github.(PRFiles); ok {
		if files, err := lister.Files(ctx, c.URL); err == nil {
			r.Kind = model.ClassifyChange(files)
		}
	}
	return r
}

// autoMergeComment is the record of an auto-merge (design section 8): when,
// what, how, which gates and checks let it through. The merge commit is read
// after the merge: from git for a branch, from GitHub for a pull request.
func (m *Manager) autoMergeComment(ctx context.Context, id model.DisplayID, d *model.TaskDetail, method string, records []autoMergeRecord) string {
	after, err := m.st.GetTask(ctx, id)
	if err != nil {
		after = d
	}
	pl, _, err := m.taskSource(ctx, d)
	if err != nil {
		pl = m.here("")
	}
	local := strings.HasPrefix(records[0].URL, BranchURLPrefix)
	how := method
	if local {
		how = "merge --no-ff (local)"
	}
	stage, mode, last := 1, model.AutoMergeDocsTests, GateChecks
	for _, r := range records {
		if r.Verification != "" {
			stage, mode, last = 2, model.AutoMergeCode, GateVerification
		}
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, autoMergedComment+"%s, stage %d (%s). Gates 1-%d passed: %s.\n",
		m.am.clock().UTC().Format(time.RFC3339), stage, mode, last, passedGates(last, !local))
	for _, r := range records {
		commit := "unknown"
		if local {
			if b, ok := sessionBranch(after, r.Branch); ok && b.Merge.MergeCommit != "" {
				commit = b.Merge.MergeCommit
			}
		} else if mc, ok := pl.github.(PRMergeCommit); ok {
			if sha, err := mc.MergeCommit(ctx, r.URL); err == nil && sha != "" {
				commit = sha
			}
		}
		// Best effort: the merge is done, and the comment still records it.
		if commit != "unknown" {
			_ = m.st.RecordAutoMerge(ctx, id, commit)
		}
		fmt.Fprintf(&sb, "\n- Branch: `%s` at %s", r.Branch, r.Tip)
		if !local {
			fmt.Fprintf(&sb, " (%s)", r.URL)
		}
		fmt.Fprintf(&sb, "\n- Merge commit: %s\n- Method: %s\n", commit, how)
		if !local {
			fmt.Fprintf(&sb, "- Author: %s\n", r.Author)
		}
		if r.Kind != "" {
			fmt.Fprintf(&sb, "- Change: %s", r.Kind)
			if r.Sized {
				fmt.Fprintf(&sb, ", %d files, %d lines", r.Size.Files, r.Size.Lines)
			}
			sb.WriteString("\n")
		} else if r.Sized {
			fmt.Fprintf(&sb, "- Change: %d files, %d lines\n", r.Size.Files, r.Size.Lines)
		}
		fmt.Fprintf(&sb, "- Checks: %s\n", checkDetail(r.Check))
		if r.Verification != "" {
			fmt.Fprintf(&sb, "- Result line: %s\n", r.Verification)
		}
	}
	sb.WriteString("\nPush and deploy are left to the owner. To undo it, revert the merge commit.")
	return sb.String()
}

// passedGates names gates 1 to last, and the author gate for a pull request
// (numbered 9, but it passed before gate 2).
func passedGates(last int, author bool) string {
	names := make([]string, 0, last+1)
	for g := GateEnabled; g <= last; g++ {
		names = append(names, gateNames[g])
	}
	if author {
		names = append(names, gateNames[GateAuthor])
	}
	return strings.Join(names, ", ")
}

// withAutoMergeFailure shows a failed auto-merge in the reason of the
// candidates it would have merged, so the owner sees it in the list as well as
// on the session (design section 6). The error comes from the failed finish
// job, which keeps it.
func (m *Manager) withAutoMergeFailure(ctx context.Context, d *model.TaskDetail, cands []PRStatus) []PRStatus {
	i := slices.IndexFunc(d.AgentSessions, func(a model.AgentSession) bool { return a.State != model.AgentFinished })
	if i < 0 || d.AgentSessions[i].Attention != model.AttentionAutoMergeFailed {
		return cands
	}
	why := "the merge failed"
	tid := mustParse(d.DisplayID)
	jobs, err := m.st.ListAgentJobs(ctx, model.AgentJobFilter{Task: &tid, State: model.AgentJobFailed, Limit: 1})
	if err == nil && len(jobs) == 1 && jobs[0].Actor == AutoMergeActor && jobs[0].Error != "" {
		why = firstLine(errors.New(jobs[0].Error))
	}
	for j := range cands {
		if ev := cands[j].AutoMerge; ev != nil && ev.Gate == 0 {
			cands[j].AutoMerge = &AutoMergeEval{Gate: GateMergeable, Reason: gateNames[GateMergeable] + ": auto-merge failed: " + why}
		}
	}
	return cands
}
