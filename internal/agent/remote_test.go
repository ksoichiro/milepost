package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/gitstate"
	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/runner"
	"github.com/ksoichiro/milepost/internal/store"
	"github.com/ksoichiro/milepost/internal/store/storetest"
)

// fakePRs is GitHub with one pull request.
type fakePRs struct {
	mu     sync.Mutex
	state  string
	failed []int64
	reran  [][]int64
	merges int
	// refuse is why a merge fails.
	refuse string
}

func (f *fakePRs) View(_ context.Context, url string) (PRStatus, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if url == "none" {
		return PRStatus{}, store.ErrNotFound
	}
	return PRStatus{URL: url, Number: 7, State: f.state, Mergeable: f.state == "OPEN", InstructionFiles: []string{}, Size: model.DiffSize{}, HeadSHA: "abc", Checks: "passed", Author: "a", Owner: "o"}, nil
}

func (f *fakePRs) Merge(ctx context.Context, url, method string) error {
	return f.MergeHead(ctx, url, method, "")
}

func (f *fakePRs) MergeHead(context.Context, string, string, string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.refuse != "" {
		return errors.New(f.refuse)
	}
	f.merges++
	f.state = model.PRStateMerged
	return nil
}

func (f *fakePRs) Check(context.Context, string) (model.PRCheck, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return model.PRCheck{State: f.state, FailedRuns: slices.Clone(f.failed)}, nil
}

func (f *fakePRs) Rerun(_ context.Context, _ string, ids []int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reran = append(f.reran, ids)
	f.failed = slices.DeleteFunc(f.failed, func(id int64) bool { return id == ids[0] })
	return nil
}

func (f *fakePRs) Files(context.Context, string) ([]string, error) { return []string{"a.txt"}, nil }

func (f *fakePRs) MergeCommit(context.Context, string) (string, error) { return "def", nil }

// remoteRig is a server's store and one runner that works for its project.
type remoteRig struct {
	*testing.T
	st       *store.Store
	db       string
	q        *remoteCalls
	exec     *RemoteExecutor
	gh       *fakePRs
	repo     string
	runnerID string

	mu sync.Mutex
	// during is called with each job the runner took. It says what happens to
	// the job.
	during   func(j model.RunnerClaimedJob) fate
	ran      []string
	notify   func(sessionID string)
	instance string
}

type fate int

const (
	answers fate = iota
	// diesBefore and diesAfter restart the runner before and after the
	// operation. The server never hears of it.
	diesBefore
	diesAfter
	// late restarts it after the operation, and the new process sends the
	// result.
	late
	// lateUnbegun restarts it before the operation, and the new process says so.
	lateUnbegun
)

func newRemoteRig(t *testing.T) *remoteRig {
	t.Helper()
	db := filepath.Join(t.TempDir(), "milepost.db")
	st, err := storetest.Open(t.Context(), db)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	r := &remoteRig{T: t, st: st, db: db, repo: canonical(newRepo(t)), gh: &fakePRs{state: "OPEN"}}
	p, err := st.CreateProject(t.Context(), "test", model.CreateProjectInput{Prefix: "RUN", Name: "Runners"})
	r.must(err)
	en, err := st.AddRunner(t.Context(), "studio")
	r.must(err)
	reg, err := st.RegisterRunner(t.Context(), en.Code)
	r.must(err)
	r.runnerID = reg.RunnerID
	_, err = st.SetProjectRunners(t.Context(), "test", "RUN", []model.ProjectRunnerInput{{Runner: "studio", RepoPath: r.repo}})
	r.must(err)
	root := canonical(t.TempDir())
	r.exec = &RemoteExecutor{
		Worktrees: Worktrees{Root: root}, Git: GitMerger{}, GitHub: func() GitHubClient { return r.gh },
		Check: MergeCheck{Dir: t.TempDir()}, Repos: runner.Local{},
	}
	r.q = &remoteCalls{st: st, projectID: p.ID}
	return r
}

func (r *remoteRig) must(err error) {
	r.Helper()
	if err != nil {
		r.Fatal(err)
	}
}

// restart is a new process of the runner. The jobs of the old one are lost.
func (r *remoteRig) restart(ctx context.Context) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.instance += "i"
	tools := map[string]model.RunnerTool{"git": {Found: true}, "gh": {Found: true}, "claude": {Found: true}}
	if _, err := r.st.HeartbeatRunner(ctx, r.runnerID, model.RunnerHeartbeat{InstanceID: r.instance, Starting: true,
		Protocol: model.RunnerProtocol, Capabilities: model.RunnerCapabilities{Tools: tools}}); err != nil && ctx.Err() == nil {
		r.Error(err)
	}
}

// beatAs is a heartbeat of the running process that speaks this protocol.
func (r *remoteRig) beatAs(protocol int) {
	r.Helper()
	tools := map[string]model.RunnerTool{"git": {Found: true}, "gh": {Found: true}, "claude": {Found: true}}
	_, err := r.st.HeartbeatRunner(r.Context(), r.runnerID, model.RunnerHeartbeat{InstanceID: r.instance,
		Protocol: protocol, Capabilities: model.RunnerCapabilities{Tools: tools}})
	r.must(err)
}

// start runs the runner until the test ends or the returned function is called.
func (r *remoteRig) start() (stop func()) {
	ctx, cancel := context.WithCancel(r.Context())
	r.restart(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for ctx.Err() == nil {
			out, err := r.st.WaitRunnerJobs(ctx, r.runnerID, model.RunnerClaimRequest{InstanceID: r.instance, Class: model.RunnerClassOps, Slots: 1}, time.Minute)
			if err != nil {
				if ctx.Err() == nil {
					r.Error(err)
				}
				return
			}
			for _, j := range out.Jobs {
				r.work(ctx, j)
			}
		}
	}()
	stop = func() { cancel(); <-done }
	r.Cleanup(stop)
	return stop
}

func (r *remoteRig) work(ctx context.Context, j model.RunnerClaimedJob) {
	f := answers
	if r.during != nil {
		f = r.during(j)
	}
	rep := model.RunnerJobReport{ClaimToken: j.ClaimToken, Outcome: model.RunnerOutcomeHandedBack}
	if f != diesBefore && f != lateUnbegun {
		r.mu.Lock()
		r.ran = append(r.ran, j.Kind)
		r.mu.Unlock()
		out, err := r.exec.Do(ctx, j)
		rep.Outcome, rep.Result = model.RunnerOutcomeSuccess, out
		if err != nil {
			rep.Outcome, rep.Error = model.RunnerOutcomeFailure, err.Error()
		}
	}
	if f != answers {
		r.restart(ctx)
	}
	if f == diesBefore || f == diesAfter {
		return
	}
	if err := r.st.ReportRunnerJob(ctx, r.runnerID, j.ID, rep); err != nil && ctx.Err() == nil {
		r.Error(err)
	}
}

func (r *remoteRig) count(kind string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, k := range r.ran {
		if k == kind {
			n++
		}
	}
	return n
}

// once returns a during that gives the first job of the kind the fate.
func once(kind string, f fate) func(model.RunnerClaimedJob) fate {
	used := false
	return func(j model.RunnerClaimedJob) fate {
		if j.Kind != kind || used {
			return answers
		}
		used = true
		return f
	}
}

// TestRemoteAnswersAreTheLocalOnes asks everything that only reads both ways.
func TestRemoteAnswersAreTheLocalOnes(t *testing.T) {
	t.Parallel()
	r := newRemoteRig(t)
	r.start()
	ctx := t.Context()
	local := r.exec.Worktrees
	wt, err := local.Create(ctx, r.repo, "RUN-1")
	r.must(err)
	r.must(os.WriteFile(filepath.Join(wt.Path, "b.txt"), []byte("b\n"), 0o644))
	gitIn(t, wt.Path, "add", ".")
	gitIn(t, wt.Path, "commit", "-q", "-m", "add b")
	tip := gitIn(t, wt.Path, "rev-parse", "HEAD")
	since, until := time.Now().Add(-time.Hour), time.Now().Add(time.Hour)
	items := []gitstate.EvalItem{{Branch: wt.Branch, HeadSHA: tip}, {Branch: "none", HeadSHA: tip}}

	type answers []any
	all := func(w WorktreeRunner, g interface {
		LocalGit
		BranchFiles
		BranchSize
		MergeFiles
	}, s interface {
		gitstate.BatchEvaluator
		gitstate.Lister
		gitstate.Grapher
		gitstate.MergedLister
		gitstate.MergedSHALister
		gitstate.MergeChecker
		gitstate.MergeReader
		gitstate.MergeDater
		Standings(ctx context.Context, repoPath string, branches []string) []gitstate.Standing
	}, h interface {
		GitHubClient
		PRFiles
		PRMergeCommit
	}, p runner.RepoReader) answers {
		var out answers
		add := func(vs ...any) {
			for i, v := range vs {
				if err, ok := v.(error); ok {
					vs[i] = err.Error()
				}
				if d, ok := v.(time.Time); ok {
					vs[i] = d.Unix()
				}
			}
			out = append(out, vs)
		}
		check, err := w.Check(ctx, wt.Path)
		add(check, err)
		check, err = w.Check(ctx, "/none")
		add(check, err)
		str, err := w.BranchTip(ctx, wt.Path, wt.Branch)
		add(str, err)
		changes, err := w.Changes(ctx, wt.Path, wt.BaseCommit)
		add(changes, err)
		listed, err := w.Files(ctx, wt.Path)
		add(listed, err)
		status, diff, err := w.FileDiff(ctx, wt.Path, wt.BaseCommit, "b.txt")
		add(status, diff, err)
		file, err := w.ReadFile(ctx, wt.Path, "b.txt")
		add(file, err)
		_, err = w.ReadFile(ctx, wt.Path, "none.txt")
		add(errors.Is(err, store.ErrNotFound), errors.Is(err, store.ErrInvalid), err)
		linked, err := w.ListLinked(ctx, r.repo)
		add(linked, err)
		paths, err := w.ListUnderRoot(ctx)
		add(paths, err)
		paths, err = w.ResolvePaths(ctx, []string{wt.Path, "/none"})
		add(paths, err)
		use, err := w.Measure(ctx, wt.Path, true)
		add(use, err)
		_, total := w.FreeSpace(ctx)
		add(total)

		str, err = g.Reason(ctx, r.repo, wt.Branch)
		add(str, err)
		files, err := g.ChangedFiles(ctx, r.repo, wt.Branch)
		add(files, err)
		size, err := g.DiffSize(ctx, r.repo, wt.Branch)
		add(size, err)
		files, err = g.MergedFiles(ctx, r.repo, tip)
		add(files, err)
		files, err = g.MergedFiles(ctx, r.repo, "none")
		add(files, err)

		add(s.EvaluateMany(ctx, r.repo, items))
		add(s.List(ctx, r.repo, gitstate.ListPage{Limit: 5}))
		add(s.Base(ctx, r.repo, wt.Branch))
		add(s.Base(ctx, r.repo, "none"))
		add(s.Graph(ctx, r.repo, 10))
		add(s.Merged(ctx, r.repo, since, until))
		shas, err := s.MergedSHAs(ctx, r.repo, since, until)
		add(shas, err)
		str, err = s.MainMerge(ctx, r.repo, tip)
		add(str, err)
		add(s.MergeCommit(ctx, r.repo, tip))
		date, err := s.CommitDate(ctx, r.repo, tip)
		add(date, err)
		add(s.Standings(ctx, r.repo, []string{wt.Branch, "none"}))

		pr, err := h.View(ctx, "pr")
		add(pr, err)
		_, err = h.View(ctx, "none")
		add(errors.Is(err, store.ErrNotFound), err)
		prc, err := h.Check(ctx, "pr")
		add(prc, err)
		files, err = h.Files(ctx, "pr")
		add(files, err)
		str, err = h.MergeCommit(ctx, "pr")
		add(str, err)

		add(p.CheckDir(ctx, r.repo), p.CheckDir(ctx, "/none"))
		str, err = p.MainBranch(ctx, r.repo)
		add(str, err)
		add(p.OriginURL(ctx, r.repo))
		return out
	}
	want := all(local, GitMerger{}, gitstate.Git{}, r.gh, runner.Local{})
	got := all(RemoteWorktrees{r.q}, RemoteGit{r.q}, RemoteState{r.q}, RemoteGitHub{r.q}, RemoteRepo{r.q})
	for i := range want {
		// Compared as JSON, where a nil list and an empty one differ too.
		w, _ := json.Marshal(want[i])
		g, _ := json.Marshal(got[i])
		if string(w) != string(g) {
			t.Errorf("answer %d:\n got %s\nwant %s", i, g, w)
		}
	}
	if prs, _ := (RemoteGitHub{r.q}).View(ctx, "pr"); prs.HeadSHA != "abc" || prs.Owner != "o" || prs.Author != "a" || prs.Checks != "passed" {
		t.Errorf("the pull request lost what the API leaves out: %+v", prs)
	}
	if n := r.jobs(); n != 0 {
		t.Errorf("%d answers of reads are still kept", n)
	}
}

// jobs counts the jobs whose answer is still kept.
func (r *remoteRig) jobs() int {
	r.Helper()
	list, err := r.st.ListRunnerJobs(r.Context(), "", "")
	r.must(err)
	n := 0
	for _, j := range list {
		full, err := r.st.GetRunnerJob(r.Context(), j.ID)
		r.must(err)
		if full.Result != nil {
			n++
		}
	}
	return n
}

// waiting takes the jobs the runner would get and returns their kinds. The
// check of the project's path, which the store asks for itself, is left out.
func (r *remoteRig) waiting() []string {
	r.Helper()
	out, err := r.st.ClaimRunnerJobs(r.Context(), r.runnerID, model.RunnerClaimRequest{InstanceID: r.instance, Class: model.RunnerClassOps, Slots: 9})
	r.must(err)
	var kinds []string
	for _, j := range out.Jobs {
		if j.Kind != model.RunnerJobRepoCheck {
			kinds = append(kinds, j.Kind)
		}
	}
	return kinds
}

func TestRemoteStartRunsAgainFromItsBeginning(t *testing.T) {
	t.Parallel()
	r := newRemoteRig(t)
	r.start()
	provision := func() (Worktree, *remoteCalls) {
		q := &remoteCalls{st: r.st, projectID: r.q.projectID}
		w := RemoteWorktrees{q}
		ctx := withWork(t.Context(), "start-1")
		w.Fetch(ctx, "")
		_, err := w.EnsureInitialCommit(ctx, "", "Runners", "")
		r.must(err)
		wt, err := w.CreateFrom(ctx, "", "RUN-1", Base{})
		r.must(err)
		return wt, q
	}
	wt, q := provision()
	if q.runner() != r.runnerID {
		t.Fatalf("the start is pinned to %q", q.runner())
	}
	if !strings.HasPrefix(wt.Path, r.exec.Worktrees.Root) {
		t.Fatalf("worktree = %+v", wt)
	}
	// The server was restarted in between.
	again, q := provision()
	if again != wt || q.runner() != r.runnerID {
		t.Fatalf("the second run made %+v, want %+v", again, wt)
	}
	if n := r.count(model.RunnerJobWorktreeCreate); n != 2 {
		t.Fatalf("the runner made worktrees %d times", n)
	}
	// Two calls with the same content are two calls.
	ctx := withWork(t.Context(), "copy")
	for range 2 {
		(RemoteWorktrees{q}).CopyLocalFiles(ctx, r.repo, wt.Path, []string{"none"})
	}
	if n := r.count(model.RunnerJobWorktreeCreate); n != 4 {
		t.Fatalf("copied %d times, want 2", n-2)
	}
}

func TestRemoteCreateAfterALoss(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		f    fate
		runs int
	}{"before": {diesBefore, 1}, "after": {diesAfter, 2}, "late": {late, 1}, "unbegun": {lateUnbegun, 1}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newRemoteRig(t)
			r.during = once(model.RunnerJobWorktreeCreate, tc.f)
			r.start()
			wt, err := (RemoteWorktrees{r.q}).CreateFrom(withWork(t.Context(), "start-1"), "", "RUN-1", Base{})
			r.must(err)
			list, err := r.exec.Worktrees.ListLinked(t.Context(), r.repo)
			r.must(err)
			if len(list) != 1 || list[0].Path != wt.Path || filepath.Base(wt.Path) != "run-1" {
				t.Fatalf("worktrees = %+v, want only %+v", list, wt)
			}
			if out := strings.Fields(gitIn(t, r.repo, "branch", "--format=%(refname:short)")); len(out) != 2 {
				t.Fatalf("branches = %v", out)
			}
			if n := r.count(model.RunnerJobWorktreeCreate); n != tc.runs {
				t.Fatalf("made %d times, want %d", n, tc.runs)
			}
		})
	}
}

func TestRemoteRestoreAfterALoss(t *testing.T) {
	t.Parallel()
	r := newRemoteRig(t)
	wt, err := r.exec.Worktrees.Create(t.Context(), r.repo, "RUN-1")
	r.must(err)
	gitIn(t, r.repo, "worktree", "remove", wt.Path)
	r.during = once(model.RunnerJobWorktreeCreate, diesAfter)
	r.start()
	r.q.pin(r.runnerID)
	got, warnings, err := (RemoteWorktrees{r.q}).Recreate(withWork(t.Context(), "resume-1"), r.repo, wt.Path, wt.Branch)
	r.must(err)
	wt.Branch += "-2"
	if got != wt || len(warnings) != 1 || r.count(model.RunnerJobWorktreeCreate) != 1 {
		t.Fatalf("got %+v with %q after %v, want %+v", got, warnings, r.ran, wt)
	}
}

func TestRemoteMergeAfterALoss(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct{ f fate }{"before": {diesBefore}, "after": {diesAfter}, "late": {late}, "unbegun": {lateUnbegun}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newRemoteRig(t)
			gitIn(t, r.repo, "config", "user.name", "t")
			gitIn(t, r.repo, "config", "user.email", "t@example.com")
			gitIn(t, r.repo, "config", "commit.gpgsign", "false")
			gitIn(t, r.repo, "checkout", "-q", "-b", "feat")
			r.must(os.WriteFile(filepath.Join(r.repo, "b.txt"), []byte("b\n"), 0o644))
			gitIn(t, r.repo, "add", ".")
			gitIn(t, r.repo, "commit", "-q", "-m", "add b")
			gitIn(t, r.repo, "checkout", "-q", "main")
			r.during = once(model.RunnerJobGitMerge, tc.f)
			r.start()
			r.q.pin(r.runnerID)
			r.must((RemoteGit{r.q}).MergeTip(withWork(t.Context(), "merge-1"), r.repo, "feat", gitIn(t, r.repo, "rev-parse", "feat")))
			if _, err := os.Stat(filepath.Join(r.repo, "b.txt")); err != nil {
				t.Fatal("the branch is not merged")
			}
			if n := r.count(model.RunnerJobGitMerge); n != 1 {
				t.Fatalf("merged %d times", n)
			}
		})
	}
}

func TestRemoteGitHubAfterALoss(t *testing.T) {
	t.Parallel()
	r := newRemoteRig(t)
	r.during = once(model.RunnerJobGHMerge, diesAfter)
	r.start()
	g := RemoteGitHub{r.q}
	r.must(g.Merge(withWork(t.Context(), "merge-1"), "pr", "squash"))
	if r.gh.merges != 1 {
		t.Fatalf("merged %d times", r.gh.merges)
	}
}

func TestRemoteRerunStartsOnlyWhatIsLeft(t *testing.T) {
	t.Parallel()
	r := newRemoteRig(t)
	r.gh.failed = []int64{1, 2}
	r.during = once(model.RunnerJobGHRerun, diesAfter)
	r.start()
	r.must((RemoteGitHub{r.q}).Rerun(withWork(t.Context(), "react-1"), "pr", []int64{1, 2}))
	if want := [][]int64{{1, 2}, {2}}; !reflect.DeepEqual(r.gh.reran, want) {
		t.Fatalf("reran %v, want %v", r.gh.reran, want)
	}
}

// TestRemoteLossOutsideAWork: somebody waits at a screen, who is told.
func TestRemoteLossOutsideAWork(t *testing.T) {
	t.Parallel()
	r := newRemoteRig(t)
	r.during = once(model.RunnerJobGHMerge, diesAfter)
	r.start()
	err := (RemoteGitHub{r.q}).Merge(t.Context(), "pr", "squash")
	if !errors.Is(err, store.ErrUnavailable) || !strings.Contains(err.Error(), "It may have finished") {
		t.Fatalf("err = %v", err)
	}
}

func TestRemoteReadWithoutARunner(t *testing.T) {
	t.Parallel()
	r := newRemoteRig(t)
	w := RemoteWorktrees{r.q}
	began := time.Now()
	s, err := w.Check(t.Context(), r.repo)
	if !errors.Is(err, store.ErrUnavailable) || !strings.Contains(err.Error(), "Runner studio has not connected yet") {
		t.Fatalf("Check = %+v, %v", s, err)
	}
	if got := (RemoteState{r.q}).List(t.Context(), r.repo, gitstate.ListPage{}); got.Error != "Runner studio has not connected yet" {
		t.Fatalf("List = %+v", got)
	}
	if got := (RemoteState{r.q}).Evaluate(t.Context(), r.repo, "main", ""); got.Stage != model.BranchStageBranch || got.Error == "" {
		t.Fatalf("Evaluate = %+v", got)
	}
	if d := time.Since(began); d > remoteWait/2 {
		t.Fatalf("it took %s", d)
	}

	// Online, but busy.
	r.restart(t.Context())
	r.q.wait = 20 * time.Millisecond
	if _, err := w.Check(t.Context(), r.repo); !errors.Is(err, store.ErrUnavailable) || !errors.Is(err, errSlowRunner) {
		t.Fatalf("err = %v", err)
	}
	if got := r.waiting(); len(got) != 0 {
		t.Fatal("a question nobody waits for any more is still asked")
	}
}

func TestReleaseRemoteCalls(t *testing.T) {
	t.Parallel()
	r := newRemoteRig(t)
	for _, key := range []string{"read/a/1", "once/a/1", "agent/start-1/x/1"} {
		_, _, err := r.st.EnqueueRunnerJob(t.Context(), model.RunnerJobSpec{Key: key, Kind: model.RunnerJobGitFetch, ProjectID: r.q.projectID, Payload: gitInput{}})
		r.must(err)
	}
	r.must(ReleaseRemoteCalls(t.Context(), r.st))
	r.restart(t.Context())
	if got := r.waiting(); len(got) != 1 {
		t.Fatalf("%v are left, want the one of the start", got)
	}
}

func TestRemoteErrorsKeepTheirKind(t *testing.T) {
	t.Parallel()
	for _, c := range remoteCodes {
		in := &wireError{msg: "what happened", kind: c.err}
		if got := encodeError(in).decode(); !errors.Is(got, c.err) || got.Error() != "what happened" {
			t.Errorf("%s came back as %v", c.code, got)
		}
	}
	if got := encodeError(errors.New("other")).decode(); got.Error() != "other" {
		t.Errorf("got %v", got)
	}
}

// TestRemoteOpsAreTheKindsOfSessions keeps the list of the queue and the list
// of what a runner can do equal.
func TestRemoteOpsAreTheKindsOfSessions(t *testing.T) {
	t.Parallel()
	for kind, k := range model.RunnerJobKinds {
		if (remoteOps[kind] != nil) != (k.MinProtocol >= 3) {
			t.Errorf("%s: protocol %d, a runner can do it: %t", kind, k.MinProtocol, remoteOps[kind] != nil)
		}
	}
	for kind := range remoteOps {
		if _, ok := model.RunnerJobKinds[kind]; !ok {
			t.Errorf("the queue does not know %s", kind)
		}
	}
}

// The enum tags tell internal/compat which values an older runner knows.
func TestEnumsOfTheWireAreComplete(t *testing.T) {
	t.Parallel()
	enum := func(typ reflect.Type, field string) []string {
		f, _ := typ.FieldByName(field)
		return strings.Split(f.Tag.Get("enum"), ",")
	}
	var codes []string
	for _, c := range remoteCodes {
		codes = append(codes, c.code)
	}
	if got := enum(reflect.TypeFor[remoteError](), "Code"); !slices.Equal(got, codes) {
		t.Errorf("codes = %v, want %v", got, codes)
	}
	src, err := os.ReadFile("remote.go")
	if err != nil {
		t.Fatal(err)
	}
	var steps []string
	for _, m := range regexp.MustCompile(`(?m)^\tstep[A-Z]\w*\s*= "(\w+)"$`).FindAllStringSubmatch(string(src), -1) {
		steps = append(steps, m[1])
	}
	if got := enum(reflect.TypeFor[worktreeInput](), "Step"); len(steps) == 0 || !slices.Equal(got, steps) {
		t.Errorf("steps = %v, want %v", got, steps)
	}
}

func newTaskInput(title string) model.CreateTaskInput { return model.CreateTaskInput{Title: title} }

func newSession(t *testing.T, st *store.Store, displayID string) string {
	t.Helper()
	id, err := model.ParseDisplayID(displayID)
	if err != nil {
		t.Fatal(err)
	}
	a, err := st.CreateAgentSession(t.Context(), "test", id, model.NewAgentSession{ConversationID: "c-" + displayID, PermissionMode: "auto"})
	if err != nil {
		t.Fatal(err)
	}
	return a.ID
}

// TestRemoteRemovals does each removal while the runner is lost after it.
func TestRemoteRemovals(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		remove func(ctx context.Context, w WorktreeRunner, repo string, wt Worktree) error
		branch bool
	}{
		"keep the branch": {func(ctx context.Context, w WorktreeRunner, repo string, wt Worktree) error {
			return w.Remove(ctx, repo, wt.Path, wt.Branch, false)
		}, true},
		"with the branch": {func(ctx context.Context, w WorktreeRunner, repo string, wt Worktree) error {
			return w.Remove(ctx, repo, wt.Path, wt.Branch, true)
		}, false},
		"pull request merged": {func(ctx context.Context, w WorktreeRunner, repo string, wt Worktree) error {
			return w.RemovePRMerged(ctx, repo, wt.Path, wt.Branch, wt.BaseCommit)
		}, false},
		"merged": {func(ctx context.Context, w WorktreeRunner, repo string, wt Worktree) error {
			return w.RemoveMerged(ctx, repo, wt.Path, wt.Branch, "main")
		}, false},
		"force": {func(ctx context.Context, w WorktreeRunner, repo string, wt Worktree) error {
			return w.RemoveForce(ctx, repo, wt.Path, wt.Branch)
		}, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newRemoteRig(t)
			r.during = once(model.RunnerJobWorktreeRemove, diesAfter)
			r.start()
			r.q.pin(r.runnerID)
			w := RemoteWorktrees{r.q}
			wt, err := w.Create(t.Context(), r.repo, "RUN-1")
			r.must(err)
			r.must(tc.remove(withWork(t.Context(), "finish-1"), w, r.repo, wt))
			if exists(wt.Path) || r.exec.Worktrees.branchExists(t.Context(), r.repo, wt.Branch) != tc.branch {
				t.Fatalf("worktree there: %t, want the branch kept: %t", exists(wt.Path), tc.branch)
			}
		})
	}
}

func TestRemoteRemoveEmptyAfterALoss(t *testing.T) {
	t.Parallel()
	r := newRemoteRig(t)
	r.during = once(model.RunnerJobWorktreeRemove, diesAfter)
	r.start()
	dir := filepath.Join(r.exec.Worktrees.Root, "run", "run-9")
	r.must(os.MkdirAll(dir, 0o755))
	r.must((RemoteWorktrees{r.q}).RemoveEmpty(withWork(t.Context(), "clean-1"), dir))
	if exists(dir) || r.count(model.RunnerJobWorktreeRemove) != 1 {
		t.Fatalf("there: %t after %v", exists(dir), r.ran)
	}
}

// TestRemoteRefusalKeepsItsKind: the manager asks the owner what to do with a
// worktree that has work in it.
func TestRemoteRefusalKeepsItsKind(t *testing.T) {
	t.Parallel()
	r := newRemoteRig(t)
	r.start()
	r.q.pin(r.runnerID)
	w := RemoteWorktrees{r.q}
	wt, err := w.Create(t.Context(), r.repo, "RUN-1")
	r.must(err)
	r.must(os.WriteFile(filepath.Join(wt.Path, "new.txt"), []byte("x"), 0o644))
	want := r.exec.Worktrees.Remove(t.Context(), r.repo, wt.Path, wt.Branch, true)
	got := w.Remove(t.Context(), r.repo, wt.Path, wt.Branch, true)
	if !errors.Is(want, ErrWorktreeDirty) || !errors.Is(got, ErrWorktreeDirty) || got.Error() != want.Error() {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestRemoteRestoreCleanAndCheck(t *testing.T) {
	t.Parallel()
	r := newRemoteRig(t)
	r.start()
	r.q.pin(r.runnerID)
	ctx, w := t.Context(), RemoteWorktrees{r.q}
	wt, err := w.Create(ctx, r.repo, "RUN-1")
	r.must(err)
	gitIn(t, r.repo, "worktree", "remove", wt.Path)
	got, warnings, err := w.Restore(ctx, r.repo, wt.Path, wt.Branch, wt.BaseCommit)
	r.must(err)
	if got != wt || len(warnings) != 0 {
		t.Fatalf("restored %+v with %v", got, warnings)
	}
	r.must(os.WriteFile(filepath.Join(wt.Path, ".gitignore"), []byte("build\n"), 0o644))
	r.must(os.WriteFile(filepath.Join(wt.Path, "build"), []byte("output"), 0o644))
	gitIn(t, wt.Path, "add", ".gitignore")
	gitIn(t, wt.Path, "commit", "-q", "-m", "ignore")
	freed, found, err := w.CleanIgnored(ctx, wt.Path, nil)
	r.must(err)
	if freed == 0 || !found || exists(filepath.Join(wt.Path, "build")) {
		t.Fatalf("freed %d, found %t", freed, found)
	}

	res, err := (RemoteCheck{r.q}).Run(ctx, CheckInput{Repo: r.repo, Branch: wt.Branch, Command: "test -f .gitignore"})
	r.must(err)
	if res.SHA != gitIn(t, wt.Path, "rev-parse", "HEAD") || res.Outcome != model.CheckPassed {
		t.Fatalf("check = %+v", res)
	}

	_, err = r.st.CreateProject(ctx, "test", model.CreateProjectInput{Prefix: "NEW", Name: "New one"})
	r.must(err)
	_, err = r.st.SetDefaultRunners(ctx, "test", []string{"studio"})
	r.must(err)
	r.exec.CreateRepo = func(context.Context, RepoCreate) (string, error) {
		return "", fmt.Errorf("%w: /repos/new already exists", store.ErrInvalid)
	}
	job, err := r.st.StartRunnerRepository(ctx, "test", "NEW", "")
	r.must(err)
	if job, err = r.st.AwaitRunnerJob(ctx, job.ID, nil); err != nil || job.State != model.RunnerJobFailed || job.Error != "/repos/new already exists" {
		t.Fatalf("job %+v, %v", job, err)
	}
	r.exec.CreateRepo = func(_ context.Context, in RepoCreate) (string, error) {
		if in.Prefix != "NEW" || in.Name != "New one" || in.Owner == "" {
			t.Errorf("asked for %+v", in)
		}
		return "/repos/new", nil
	}
	job, err = r.st.StartRunnerRepository(ctx, "test", "NEW", "")
	r.must(err)
	if job, err = r.st.AwaitRunnerJob(ctx, job.ID, nil); err != nil || job.State != model.RunnerJobSucceeded {
		t.Fatalf("job %+v, %v", job, err)
	}
	if list, err := r.st.ProjectRunners(ctx, "NEW"); err != nil || len(list) != 1 || list[0].RepoPath != "/repos/new" {
		t.Fatalf("runners %+v, %v", list, err)
	}
}

func TestRemoteCanceledWork(t *testing.T) {
	t.Parallel()
	r := newRemoteRig(t)
	r.restart(t.Context())
	r.q.saw = func(j *model.RunnerJob) {
		if j.State == model.RunnerJobWaiting {
			if _, err := r.st.CancelRunnerJob(context.WithoutCancel(t.Context()), j.ID); err != nil {
				t.Error(err)
			}
		}
	}
	if _, err := (RemoteWorktrees{r.q}).CreateFrom(withWork(t.Context(), "start-1"), "", "RUN-1", Base{}); !errors.Is(err, store.ErrUnavailable) {
		t.Fatalf("err = %v", err)
	}
}
