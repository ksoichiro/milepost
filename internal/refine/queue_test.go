package refine

import (
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/store"
)

// machine is a runner without the network: it claims jobs from the store and
// runs them with an Executor.
type machine struct {
	*testing.T
	s  *store.Store
	id string
	// instance changes with every beat, as in a runner that starts again.
	instance string
	exec     *Executor

	mu   sync.Mutex
	jobs []model.RunnerClaimedJob
	stop context.CancelFunc
	done chan struct{}
}

// newMachine registers a runner that is online with the tools.
func newMachine(t *testing.T, s *store.Store, name string, r Runner, tools ...string) *machine {
	t.Helper()
	code, err := s.AddRunner(t.Context(), name)
	if err != nil {
		t.Fatal(err)
	}
	reg, err := s.RegisterRunner(t.Context(), code.Code)
	if err != nil {
		t.Fatal(err)
	}
	x := &machine{T: t, s: s, id: reg.RunnerID, exec: stepExecutor(r)}
	x.exec.Workspace.(*fakeWorkspace).calls = make(chan string, 99)
	if len(tools) == 0 {
		tools = []string{"claude"}
	}
	x.beat(tools...)
	return x
}

func (x *machine) beat(tools ...string) {
	x.Helper()
	x.instance += "i"
	caps := map[string]model.RunnerTool{}
	for _, n := range tools {
		caps[n] = model.RunnerTool{Found: true}
	}
	if _, err := x.s.HeartbeatRunner(x.Context(), x.id, model.RunnerHeartbeat{InstanceID: x.instance, Starting: true,
		Protocol: model.RunnerProtocol, Capabilities: model.RunnerCapabilities{Tools: caps}}); err != nil {
		x.Fatal(err)
	}
}

func (x *machine) claim(slots int, known ...string) *model.RunnerClaimReply {
	out, err := x.s.ClaimRunnerJobs(context.Background(), x.id, model.RunnerClaimRequest{InstanceID: x.instance, Class: model.RunnerClassAI, Slots: slots, KnownCanceled: known})
	if err != nil {
		x.Errorf("claim: %v", err)
		return &model.RunnerClaimReply{}
	}
	return out
}

// next claims one job, for tests that answer by hand.
func (x *machine) next() model.RunnerClaimedJob {
	x.Helper()
	var j model.RunnerClaimedJob
	waitFor(x.T, "a job", func() bool {
		if out := x.claim(1); len(out.Jobs) > 0 {
			j = out.Jobs[0]
		}
		return j.ID != ""
	})
	return j
}

func (x *machine) run(ctx context.Context, j model.RunnerClaimedJob) error {
	rep := model.RunnerJobReport{ClaimToken: j.ClaimToken, Outcome: model.RunnerOutcomeSuccess}
	out, err := x.exec.Do(ctx, j, io.Discard, nil)
	switch {
	case ctx.Err() != nil:
		rep.Outcome = model.RunnerOutcomeCanceled
	case err != nil:
		rep.Outcome, rep.Error = model.RunnerOutcomeFailure, err.Error()
	default:
		rep.Result = out
	}
	return x.s.ReportRunnerJob(context.Background(), x.id, j.ID, rep)
}

// serve runs what comes until the test ends or halt is called.
func (x *machine) serve() *machine {
	ctx, cancel := context.WithCancel(context.Background())
	x.stop, x.done = cancel, make(chan struct{})
	go func() {
		defer close(x.done)
		var wg sync.WaitGroup
		defer wg.Wait()
		held := map[string]context.CancelFunc{}
		var stopped []string
		for ctx.Err() == nil {
			out := x.claim(4, stopped...)
			for _, id := range out.Canceled {
				if c := held[id]; c != nil {
					c()
					stopped = append(stopped, id)
				}
			}
			for _, j := range out.Jobs {
				x.mu.Lock()
				x.jobs = append(x.jobs, j)
				x.mu.Unlock()
				jctx, c := context.WithCancel(ctx)
				held[j.ID] = c
				wg.Go(func() { _ = x.run(jctx, j) })
			}
			time.Sleep(5 * time.Millisecond)
		}
	}()
	x.Cleanup(x.halt)
	return x
}

func (x *machine) halt() { x.stop(); <-x.done }

func (x *machine) kinds() []string {
	x.mu.Lock()
	defer x.mu.Unlock()
	var out []string
	for _, j := range x.jobs {
		out = append(out, j.Kind)
	}
	return out
}

func (x *machine) serves(prefix string) {
	x.Helper()
	runners(x.T, x.s, prefix, x)
}

// runners sets the project's list, with a path on each machine.
func runners(t *testing.T, s *store.Store, prefix string, xs ...*machine) {
	t.Helper()
	all, err := s.ListRunners(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	in := []model.ProjectRunnerInput{}
	for _, x := range xs {
		for _, r := range all {
			if r.ID == x.id {
				in = append(in, model.ProjectRunnerInput{Runner: r.Name, RepoPath: "/on/" + r.Name})
			}
		}
	}
	if _, err := s.SetProjectRunners(t.Context(), "owner", prefix, in); err != nil {
		t.Fatal(err)
	}
}

func aiJobs(t *testing.T, s *store.Store) []model.RunnerJob {
	t.Helper()
	all, err := s.ListRunnerJobs(t.Context(), "", "")
	if err != nil {
		t.Fatal(err)
	}
	return slices.DeleteFunc(all, func(j model.RunnerJob) bool { return !strings.HasPrefix(j.Kind, "ai.") })
}

func waitRefine(t *testing.T, s *store.Store, id model.DisplayID, want model.RefinementState) model.Refinement {
	t.Helper()
	var r model.Refinement
	waitFor(t, "refinement "+string(want), func() bool {
		d, err := s.GetTask(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		if len(d.Refinements) == 0 {
			return false
		}
		r = d.Refinements[0]
		return r.State == want
	})
	return r
}

// bareManager is the manager of a server without a CLI.
func bareManager(t *testing.T, s *store.Store, cfg Config) *Manager {
	t.Helper()
	if cfg.LightModel == nil {
		cfg.LightModel = ptr("") // one job less per run
	}
	m := NewManager(s, nil, cfg, "claude was not found")
	t.Cleanup(m.Close)
	return m
}

func queueProject(t *testing.T, s *store.Store) model.DisplayID {
	t.Helper()
	newProject(t, s, "AAA", model.CreateProjectInput{RefineAutoApply: ptr(true)})
	return newTask(t, s, "AAA")
}

func TestQueueRefine(t *testing.T) {
	s := newStore(t)
	id := queueProject(t, s)
	r := newFakeRunner()
	x := newMachine(t, s, "studio", r).serve()
	x.serves("AAA")
	m := bareManager(t, s, Config{Language: "Japanese", Model: "opus"})
	if _, err := m.Start(t.Context(), "owner", id); err != nil {
		t.Fatal(err)
	}
	c := r.next(t)
	if c.in.RepoPath != "/on/studio" || c.in.Model != "opus" || c.workDir != "/snap" || c.in.Title != "rough idea" {
		t.Errorf("input = %+v in %q", c.in, c.workDir)
	}
	c.reply <- result{out: Output{Title: "Refined", Body: "done"}}
	waitRefine(t, s, id, model.RefinementSucceeded)
	if d, _ := s.GetTask(t.Context(), id); d.Title != "Refined" {
		t.Errorf("title = %q", d.Title)
	}
	// What the run needed is forgotten once it is recorded.
	waitFor(t, "the release", func() bool { w, err := s.RunnerWorks(t.Context()); return err == nil && len(w) == 0 })
}

// Projects without a list keep the path they had, and write nothing.
func TestQueueNotUsedWithoutAList(t *testing.T) {
	s := newStore(t)
	id := newTaskIn(t, s)
	newMachine(t, s, "studio", newFakeRunner()).serve()
	r := newFakeRunner()
	m := newTestManager(t, s, r, Config{})
	if _, err := m.Start(t.Context(), "owner", id); err != nil {
		t.Fatal(err)
	}
	r.next(t).reply <- result{out: Output{Title: "T", Body: "B"}}
	waitRefine(t, s, id, model.RefinementSucceeded)
	works, err := s.RunnerWorks(t.Context())
	if jobs := aiJobs(t, s); len(jobs) != 0 || len(works) != 0 || err != nil {
		t.Errorf("jobs = %+v, works = %+v, %v", jobs, works, err)
	}
}

func newTaskIn(t *testing.T, s *store.Store) model.DisplayID {
	t.Helper()
	newProject(t, s, "AAA", model.CreateProjectInput{RepoPath: ptr(t.TempDir())})
	return newTask(t, s, "AAA")
}

func TestQueueFailureNamesTheRunner(t *testing.T) {
	s := newStore(t)
	id := queueProject(t, s)
	x := newMachine(t, s, "studio", newFakeRunner())
	x.exec.Workspace.(*fakeWorkspace).checkErr = errors.New("stat")
	x.serve().serves("AAA")
	m := bareManager(t, s, Config{})
	if _, err := m.Start(t.Context(), "owner", id); err != nil {
		t.Fatal(err)
	}
	waitRefine(t, s, id, model.RefinementFailed)
	d, _ := s.GetTask(t.Context(), id)
	if n := len(d.Comments); n == 0 || !strings.Contains(d.Comments[n-1].Body, "on the runner studio") {
		t.Errorf("comments = %+v", d.Comments)
	}
}

// A restart in the middle keeps the steps that ended and the job that runs.
func TestQueueRefineOutlivesTheServer(t *testing.T) {
	s := newStore(t)
	id := queueProject(t, s)
	r := &difficultyRunner{fakeRunner: newFakeRunner(), difficulty: "simple"}
	x := newMachine(t, s, "studio", r).serve()
	x.serves("AAA")
	cfg := Config{Model: "opus", LightModel: ptr("haiku")}
	m := bareManager(t, s, cfg)
	if _, err := m.Start(t.Context(), "owner", id); err != nil {
		t.Fatal(err)
	}
	c := r.next(t)
	if c.in.Model != "haiku" {
		t.Errorf("model = %q", c.in.Model)
	}
	m.Close()
	waitRefine(t, s, id, model.RefinementRunning)
	if err := s.RecoverRunnerJobs(t.Context()); err != nil {
		t.Fatal(err)
	}
	// The runner answers while no server listens.
	c.reply <- result{out: Output{Title: "Refined", Body: "done"}}
	waitFor(t, "the result", func() bool {
		return slices.ContainsFunc(aiJobs(t, s), func(j model.RunnerJob) bool {
			return j.Kind == model.RunnerJobAIRefine && j.State == model.RunnerJobSucceeded
		})
	})
	again := bareManager(t, s, cfg)
	if err := again.Recover(t.Context()); err != nil {
		t.Fatal(err)
	}
	waitRefine(t, s, id, model.RefinementSucceeded)
	if got := x.kinds(); !slices.Equal(got, []string{model.RunnerJobAIDifficulty, model.RunnerJobAIRefine}) {
		t.Errorf("jobs run = %q", got)
	}
	if d, _ := s.GetTask(t.Context(), id); d.Title != "Refined" {
		t.Errorf("title = %q", d.Title)
	}
}

func TestQueueStop(t *testing.T) {
	for _, running := range []bool{false, true} {
		s := newStore(t)
		id := queueProject(t, s)
		r := newFakeRunner()
		x := newMachine(t, s, "studio", r)
		x.serves("AAA")
		m := bareManager(t, s, Config{})
		run, err := m.Start(t.Context(), "owner", id)
		if err != nil {
			t.Fatal(err)
		}
		var c *call
		if running {
			x.serve()
			c = r.next(t)
		} else {
			waitFor(t, "the job", func() bool { return len(aiJobs(t, s)) == 1 })
		}
		if _, err := m.Stop(t.Context(), id, run.ID); err != nil {
			t.Fatal(err)
		}
		waitRefine(t, s, id, model.RefinementFailed)
		if c != nil {
			select {
			case <-c.ctx.Done():
			case <-time.After(5 * time.Second):
				t.Error("the runner went on")
			}
		}
		waitFor(t, "the job's end", func() bool { return aiJobs(t, s)[0].State == model.RunnerJobCanceled })
	}
}

// Canceling the job itself ends the work too.
func TestQueueCancelJob(t *testing.T) {
	s := newStore(t)
	id := queueProject(t, s)
	newMachine(t, s, "studio", newFakeRunner()).serves("AAA")
	m := bareManager(t, s, Config{})
	if _, err := m.Start(t.Context(), "owner", id); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the job", func() bool { return len(aiJobs(t, s)) == 1 })
	if _, err := s.CancelRunnerJob(t.Context(), aiJobs(t, s)[0].ID); err != nil {
		t.Fatal(err)
	}
	waitRefine(t, s, id, model.RefinementFailed)
}

// A runner that vanishes costs a claim. The third loss ends the run.
func TestQueueLostRunner(t *testing.T) {
	s := newStore(t)
	id := queueProject(t, s)
	x := newMachine(t, s, "studio", newFakeRunner())
	x.serves("AAA")
	m := bareManager(t, s, Config{})
	if _, err := m.Start(t.Context(), "owner", id); err != nil {
		t.Fatal(err)
	}
	first := x.next()
	x.beat("claude") // a new process of the runner: what it held is lost
	second := x.next()
	if second.ID != first.ID || second.ClaimToken == first.ClaimToken {
		t.Fatalf("claimed %+v after %+v", second, first)
	}
	rep := model.RunnerJobReport{ClaimToken: first.ClaimToken, Outcome: model.RunnerOutcomeSuccess, Result: []byte(`{"output":{"output":{"Title":"stale","Body":"b"}}}`)}
	if err := s.ReportRunnerJob(t.Context(), x.id, first.ID, rep); !errors.Is(err, store.ErrConflict) {
		t.Errorf("the result of a lost claim: %v", err)
	}
	x.beat("claude")
	x.next()
	x.beat("claude")
	waitRefine(t, s, id, model.RefinementFailed)
	if d, _ := s.GetTask(t.Context(), id); d.Title != "rough idea" {
		t.Errorf("title = %q", d.Title)
	}
}

func TestQueueResultCountsOnce(t *testing.T) {
	s := newStore(t)
	id := queueProject(t, s)
	x := newMachine(t, s, "studio", newFakeRunner())
	x.serves("AAA")
	m := bareManager(t, s, Config{})
	if _, err := m.Start(t.Context(), "owner", id); err != nil {
		t.Fatal(err)
	}
	j := x.next()
	rep := model.RunnerJobReport{ClaimToken: j.ClaimToken, Outcome: model.RunnerOutcomeSuccess, Result: []byte(`{"output":{"output":{"Title":"once","Body":"b"}}}`)}
	if err := s.ReportRunnerJob(t.Context(), x.id, j.ID, rep); err != nil {
		t.Fatal(err)
	}
	rep.Result = []byte(`{"output":{"output":{"Title":"twice","Body":"b"}}}`)
	if err := s.ReportRunnerJob(t.Context(), x.id, j.ID, rep); !errors.Is(err, store.ErrConflict) {
		t.Errorf("second report: %v", err)
	}
	waitRefine(t, s, id, model.RefinementSucceeded)
	if d, _ := s.GetTask(t.Context(), id); d.Title != "once" {
		t.Errorf("title = %q", d.Title)
	}
}

// An automatic run moves to the other backend at a usage limit, and only that
// runner's account counts as used up.
func TestQueueSwitchesBackend(t *testing.T) {
	s := newStore(t)
	id := queueProject(t, s)
	r := newFakeRunner()
	x := newMachine(t, s, "studio", r, "claude", "codex").serve()
	x.serves("AAA")
	if err := s.SetRefineAutoFallbacks(t.Context(), "owner", []string{model.RefineBackendCodex}); err != nil {
		t.Fatal(err)
	}
	m := bareManager(t, s, Config{})
	if _, err := m.StartAuto(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	r.next(t).reply <- result{err: &Error{Kind: model.RefineErrorUsageLimit, Reason: "Usage limit."}}
	c := r.next(t)
	// A restart goes on with the backend the run moved to.
	m.Close()
	m = bareManager(t, s, Config{})
	if err := m.Recover(t.Context()); err != nil {
		t.Fatal(err)
	}
	c.reply <- result{out: Output{Title: "Refined", Body: "b"}}
	if got := waitRefine(t, s, id, model.RefinementSucceeded); got.Backend != "codex" {
		t.Errorf("backend = %q", got.Backend)
	}
	if got := x.kinds(); len(got) != 2 {
		t.Errorf("jobs = %q", got)
	}
}

func TestQueueUsageLimitBelongsToTheRunner(t *testing.T) {
	s := newStore(t)
	id := queueProject(t, s)
	r := newFakeRunner()
	x := newMachine(t, s, "studio", r).serve()
	x.serves("AAA")
	m := bareManager(t, s, Config{})
	if _, err := m.StartAuto(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	r.next(t).reply <- result{err: &Error{Kind: model.RefineErrorUsageLimit, Reason: "Usage limit."}}
	waitRefine(t, s, id, model.RefinementFailed)
	for runner, want := range map[string]bool{x.id: true, "": false} {
		if got, err := m.atLimit(t.Context(), runner, "claude"); err != nil || got != want {
			t.Errorf("atLimit(%q) = %v, %v", runner, got, err)
		}
	}
}

func TestQueueBlanksAndModel(t *testing.T) {
	s := newStore(t)
	queueProject(t, s)
	r := newFakeRunner()
	r.checkOut = map[int]string{1: "Which port should it use?"}
	x := newMachine(t, s, "studio", r).serve()
	x.serves("AAA")
	m := bareManager(t, s, Config{})
	const body = "**[TBD: which one of the above]**"
	if got := m.CheckTaskBlanks(t.Context(), "AAA", "English", "t", body); !strings.Contains(got, "Which port should it use?") {
		t.Errorf("body = %q", got)
	}
	// The jobs of a request are gone with its answer.
	for _, j := range aiJobs(t, s) {
		if len(j.Result) != 0 || !j.Final() {
			t.Errorf("job = %+v", j)
		}
	}
	if _, err := s.SetDefaultRunners(t.Context(), "owner", []string{"studio"}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.UpdateSettings(t.Context(), "owner", model.UpdateSettingsInput{RefineModel: ptr("opus")}); err != nil {
		t.Fatal(err)
	}
	// The model of agent sessions is checked where work without a project runs.
	if _, err := m.UpdateSettings(t.Context(), "owner", model.UpdateSettingsInput{AgentModel: ptr("sonnet")}); err != nil {
		t.Fatal(err)
	}
	if got := r.checkedModels(); !slices.Equal(got, []string{"opus", "sonnet"}) {
		t.Errorf("checked = %q", got)
	}
}

func TestQueueOfflineRunner(t *testing.T) {
	s := newStore(t)
	id := queueProject(t, s)
	code, err := s.AddRunner(t.Context(), "away")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetProjectRunners(t.Context(), "owner", "AAA", []model.ProjectRunnerInput{{Runner: code.Runner.Name, RepoPath: "/x"}}); err != nil {
		t.Fatal(err)
	}
	m := bareManager(t, s, Config{})
	if _, err := m.StartAuto(t.Context(), id); !errors.Is(err, ErrNoRunner) || !errors.Is(err, ErrUnavailable) {
		t.Errorf("automatic start: %v", err)
	}
	// Somebody waits for this answer, so the body stays as it is.
	const body = "**[TBD: which port and which host and why]**"
	if got := m.CheckTaskBlanks(t.Context(), "AAA", "Japanese", "t", body); got != body {
		t.Errorf("body = %q", got)
	}
	if jobs := aiJobs(t, s); len(jobs) != 0 {
		t.Errorf("jobs = %+v", jobs)
	}
	// What the owner starts waits for the machine.
	if _, err := m.Start(t.Context(), "owner", id); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "a waiting job", func() bool { j := aiJobs(t, s); return len(j) == 1 && j[0].State == model.RunnerJobWaiting })
}

func TestQueueAnalysisAndScan(t *testing.T) {
	s := newStore(t)
	manualApplied(t, s, "AAA")
	ar := newAnalyzingRunner()
	ar.sugg = []Suggestion{{Text: "Rule.", Rationale: "r"}}
	x := newMachine(t, s, "studio", ar).serve()
	x.serves("AAA")
	m := bareManager(t, s, Config{Model: "sonnet"})
	a, err := m.StartAnalysis(t.Context(), "owner", "AAA", model.AnalysisManual, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if got := waitAnalysis(t, s, a.ID, model.AnalysisSucceeded); len(got.Suggestions) != 1 {
		t.Errorf("analysis = %+v", got)
	}
	if in := <-ar.seen; in.Model != "sonnet" || len(in.Refinements) != 1 {
		t.Errorf("analyze input = %+v", in)
	}
	x.halt()

	newProject(t, s, "BBB", model.CreateProjectInput{})
	one, two := newTask(t, s, "BBB"), newTask(t, s, "BBB")
	rr := newRelatingRunner()
	rr.found = []RelatedCandidate{{ID: two.String(), Kind: "duplicates", Reason: "same"}}
	newMachine(t, s, "laptop", rr).serve().serves("BBB")
	if _, err := m.StartRelationScan(t.Context(), "owner", one); err != nil {
		t.Fatal(err)
	}
	if got := waitScan(t, s, one, model.ScanSucceeded); len(got.Candidates) != 1 {
		t.Errorf("scan = %+v", got)
	}
}

func TestQueueSearch(t *testing.T) {
	s := newStore(t)
	newProject(t, s, "AAA", model.CreateProjectInput{})
	one := newTask(t, s, "AAA")
	r := newSearchingRunner()
	r.tr = &Translation{Query: "open:true", Remainder: "rest"}
	r.found = []JudgeMatch{{ID: one.String(), Reason: "small"}}
	x := newMachine(t, s, "studio", r).serve()
	x.serves("AAA")
	if _, err := s.SetDefaultRunners(t.Context(), "owner", []string{"studio"}); err != nil {
		t.Fatal(err)
	}
	m := bareManager(t, s, Config{})
	st, err := m.StartAISearch(t.Context(), "owner", "AAA", "easy ones", "")
	if err != nil {
		t.Fatal(err)
	}
	if got := waitSearch(t, s, st.ID, model.ScanSucceeded); len(got.Matches) != 1 || got.Query != "open:true" {
		t.Errorf("search = %+v", got)
	}
	if got := x.kinds(); !slices.Equal(got, []string{model.RunnerJobAITranslate, model.RunnerJobAIJudge}) {
		t.Errorf("jobs = %q", got)
	}
}

func TestQueueSort(t *testing.T) {
	for _, tools := range [][]string{nil, {"WebFetch(domain:example.com)"}} {
		s, id := inboxSetup(t)
		r := newSortingRunner()
		r.read = SortReadOutput{Opened: true, Text: "Alice asks."}
		x := newMachine(t, s, "studio", r)
		x.exec.ReadTools = tools
		x.serve()
		if _, err := s.SetDefaultRunners(t.Context(), "owner", []string{"studio"}); err != nil {
			t.Fatal(err)
		}
		x.serves("IN")
		// The settings of the server do not reach the runner.
		m := bareManager(t, s, Config{SortReadTools: []string{"mcp__slack__get_thread"}})
		if _, err := m.StartSort(t.Context(), "owner", id); err != nil {
			t.Fatal(err)
		}
		want := model.SortReadUnavailable
		if tools != nil {
			want = model.SortReadDone
		}
		if got := waitSort(t, s, id, model.ScanSucceeded); got.Outcome != model.SortMoved || got.ReadState != want {
			t.Errorf("tools %q: sort = %+v", tools, got)
		}
	}
}

// Work whose record ended meanwhile, or that cannot be read, is not kept.
func TestQueueResumeDropsWhatItCannotUse(t *testing.T) {
	s := newStore(t)
	id := queueProject(t, s)
	newMachine(t, s, "studio", newFakeRunner()).serves("AAA")
	m := bareManager(t, s, Config{})
	run, err := m.Start(t.Context(), "owner", id)
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the job", func() bool { return len(aiJobs(t, s)) == 1 })
	m.Close()
	for _, k := range []string{queueWorkKey(model.RunnerWorkRefinement, run.ID), queueWorkKey(model.RunnerWorkSearch, "gone")} {
		if err := s.SaveRunnerWork(t.Context(), model.RunnerWork{Key: k, State: []byte(`{}`)}); err != nil {
			t.Fatal(err)
		}
	}
	if err := bareManager(t, s, Config{}).Recover(t.Context()); err != nil {
		t.Fatal(err)
	}
	waitRefine(t, s, id, model.RefinementFailed)
	if w, err := s.RunnerWorks(t.Context()); err != nil || len(w) != 0 {
		t.Errorf("works = %+v, %v", w, err)
	}
	if j := aiJobs(t, s); j[0].State != model.RunnerJobCanceled {
		t.Errorf("job = %+v", j[0])
	}
}

// A project that cannot start keeps no other project from starting, although
// its task is older and one tick starts one run.
func TestQueueAutoStartPassesOverAProjectThatWaits(t *testing.T) {
	here := t.TempDir()
	for name, block := range map[string]func(*testing.T, *store.Store){
		"no CLI on the server": func(t *testing.T, s *store.Store) {
			newProject(t, s, "OLD", model.CreateProjectInput{RepoPath: &here, RefineAutoStart: ptr(true)})
		},
		"a runner with another tool": func(t *testing.T, s *store.Store) {
			newProject(t, s, "OLD", model.CreateProjectInput{})
			newMachine(t, s, "other", newFakeRunner(), "codex").serves("OLD")
			if _, err := s.UpdateProject(t.Context(), "owner", "OLD", model.UpdateProjectInput{RefineAutoStart: ptr(true)}); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := newStore(t)
			block(t, s)
			for range 3 {
				newTask(t, s, "OLD")
			}
			id := queueProject(t, s)
			r := newFakeRunner()
			newMachine(t, s, "studio", r).serve().serves("AAA")
			if _, err := s.UpdateProject(t.Context(), "owner", "AAA", model.UpdateProjectInput{RefineAutoStart: ptr(true)}); err != nil {
				t.Fatal(err)
			}
			m := bareManager(t, s, Config{})
			NewAutoStarter(s, m, func(context.Context) (time.Duration, error) { return 0, nil },
				func(context.Context) (int, error) { return 1, nil }, func() time.Time { return time.Now().Add(time.Minute) }).Tick(t.Context())
			r.next(t).reply <- result{out: Output{Title: "Refined", Body: "b"}}
			waitRefine(t, s, id, model.RefinementSucceeded)
		})
	}
}

// The limit of the server's own account is no reason of a runner.
func TestQueueSkipsAMissingToolSilently(t *testing.T) {
	s := newStore(t)
	id := queueProject(t, s)
	r := newFakeRunner()
	newMachine(t, s, "studio", r, "codex").serve().serves("AAA")
	if err := s.SetRefineAutoFallbacks(t.Context(), "owner", []string{"codex"}); err != nil {
		t.Fatal(err)
	}
	m := bareManager(t, s, Config{})
	m.limited[limitedOn("", "claude")] = time.Now().Add(time.Hour)
	if _, err := m.StartAuto(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	r.next(t).reply <- result{out: Output{Title: "Refined", Body: "b"}}
	if got := waitRefine(t, s, id, model.RefinementSucceeded); got.Backend != "codex" {
		t.Errorf("backend = %q", got.Backend)
	}
	d, err := s.GetTask(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range d.Comments {
		if strings.Contains(c.Body, "usage limit") {
			t.Errorf("comment = %q", c.Body)
		}
	}
}

// Nobody waits for a text check or a model check of a server that was killed.
func TestRecoverDropsUnstoredCalls(t *testing.T) {
	s := newStore(t)
	queueProject(t, s)
	newMachine(t, s, "studio", newFakeRunner()).serves("AAA")
	for _, k := range []transientKind{transientBlanks, transientModelCheck} {
		m := bareManager(t, s, Config{})
		b, _ := m.transient("claude", k, "")
		if _, err := s.SetDefaultRunners(t.Context(), "owner", []string{"studio"}); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() {
			defer close(done)
			_, _ = b.runner.(difficultyClassifier).ClassifyDifficulty(ctx, model.RefineContext{Title: "t"}, "haiku")
		}()
		waitFor(t, "the job", func() bool { j := aiJobs(t, s); return len(j) > 0 && j[0].State == model.RunnerJobWaiting })
		if err := bareManager(t, s, Config{}).Recover(t.Context()); err != nil {
			t.Fatal(err)
		}
		if j := aiJobs(t, s); j[0].State != model.RunnerJobCanceled {
			t.Errorf("%s job = %+v", k, j[0])
		}
		cancel()
		<-done
	}
}

func TestQueueAnalysisPassesOverAProjectWithoutCLI(t *testing.T) {
	s := newStore(t)
	manualApplied(t, s, "OLD")
	manualApplied(t, s, "NEW")
	newMachine(t, s, "studio", newFakeRunner()).serves("NEW")
	NewAnalysisScheduler(s, bareManager(t, s, Config{}), time.Now).Tick(t.Context())
	for prefix, want := range map[string]int{"OLD": 0, "NEW": 1} {
		if list, err := s.ListRefineAnalyses(t.Context(), prefix); err != nil || len(list) != want {
			t.Errorf("%s: %d analyses, %v, want %d", prefix, len(list), err, want)
		}
	}
}

func backendsOf(t *testing.T, m *Manager, project string) (*model.RefineStatus, map[string]model.RefineBackendStatus) {
	t.Helper()
	st, err := m.StatusOf(t.Context(), project)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]model.RefineBackendStatus{}
	for _, b := range st.Backends {
		out[b.Name] = b
	}
	return st, out
}

// The button offers what a start would accept, which the machine of the server
// does not decide once the project has a list.
func TestStatusFollowsTheProjectsRunners(t *testing.T) {
	s := newStore(t)
	queueProject(t, s)
	m := bareManager(t, s, Config{})
	m.AddBackend(model.RefineBackendCodex, nil, "", "codex was not found")

	st, got := backendsOf(t, m, "AAA")
	if st.Available || st.RunnerList || st.Reason != "claude was not found" || got["codex"].Reason != "codex was not found" {
		t.Errorf("without a list: %+v", st)
	}

	newMachine(t, s, "studio", newFakeRunner(), "codex").serves("AAA")
	st, got = backendsOf(t, m, "AAA")
	if !st.Available || !st.RunnerList || st.Reason != "" || !got["codex"].Available || got["claude"].Available {
		t.Errorf("with a runner: %+v", st)
	}
	if want := "No runner of this project has claude."; got["claude"].Reason != want {
		t.Errorf("reason = %q, want %q", got["claude"].Reason, want)
	}
	// The default list is another one.
	if st, _ = backendsOf(t, m, ""); st.Available || st.RunnerList {
		t.Errorf("without a project: %+v", st)
	}
	if _, err := m.StatusOf(t.Context(), "NONE"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("unknown project: %v", err)
	}
}

// A start waits for a runner that is away, a model check does not.
func TestStatusWithAnOfflineRunner(t *testing.T) {
	s := newStore(t)
	queueProject(t, s)
	if _, err := s.AddRunner(t.Context(), "away"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetProjectRunners(t.Context(), "owner", "AAA", []model.ProjectRunnerInput{{Runner: "away", RepoPath: "/x"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetDefaultRunners(t.Context(), "owner", []string{"away"}); err != nil {
		t.Fatal(err)
	}
	m := bareManager(t, s, Config{})
	if st, got := backendsOf(t, m, "AAA"); !st.Available || !got["claude"].Available {
		t.Errorf("project: %+v", st)
	}
	if st, got := backendsOf(t, m, ""); st.Available || !st.RunnerList || got["claude"].Reason != "The runner away is offline." || st.Reason != got["claude"].Reason {
		t.Errorf("default list: %+v", st)
	}
}

func TestStatusFollowsTheDefaultRunners(t *testing.T) {
	s := newStore(t)
	queueProject(t, s)
	newMachine(t, s, "studio", newFakeRunner(), "claude")
	if _, err := s.SetDefaultRunners(t.Context(), "owner", []string{"studio"}); err != nil {
		t.Fatal(err)
	}
	// The CLI of the server does not count once there is a list.
	m := bareManager(t, s, Config{})
	m.AddBackend(model.RefineBackendCodex, nil, "/bin/codex", "")
	st, got := backendsOf(t, m, "")
	if !st.Available || !got["claude"].Available || got["codex"].Available || got["codex"].Reason != "No runner of the default list has codex." {
		t.Errorf("status = %+v", st)
	}
}
