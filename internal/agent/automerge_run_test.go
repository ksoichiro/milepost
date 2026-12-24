package agent_test

import (
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/agent"
	"github.com/ksoichiro/milepost/internal/model"
)

// newAutoMergeEnv is a local-merge project with auto-merge on for
// documentation and tests, and one stopped session whose branch changes a
// document. The session branch is a real branch of the project's repository,
// so the check runs command on it for real; merging goes through the fake.
func newAutoMergeEnv(t *testing.T, command string) (*finishEnv, *fakeLocalGit) {
	t.Helper()
	gitEnv(t)
	lg := &fakeLocalGit{reasons: map[string]string{}, mergeErr: map[string]error{},
		files: map[string][]string{}, filesErr: map[string]error{}, sizes: map[string]model.DiffSize{}}
	gh := &fakeGitHub{status: map[string]agent.PRStatus{}, viewErr: map[string]error{}, mergeErr: map[string]error{}, heads: map[string]string{}}
	e := newStartEnv(t, 10*time.Second, func(c *agent.ManagerConfig) { c.GitHub = gh; c.LocalGit = lg }, hostSpawner(t))
	e.m.SetMergeCheck(agent.MergeCheck{Dir: t.TempDir()})
	mode, auto := model.IntegrationLocalMerge, model.AutoMergeDocsTests
	if _, err := e.st.UpdateProject(t.Context(), "tester", "MOD", model.UpdateProjectInput{Integration: &mode,
		AutoMerge: &auto, AutoMergeCheckCommand: &command}); err != nil {
		t.Fatal(err)
	}
	a := startStopped(t, e)
	lg.files[a.Branch] = []string{"docs/note.md"}
	lg.sizes[a.Branch] = model.DiffSize{Files: 1, Lines: 3}
	id, _ := model.ParseDisplayID("MOD-1")
	return &finishEnv{startEnv: e, gh: gh, a: a, id: id}, lg
}

func (e *finishEnv) task(t *testing.T) *model.TaskDetail {
	t.Helper()
	d, err := e.st.GetTask(t.Context(), e.id)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// commentsBy returns the bodies of the task's comments written by actor.
func (e *finishEnv) commentsBy(t *testing.T, actor string) []string {
	t.Helper()
	var out []string
	for _, c := range e.task(t).Comments {
		if c.Actor == actor {
			out = append(out, c.Body)
		}
	}
	return out
}

func (e *finishEnv) autoMerge(t *testing.T) agent.AutoMergeResult {
	t.Helper()
	res, err := e.m.AutoMergeTask(t.Context(), e.id)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func (e *finishEnv) attention(t *testing.T) string {
	t.Helper()
	a, err := e.st.GetAgentSession(t.Context(), e.a.ID)
	if err != nil {
		t.Fatal(err)
	}
	return a.Attention
}

func TestAutoMergeMergesAndRecords(t *testing.T) {
	e, lg := newAutoMergeEnv(t, "true")
	tip := strings.TrimSpace(gitIn(t, e.repo, "rev-parse", e.a.Branch))

	if res := e.autoMerge(t); res.Outcome != agent.AutoMergeMerged {
		t.Fatalf("outcome = %+v", res)
	}
	if !slices.Equal(lg.merged, []string{e.a.Branch}) {
		t.Errorf("merged = %v", lg.merged)
	}
	// The merge is held to the tip the checks ran on.
	if !slices.Equal(lg.tips, []string{tip}) {
		t.Errorf("merged at %v, want %s", lg.tips, tip)
	}
	d := e.task(t)
	if d.StatusCategory != model.CategoryDone {
		t.Errorf("status = %s (%s), want done", d.StatusName, d.StatusCategory)
	}
	if got := e.state(t, e.a.ID); got != model.AgentFinished {
		t.Errorf("session state = %s, want finished", got)
	}
	bodies := e.commentsBy(t, agent.AutoMergeActor)
	i := slices.IndexFunc(bodies, func(b string) bool { return strings.HasPrefix(b, "Auto-merged at ") })
	if i < 0 {
		t.Fatalf("no auto-merge record among %q", bodies)
	}
	for _, want := range []string{"stage 1 (docs_tests)", "Enabled, Scope, Instruction files, Order, Mergeable, Size, Checks",
		"`" + e.a.Branch + "`", "Method: merge --no-ff (local)", "Change: docs, 1 files, 3 lines",
		agent.ReasonCheckPassed + " (`true` exited 0)", "revert"} {
		if !strings.Contains(bodies[i], want) {
			t.Errorf("record lacks %q:\n%s", want, bodies[i])
		}
	}
	// The finish and the record are both the auto-merge's activity.
	var fromAutoMerge []string
	for _, a := range d.Activity {
		if a.Actor == agent.AutoMergeActor {
			fromAutoMerge = append(fromAutoMerge, a.Field)
		}
	}
	if !slices.Contains(fromAutoMerge, "comment") || !slices.Contains(fromAutoMerge, "status") {
		t.Errorf("activity by %s = %v, want comment and status", agent.AutoMergeActor, fromAutoMerge)
	}
	jobs, err := e.st.ListAgentJobs(t.Context(), model.AgentJobFilter{Task: &e.id})
	if err != nil || len(jobs) != 1 || jobs[0].Actor != agent.AutoMergeActor || jobs[0].State != model.AgentJobSucceeded {
		t.Errorf("jobs = %+v, %v", jobs, err)
	}
}

// The finish of an auto-merge releases the task that waited for it.
func TestAutoMergeReleasesDependent(t *testing.T) {
	e, _ := newAutoMergeEnv(t, "true")
	on, todo := true, "Todo"
	if _, err := e.st.UpdateProject(t.Context(), "tester", "MOD", model.UpdateProjectInput{
		AgentAutoStart: &on, AgentAutoStartUnblocked: &on}); err != nil {
		t.Fatal(err)
	}
	cfg, err := e.st.AutoStartSettings(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	cfg.Enabled = true
	if err := e.st.SetAutoStartSettings(t.Context(), "tester", cfg); err != nil {
		t.Fatal(err)
	}
	dep, err := e.st.CreateTask(t.Context(), "tester", "MOD", model.CreateTaskInput{Title: "next", Status: &todo})
	if err != nil {
		t.Fatal(err)
	}
	depID, err := model.ParseDisplayID(dep.DisplayID)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.st.LinkTasks(t.Context(), "tester", e.id, depID, "blocks"); err != nil {
		t.Fatal(err)
	}
	if res := e.autoMerge(t); res.Outcome != agent.AutoMergeMerged {
		t.Fatalf("outcome = %+v", res)
	}
	got, err := e.st.ReleasedAutoStartCandidates(t.Context())
	if err != nil || len(got) != 1 || got[0].DisplayID != depID || got[0].ReleasedBy != e.id.String() {
		t.Errorf("released = %+v, %v, want %s by %s", got, err, depID, e.id)
	}
}

func TestAutoMergeLeavesOutOfScopeWork(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		setup func(t *testing.T, e *finishEnv, lg *fakeLocalGit)
	}{
		{"off", func(t *testing.T, e *finishEnv, _ *fakeLocalGit) { setAutoMerge(t, e, model.AutoMergeOff) }},
		{"code change", func(t *testing.T, e *finishEnv, lg *fakeLocalGit) {
			lg.files[e.a.Branch] = []string{"internal/x.go"}
		}},
		{"instruction file", func(t *testing.T, e *finishEnv, lg *fakeLocalGit) {
			lg.files[e.a.Branch] = []string{"CLAUDE.md"}
		}},
		{"too large", func(t *testing.T, e *finishEnv, lg *fakeLocalGit) {
			lg.sizes[e.a.Branch] = model.DiffSize{Files: 1, Lines: 501}
		}},
		{"task waiting", func(t *testing.T, e *finishEnv, _ *fakeLocalGit) {
			moveTo(t, e, model.CategoryWaiting)
		}},
		{"session idle", func(t *testing.T, e *finishEnv, _ *fakeLocalGit) {
			resume(t, e)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e, lg := newAutoMergeEnv(t, "true")
			tc.setup(t, e, lg)
			if res := e.autoMerge(t); res.Outcome != agent.AutoMergeSkipped {
				t.Errorf("outcome = %+v, want skipped", res)
			}
			if len(lg.merged) != 0 {
				t.Errorf("merged %v", lg.merged)
			}
			// Out of scope is the common case: no alarm, no comment, and the
			// checks did not run.
			if got := e.commentsBy(t, agent.AutoMergeActor); len(got) != 0 {
				t.Errorf("comments = %q", got)
			}
			if got := e.attention(t); got != "" {
				t.Errorf("attention = %q", got)
			}
			for _, b := range e.task(t).Branches {
				if b.Check != nil {
					t.Errorf("check ran on %s: %+v", b.Branch, b.Check)
				}
			}
		})
	}
}

func moveTo(t *testing.T, e *finishEnv, cat model.Category) {
	t.Helper()
	statuses, err := e.st.ListStatuses(t.Context(), "MOD")
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(statuses, func(s model.Status) bool { return s.Category == cat })
	if i < 0 {
		t.Fatalf("no %s status", cat)
	}
	if _, err := e.st.UpdateTask(t.Context(), "tester", e.id, model.UpdateTaskInput{Status: &statuses[i].Name}); err != nil {
		t.Fatal(err)
	}
}

func TestAutoMergeWaitsForMainCheckout(t *testing.T) {
	e, lg := newAutoMergeEnv(t, "true")
	var mu sync.Mutex
	now := time.Date(2026, 11, 23, 9, 0, 0, 0, time.UTC)
	e.m.SetAutoMergeClock(func() time.Time { mu.Lock(); defer mu.Unlock(); return now })
	advance := func(d time.Duration) { mu.Lock(); now = now.Add(d); mu.Unlock() }
	lg.reasons[e.a.Branch] = agent.ReasonDirtyMain

	for _, step := range []time.Duration{0, 30 * time.Minute, 31 * time.Minute, time.Hour} {
		advance(step)
		if res := e.autoMerge(t); res.Outcome != agent.AutoMergeWaiting || res.Reason != agent.ReasonDirtyMain {
			t.Fatalf("outcome = %+v, want waiting", res)
		}
	}
	if len(lg.merged) != 0 {
		t.Fatalf("merged %v while main is dirty", lg.merged)
	}
	// Past an hour the task says why, once.
	got := e.commentsBy(t, agent.AutoMergeActor)
	if len(got) != 1 || !strings.Contains(got[0], agent.ReasonDirtyMain) || !strings.Contains(got[0], "2026-11-23T09:00:00Z") {
		t.Fatalf("comments = %q, want one wait notice", got)
	}
	if got := e.attention(t); got != "" {
		t.Errorf("attention = %q, waiting is not a failure", got)
	}

	delete(lg.reasons, e.a.Branch)
	if res := e.autoMerge(t); res.Outcome != agent.AutoMergeMerged {
		t.Fatalf("outcome after tidying main = %+v", res)
	}
}

func TestAutoMergeCheckFailureNeedsOwner(t *testing.T) {
	e, lg := newAutoMergeEnv(t, "echo broken; exit 3")

	res := e.autoMerge(t)
	if res.Outcome != agent.AutoMergeNeedsYou || !strings.HasPrefix(res.Reason, "Checks: ") {
		t.Fatalf("outcome = %+v", res)
	}
	if len(lg.merged) != 0 {
		t.Fatalf("merged %v after failed checks", lg.merged)
	}
	if got := e.attention(t); got != model.AttentionAutoMergeChecks {
		t.Errorf("attention = %q", got)
	}
	if d := e.task(t); d.AgentState == nil || *d.AgentState != "needs_you" {
		t.Errorf("agent_state = %v, want needs_you", d.AgentState)
	}
	got := e.commentsBy(t, agent.AutoMergeActor)
	if len(got) != 1 || !strings.Contains(got[0], "exited 3") {
		t.Errorf("comments = %q", got)
	}
	c := firstCandidate(t, e)
	if c.AutoMerge == nil || c.AutoMerge.Gate != agent.GateChecks || !strings.Contains(c.AutoMerge.Reason, "exited with 3") {
		t.Errorf("candidate auto_merge = %+v", c.AutoMerge)
	}
	// The owner has it now: a second evaluation neither runs the checks nor
	// comments again.
	before := e.task(t).Branches[0].Check.FinishedAt
	if res := e.autoMerge(t); res.Outcome != agent.AutoMergeSkipped {
		t.Errorf("second outcome = %+v", res)
	}
	if after := e.task(t).Branches[0].Check.FinishedAt; !after.Equal(before) {
		t.Error("the checks ran again")
	}
	if got := e.commentsBy(t, agent.AutoMergeActor); len(got) != 1 {
		t.Errorf("comments = %q", got)
	}
}

func TestAutoMergeMergeFailureNeedsOwner(t *testing.T) {
	e, lg := newAutoMergeEnv(t, "true")
	lg.mergeErr[e.a.Branch] = errors.New("hook rejected the merge")

	if res := e.autoMerge(t); res.Outcome != agent.AutoMergeNeedsYou {
		t.Fatalf("outcome = %+v", res)
	}
	if got := e.attention(t); got != model.AttentionAutoMergeFailed {
		t.Errorf("attention = %q", got)
	}
	if d := e.task(t); d.StatusCategory == model.CategoryDone {
		t.Error("task finished after a failed merge")
	}
	got := e.commentsBy(t, agent.AutoMergeActor)
	if len(got) != 1 || !strings.HasPrefix(got[0], "Finish failed: ") {
		t.Errorf("comments = %q, want the finish failure only", got)
	}
	c := firstCandidate(t, e)
	if c.AutoMerge == nil || c.AutoMerge.Gate != agent.GateMergeable || !strings.Contains(c.AutoMerge.Reason, "hook rejected the merge") {
		t.Errorf("candidate auto_merge = %+v", c.AutoMerge)
	}
}

func TestAutoMergeCandidateShowsReadyAfterChecks(t *testing.T) {
	e, _ := newAutoMergeEnv(t, "true")
	if c := firstCandidate(t, e); c.AutoMerge == nil || c.AutoMerge.Reason != agent.ReasonAutoMergeGatesPassed {
		t.Fatalf("before checks: %+v", c.AutoMerge)
	}
	if _, err := e.m.RunAutoMergeCheck(t.Context(), e.id, e.a.Branch); err != nil {
		t.Fatal(err)
	}
	if c := firstCandidate(t, e); c.AutoMerge == nil || c.AutoMerge.Gate != 0 || c.AutoMerge.Reason != agent.ReasonAutoMergeReady {
		t.Errorf("after checks: %+v", c.AutoMerge)
	}
}

func TestAutoMergePullRequest(t *testing.T) {
	e, _ := newAutoMergeEnv(t, "true")
	mode := model.IntegrationPR
	method := model.MergeMethodSquash
	if _, err := e.st.UpdateProject(t.Context(), "tester", "MOD", model.UpdateProjectInput{Integration: &mode, MergeMethod: &method}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.LinkPullRequest(t.Context(), "tester", e.id, model.LinkPullRequestInput{URL: prURLOf(1), Branch: e.a.Branch, AgentID: e.a.ID}); err != nil {
		t.Fatal(err)
	}
	s := open(1, true)
	s.HeadSHA = strings.TrimSpace(gitIn(t, e.repo, "rev-parse", e.a.Branch))
	e.gh.set(1, s)
	e.gh.files = map[string][]string{prURLOf(1): {"internal/x_test.go"}}
	const prMerge = "3333333333333333333333333333333333333333"
	e.gh.mergeCommit = prMerge

	if res := e.autoMerge(t); res.Outcome != agent.AutoMergeMerged {
		t.Fatalf("outcome = %+v", res)
	}
	// The merge commit is stored for the Merged view, not only written in
	// the comment.
	if marked, err := e.st.AutoMergedCommits(t.Context(), "MOD", []string{prMerge}); err != nil || !marked[prMerge] {
		t.Errorf("auto-merged commits = %v, %v; want %s", marked, err, prMerge)
	}
	if !slices.Equal(e.gh.merged, []string{prURLOf(1)}) || !slices.Equal(e.gh.methods, []string{"squash"}) {
		t.Errorf("merged = %v with %v", e.gh.merged, e.gh.methods)
	}
	got := e.commentsBy(t, agent.AutoMergeActor)
	if !slices.ContainsFunc(got, func(b string) bool {
		return strings.Contains(b, "Method: squash") && strings.Contains(b, "Author: owner") && strings.Contains(b, prURLOf(1)) && strings.Contains(b, "Change: tests")
	}) {
		t.Errorf("comments = %q", got)
	}
}

// resume brings the stopped session back to idle, so it no longer counts as
// ended.
func resume(t *testing.T, e *finishEnv) {
	t.Helper()
	if err := e.m.Send(t.Context(), e.a.ID, "more", nil); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "idle", func() bool { return e.state(t, e.a.ID) == model.AgentIdle })
}

func TestAutoMergeSweepMergesEndedSessions(t *testing.T) {
	e, lg := newAutoMergeEnv(t, "true")
	go e.m.RunAutoMerger(t.Context(), time.Hour)
	waitFor(t, "merge by the first sweep", func() bool { return len(mergedOf(lg)) == 1 })
	waitAutoMergeRecord(t, e)
}

func TestAutoMergeRunsWhenSessionEnds(t *testing.T) {
	e, lg := newAutoMergeEnv(t, "true")
	resume(t, e)
	go e.m.RunAutoMerger(t.Context(), time.Hour)
	// The first sweep finds no ended session; give it time to look.
	time.Sleep(200 * time.Millisecond)
	if got := mergedOf(lg); len(got) != 0 {
		t.Fatalf("merged %v while the session was idle", got)
	}
	e.m.Stop(e.a.ID)
	waitFor(t, "merge on session end", func() bool { return slices.Equal(mergedOf(lg), []string{e.a.Branch}) })
	waitAutoMergeRecord(t, e)
}

func mergedOf(lg *fakeLocalGit) []string {
	lg.mu.Lock()
	defer lg.mu.Unlock()
	return slices.Clone(lg.merged)
}

// waitAutoMergeRecord waits until the auto-merge has written its record, so
// the test does not end while it still writes.
func waitAutoMergeRecord(t *testing.T, e *finishEnv) {
	t.Helper()
	waitFor(t, "auto-merge record", func() bool {
		return slices.ContainsFunc(e.commentsBy(t, agent.AutoMergeActor), func(b string) bool { return strings.HasPrefix(b, "Auto-merged at ") })
	})
}

// codeEnv is newAutoMergeEnv with the mode code and a branch that changes
// production code, and the tip the verification line must name.
func codeEnv(t *testing.T) (*finishEnv, *fakeLocalGit, string) {
	t.Helper()
	e, lg := newAutoMergeEnv(t, "true")
	setAutoMerge(t, e, model.AutoMergeCode)
	lg.files[e.a.Branch] = []string{"internal/store/a.go", "internal/store/a_test.go"}
	lg.sizes[e.a.Branch] = model.DiffSize{Files: 2, Lines: 120}
	return e, lg, strings.TrimSpace(gitIn(t, e.repo, "rev-parse", e.a.Branch))
}

func (e *finishEnv) comment(t *testing.T, actor, body string) {
	t.Helper()
	if _, err := e.st.AddComment(t.Context(), actor, e.id, model.CreateCommentInput{Body: body}); err != nil {
		t.Fatal(err)
	}
}

func TestAutoMergeCodeMergesOnPassingVerification(t *testing.T) {
	e, lg, tip := codeEnv(t)
	line := "Verification: pass " + tip
	e.comment(t, model.RefineActorFor(e.a.Backend), "Operated the screen.\n"+line)

	if res := e.autoMerge(t); res.Outcome != agent.AutoMergeMerged {
		t.Fatalf("outcome = %+v", res)
	}
	if !slices.Equal(lg.merged, []string{e.a.Branch}) {
		t.Errorf("merged = %v", lg.merged)
	}
	var record string
	for _, b := range e.commentsBy(t, agent.AutoMergeActor) {
		if strings.HasPrefix(b, "Auto-merged at ") {
			record = b
		}
	}
	for _, want := range []string{"stage 2 (code)", "Gates 1-8 passed", "Result line: Verification: pass " + tip, "Change: code"} {
		if !strings.Contains(record, want) {
			t.Errorf("record lacks %q:\n%s", want, record)
		}
	}
}

func TestAutoMergeCodeLeavesWorkWithoutAcceptedVerification(t *testing.T) {
	t.Parallel()
	cases := []struct{ name, actor, body string }{
		{"no line", "claude-code", "done"},
		{"skip", "claude-code", "Verification: skip TIP"},
		{"other tip", "claude-code", "Verification: pass " + strings.Repeat("a", 40)},
		{"written by the owner", "ksoichiro", "Verification: pass TIP"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e, lg, tip := codeEnv(t)
			e.comment(t, c.actor, strings.ReplaceAll(c.body, "TIP", tip))
			res := e.autoMerge(t)
			if res.Outcome != agent.AutoMergeSkipped || !strings.Contains(res.Reason, "Verification: ") {
				t.Fatalf("outcome = %+v", res)
			}
			if len(lg.merged) != 0 {
				t.Errorf("merged %v", lg.merged)
			}
			// Gate 8 stops before the checks, so none ran.
			if e.task(t).Branches[0].Check != nil {
				t.Error("the checks ran for a change without a verification result")
			}
			if got := e.attention(t); got != "" {
				t.Errorf("attention = %q, the owner just clicks", got)
			}
			if c := firstCandidate(t, e); c.AutoMerge == nil || c.AutoMerge.Gate != agent.GateVerification || !c.Mergeable {
				t.Errorf("candidate = %+v, mergeable %v", c.AutoMerge, c.Mergeable)
			}
		})
	}
}

func TestAutoMergeCodeFailedVerificationNeedsOwner(t *testing.T) {
	e, lg, tip := codeEnv(t)
	e.comment(t, model.RefineActorFor(e.a.Backend), "Verification: fail "+tip)

	res := e.autoMerge(t)
	if res.Outcome != agent.AutoMergeNeedsYou || !strings.Contains(res.Reason, "verification failed") {
		t.Fatalf("outcome = %+v", res)
	}
	if len(lg.merged) != 0 {
		t.Errorf("merged %v", lg.merged)
	}
	if got := e.attention(t); got != model.AttentionAutoMergeVerification {
		t.Errorf("attention = %q", got)
	}
	if got := e.commentsBy(t, agent.AutoMergeActor); len(got) != 1 || !strings.Contains(got[0], "says fail") {
		t.Errorf("comments = %q", got)
	}
}

func TestAutoMergeDocsTestsIgnoresVerificationAndStaysOutOfCode(t *testing.T) {
	e, lg, tip := codeEnv(t)
	setAutoMerge(t, e, model.AutoMergeDocsTests)
	e.comment(t, model.RefineActorFor(e.a.Backend), "Verification: pass "+tip)
	if res := e.autoMerge(t); res.Outcome != agent.AutoMergeSkipped || !strings.Contains(res.Reason, "Scope: code change") {
		t.Fatalf("outcome = %+v", res)
	}
	if len(lg.merged) != 0 {
		t.Errorf("merged %v", lg.merged)
	}
}

// A pull request that the owner did not create is never merged by the
// auto-merge, even when every other gate holds, and nobody is alarmed.
func TestAutoMergePullRequestOfAnotherAuthorStaysForOwner(t *testing.T) {
	t.Parallel()
	for _, author := range []string{"alice", "app/dependabot", ""} {
		t.Run("author "+author, func(t *testing.T) {
			e, _ := newAutoMergeEnv(t, "true")
			mode := model.IntegrationPR
			method := model.MergeMethodSquash
			if _, err := e.st.UpdateProject(t.Context(), "tester", "MOD", model.UpdateProjectInput{Integration: &mode, MergeMethod: &method}); err != nil {
				t.Fatal(err)
			}
			if _, err := e.st.LinkPullRequest(t.Context(), "tester", e.id, model.LinkPullRequestInput{URL: prURLOf(1), Branch: e.a.Branch, AgentID: e.a.ID}); err != nil {
				t.Fatal(err)
			}
			s := open(1, true)
			s.Author = author
			s.HeadSHA = strings.TrimSpace(gitIn(t, e.repo, "rev-parse", e.a.Branch))
			e.gh.set(1, s)
			e.gh.files = map[string][]string{prURLOf(1): {"internal/x_test.go"}}

			if res := e.autoMerge(t); res.Outcome != agent.AutoMergeSkipped {
				t.Fatalf("outcome = %+v, want skipped", res)
			}
			if len(e.gh.merged) != 0 {
				t.Errorf("merged %v", e.gh.merged)
			}
			if got := e.commentsBy(t, agent.AutoMergeActor); len(got) != 0 {
				t.Errorf("comments = %q", got)
			}
			if got := e.attention(t); got != "" {
				t.Errorf("attention = %q", got)
			}
		})
	}
}
