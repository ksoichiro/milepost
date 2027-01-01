package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/client"
	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/refine"
	"github.com/ksoichiro/milepost/internal/server"
	"github.com/ksoichiro/milepost/internal/store"
	"github.com/ksoichiro/milepost/internal/store/storetest"
)

// gateRunner blocks every run until release is closed or the run is cancelled.
type gateRunner struct {
	started chan struct{}
	release chan struct{}
	out     refine.Output
	// checkErr is returned by CheckModel; nil means the model probe passes.
	checkErr error
	// checkCalls counts CheckModel calls.
	checkCalls atomic.Int32
}

func newGateRunner() *gateRunner {
	return &gateRunner{
		started: make(chan struct{}, 16), release: make(chan struct{}),
		out: refine.Output{Title: "Refined title", Body: "Refined body"},
	}
}

func (g *gateRunner) Run(ctx context.Context, _ refine.Input, _ string) (refine.Output, error) {
	g.started <- struct{}{}
	select {
	case <-g.release:
		return g.out, nil
	case <-ctx.Done():
		return refine.Output{}, &refine.Error{Kind: model.RefineErrorOther, Reason: "cancelled"}
	}
}

func (g *gateRunner) CheckModel(context.Context, string) error {
	g.checkCalls.Add(1)
	return g.checkErr
}

func (g *gateRunner) CheckBlanks(context.Context, refine.CheckInput) (map[int]string, error) {
	return nil, nil
}

// captureLogs routes slog to a buffer for the test, so expected warnings do not
// clutter test output, and restores the default afterwards.
func captureLogs(t *testing.T) *syncBuffer {
	t.Helper()
	buf := &syncBuffer{}
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return buf
}

// syncBuffer is written by server goroutines and read by the test.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// newRefineServer wires a real refine manager over a fake runner. Cleanups run
// last-in first: the manager closes before the server and the store.
func newRefineServer(t *testing.T, g *gateRunner, claudePath, reason string) *client.Client {
	t.Helper()
	url, _ := refineServerURL(t, g, claudePath, reason)
	return client.New(url, "tester", "").WithHTTPClient(testHTTPClient(t))
}

func refineServerURL(t *testing.T, g *gateRunner, claudePath, reason string) (string, *store.Store) {
	t.Helper()
	captureLogs(t)
	st, err := storetest.Open(context.Background(), filepath.Join(t.TempDir(), "fuda.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	m := refine.NewManager(st, g, refine.Config{ClaudePath: claudePath, MaxConcurrent: 2, Language: "Japanese"}, reason)
	ts := httptest.NewServer(server.New(st, server.Options{Version: "test", Refine: m}))
	t.Cleanup(ts.Close)
	t.Cleanup(m.Close)
	return ts.URL, st
}

func seedTask(t *testing.T, c *client.Client, repoPath string) string {
	t.Helper()
	ctx := context.Background()
	in := model.CreateProjectInput{Prefix: "RF", Name: "Refine"}
	if repoPath != "" {
		in.RepoPath = &repoPath
	}
	if _, err := c.CreateProject(ctx, in); err != nil {
		t.Fatal(err)
	}
	// These tests exercise the manual Apply and Dismiss flow.
	if _, err := c.UpdateProject(ctx, "RF", model.UpdateProjectInput{RefineAutoApply: new(false)}); err != nil {
		t.Fatal(err)
	}
	body := "rough body"
	task, err := c.CreateTask(ctx, "RF", model.CreateTaskInput{Title: "rough idea", Body: &body})
	if err != nil {
		t.Fatal(err)
	}
	return task.DisplayID
}

func waitStarted(t *testing.T, g *gateRunner) {
	t.Helper()
	select {
	case <-g.started:
	case <-time.After(5 * time.Second):
		t.Fatal("runner was not called")
	}
}

func TestStartRefinementReturns202(t *testing.T) {
	t.Parallel()
	g := newGateRunner()
	c := newRefineServer(t, g, "/usr/bin/claude", "")
	id := seedTask(t, c, "")
	r, err := c.StartRefinement(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	if r.ID == "" || r.State != model.RefinementRunning || r.Actor != "tester" {
		t.Errorf("refinement = %+v", r)
	}
	waitStarted(t, g)
}

// newTwoBackendServer is newRefineServer with a codex runner next to claude.
func newTwoBackendServer(t *testing.T, claude, codex *gateRunner, codexPath, codexReason string) *client.Client {
	t.Helper()
	captureLogs(t)
	st, err := storetest.Open(context.Background(), filepath.Join(t.TempDir(), "fuda.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	m := refine.NewManager(st, claude, refine.Config{ClaudePath: "/usr/bin/claude", MaxConcurrent: 2, Language: "Japanese"}, "")
	m.AddBackend(model.RefineBackendCodex, codex, codexPath, codexReason)
	ts := httptest.NewServer(server.New(st, server.Options{Version: "test", Refine: m}))
	t.Cleanup(ts.Close)
	t.Cleanup(m.Close)
	return client.New(ts.URL, "tester", "").WithHTTPClient(testHTTPClient(t))
}

func TestStartRefinementChoosesTheBackend(t *testing.T) {
	t.Parallel()
	claude, codex := newGateRunner(), newGateRunner()
	c := newTwoBackendServer(t, claude, codex, "/usr/bin/codex", "")
	id := seedTask(t, c, "")
	r, err := c.StartRefinementOn(context.Background(), id, model.RefineBackendCodex)
	if err != nil {
		t.Fatal(err)
	}
	if r.Backend != model.RefineBackendCodex {
		t.Errorf("backend = %q, want codex", r.Backend)
	}
	waitStarted(t, codex)
	select {
	case <-claude.started:
		t.Error("claude ran a codex refinement")
	default:
	}
}

func TestStartRefinementWithoutBodyUsesTheDefaultBackend(t *testing.T) {
	t.Parallel()
	g := newGateRunner()
	c := newRefineServer(t, g, "/usr/bin/claude", "")
	id := seedTask(t, c, "")
	r, err := c.StartRefinement(context.Background(), id)
	if err != nil || r.Backend != model.RefineBackendClaude {
		t.Fatalf("refinement = %+v, %v; want a claude run", r, err)
	}
	waitStarted(t, g)
}

func TestStartRefinementUnknownBackendIs422(t *testing.T) {
	t.Parallel()
	c := newTwoBackendServer(t, newGateRunner(), newGateRunner(), "/usr/bin/codex", "")
	id := seedTask(t, c, "")
	_, err := c.StartRefinementOn(context.Background(), id, "gemini")
	if got := apiStatus(t, err); got != http.StatusUnprocessableEntity {
		t.Errorf("status = %d (%v), want 422", got, err)
	}
}

func TestStartRefinementUnavailableBackendIs503(t *testing.T) {
	t.Parallel()
	c := newTwoBackendServer(t, newGateRunner(), newGateRunner(), "", "codex not found: tried PATH")
	id := seedTask(t, c, "")
	_, err := c.StartRefinementOn(context.Background(), id, model.RefineBackendCodex)
	if got := apiStatus(t, err); got != http.StatusServiceUnavailable || !strings.Contains(err.Error(), "codex not found") {
		t.Errorf("status = %d (%v), want 503 with the codex reason", got, err)
	}
}

func TestStartRefinementTwiceIs409(t *testing.T) {
	t.Parallel()
	g := newGateRunner()
	c := newRefineServer(t, g, "/usr/bin/claude", "")
	id := seedTask(t, c, "")
	if _, err := c.StartRefinement(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	_, err := c.StartRefinement(context.Background(), id)
	if got := apiStatus(t, err); got != http.StatusConflict {
		t.Errorf("status = %d (%v), want 409", got, err)
	}
	waitStarted(t, g)
}

func TestStartRefinementUnavailableIs503(t *testing.T) {
	t.Parallel()
	c := newRefineServer(t, newGateRunner(), "", "claude not found: tried PATH")
	id := seedTask(t, c, "")
	_, err := c.StartRefinement(context.Background(), id)
	if got := apiStatus(t, err); got != http.StatusServiceUnavailable {
		t.Fatalf("status = %d (%v), want 503", got, err)
	}
	if !strings.Contains(err.Error(), "claude not found: tried PATH") {
		t.Errorf("err = %v, want the reason", err)
	}
}

func TestRefineStatusListsRunning(t *testing.T) {
	t.Parallel()
	g := newGateRunner()
	c := newRefineServer(t, g, "/usr/bin/claude", "")
	ctx := context.Background()
	s, err := c.RefineStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !s.Available || s.DefaultLanguage != "Japanese" || len(s.Running) != 0 {
		t.Errorf("idle status = %+v", s)
	}

	id := seedTask(t, c, "")
	r, err := c.StartRefinement(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	waitStarted(t, g)
	s, err = c.RefineStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Running) != 1 || s.Running[0].RefinementID != r.ID || s.Running[0].DisplayID != id {
		t.Errorf("running status = %+v", s)
	}
}

func TestRefineStatusUnavailableReportsReason(t *testing.T) {
	t.Parallel()
	c := newRefineServer(t, newGateRunner(), "", "claude not found")
	s, err := c.RefineStatus(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if s.Available || s.Reason != "claude not found" {
		t.Errorf("status = %+v", s)
	}
}

func TestApplyRefinementOverHTTP(t *testing.T) {
	t.Parallel()
	g := newGateRunner()
	c := newRefineServer(t, g, "/usr/bin/claude", "")
	ctx := context.Background()
	id := seedTask(t, c, "")
	r, err := c.StartRefinement(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	waitStarted(t, g)
	close(g.release)

	deadline := time.Now().Add(5 * time.Second)
	for {
		d, err := c.GetTask(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if len(d.Refinements) > 0 && d.Refinements[0].State == model.RefinementSucceeded {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("refinement did not succeed")
		}
		time.Sleep(5 * time.Millisecond)
	}

	task, err := c.ApplyRefinement(ctx, id, r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if task.Title != "Refined title" {
		t.Errorf("title = %q", task.Title)
	}
	if task.Body == nil || !strings.HasPrefix(*task.Body, "Refined body") {
		t.Errorf("body = %v", task.Body)
	}
}

// A project without a runner list keeps the path it always had: the server runs
// the work itself and queues nothing.
func TestRefineWithoutRunnersQueuesNothing(t *testing.T) {
	g := newGateRunner()
	c := newRefineServer(t, g, "/usr/bin/claude", "")
	ctx := context.Background()
	id := seedTask(t, c, t.TempDir())
	if rs, err := c.ProjectRunners(ctx, "RF"); err != nil || len(rs) != 0 {
		t.Fatalf("runners = %+v, %v", rs, err)
	}
	if _, err := c.StartRefinement(ctx, id); err != nil {
		t.Fatal(err)
	}
	waitStarted(t, g)
	noJobs := func(when string) {
		t.Helper()
		if jobs, err := c.ListRunnerJobs(ctx, "", ""); err != nil || len(jobs) != 0 {
			t.Errorf("jobs %s = %+v, %v", when, jobs, err)
		}
	}
	noJobs("during the run")
	close(g.release)
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		d, err := c.GetTask(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if len(d.Refinements) > 0 && d.Refinements[0].State == model.RefinementSucceeded {
			break
		}
		if time.Now().After(end) {
			t.Fatal("refinement did not succeed")
		}
	}
	noJobs("after the run")
}

func TestDismissRefinementOverHTTP(t *testing.T) {
	t.Parallel()
	g := newGateRunner()
	c := newRefineServer(t, g, "/usr/bin/claude", "")
	ctx := context.Background()
	id := seedTask(t, c, "")
	r, err := c.StartRefinement(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	waitStarted(t, g)
	close(g.release)

	deadline := time.Now().Add(5 * time.Second)
	for {
		d, err := c.GetTask(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if len(d.Refinements) > 0 && d.Refinements[0].State == model.RefinementSucceeded {
			if !d.RefinePending {
				t.Error("succeeded proposal is not pending")
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("refinement did not succeed")
		}
		time.Sleep(5 * time.Millisecond)
	}

	task, err := c.DismissRefinement(ctx, id, r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if task.RefinePending {
		t.Error("dismissed proposal is still pending")
	}
	if _, err := c.DismissRefinement(ctx, id, r.ID); apiStatus(t, err) != http.StatusConflict {
		t.Errorf("second dismiss = %v, want 409", err)
	}
}

func TestAutoApplyAndReviewOverHTTP(t *testing.T) {
	t.Parallel()
	g := newGateRunner()
	c := newRefineServer(t, g, "/usr/bin/claude", "")
	ctx := context.Background()
	id := seedTask(t, c, "")
	if _, err := c.UpdateProject(ctx, "RF", model.UpdateProjectInput{RefineAutoApply: new(true)}); err != nil {
		t.Fatal(err)
	}
	r, err := c.StartRefinement(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	waitStarted(t, g)
	close(g.release)

	deadline := time.Now().Add(5 * time.Second)
	for {
		d, err := c.GetTask(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if len(d.Refinements) > 0 && d.Refinements[0].State == model.RefinementSucceeded {
			if !d.Refinements[0].AutoApplied {
				t.Error("refinement was not auto-applied")
			}
			if d.Title != "Refined title" {
				t.Errorf("title = %q, want the proposal", d.Title)
			}
			if !d.RefinePending {
				t.Error("auto-applied proposal is not awaiting review")
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("refinement did not succeed")
		}
		time.Sleep(5 * time.Millisecond)
	}

	task, err := c.ReviewRefinement(ctx, id, r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if task.RefinePending {
		t.Error("reviewed proposal is still pending")
	}
	if _, err := c.ReviewRefinement(ctx, id, r.ID); apiStatus(t, err) != http.StatusConflict {
		t.Errorf("second review = %v, want 409", err)
	}
}

// Not parallel: it counts the WARN lines written to the process-wide slog
// default, which parallel tests would also write to.
func TestRefineEndpointsWithoutManagerAre503(t *testing.T) {
	logs := captureLogs(t)
	_, c := newTestServer(t)
	ctx := context.Background()
	if _, err := c.CreateProject(ctx, model.CreateProjectInput{Prefix: "NM", Name: "None"}); err != nil {
		t.Fatal(err)
	}
	task, err := c.CreateTask(ctx, "NM", model.CreateTaskInput{Title: "t"})
	if err != nil {
		t.Fatal(err)
	}
	_, startErr := c.StartRefinement(ctx, task.DisplayID)
	_, applyErr := c.ApplyRefinement(ctx, task.DisplayID, "x")
	_, dismissErr := c.DismissRefinement(ctx, task.DisplayID, "x")
	_, reviewErr := c.ReviewRefinement(ctx, task.DisplayID, "x")
	_, stopErr := c.StopRefinement(ctx, task.DisplayID, "x")
	_, statusErr := c.RefineStatus(ctx)
	_, getSettingsErr := c.Settings(ctx)
	_, updateSettingsErr := c.UpdateSettings(ctx, model.UpdateSettingsInput{RefineModel: new("opus")})
	for name, err := range map[string]error{"start": startErr, "apply": applyErr, "dismiss": dismissErr, "review": reviewErr, "stop": stopErr, "status": statusErr,
		"get settings": getSettingsErr, "update settings": updateSettingsErr} {
		if got := apiStatus(t, err); got != http.StatusServiceUnavailable {
			t.Errorf("%s: status = %d (%v), want 503", name, got, err)
		}
		if !strings.Contains(err.Error(), "refine is not configured") {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	// 503 means refine is unavailable, not that the server is broken.
	// The request is logged after the response is written, so wait for all eight.
	deadline := time.Now().Add(2 * time.Second)
	for strings.Count(logs.String(), "level=WARN") < 8 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if got := logs.String(); strings.Count(got, "level=WARN") != 8 || strings.Contains(got, "level=ERROR") {
		t.Errorf("want eight WARN lines and no ERROR for 503:\n%s", got)
	}
}

func TestStartRefinementRepoMissingIs422(t *testing.T) {
	t.Parallel()
	c := newRefineServer(t, newGateRunner(), "/usr/bin/claude", "")
	// The project API only accepts an existing directory, so remove it afterwards.
	repo := filepath.Join(t.TempDir(), "gone")
	if err := os.Mkdir(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	id := seedTask(t, c, repo)
	if err := os.Remove(repo); err != nil {
		t.Fatal(err)
	}
	_, err := c.StartRefinement(context.Background(), id)
	if got := apiStatus(t, err); got != http.StatusUnprocessableEntity {
		t.Errorf("status = %d (%v), want 422", got, err)
	}
}

func TestStopRefinementOverHTTP(t *testing.T) {
	t.Parallel()
	g := newGateRunner()
	c := newRefineServer(t, g, "/usr/bin/claude", "")
	ctx := context.Background()
	id := seedTask(t, c, "")
	r, err := c.StartRefinement(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	waitStarted(t, g)

	got, err := c.StopRefinement(ctx, id, r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != model.RefinementFailed || got.ErrorKind == nil || *got.ErrorKind != model.RefineErrorCancelled {
		t.Errorf("stop returned %+v", got)
	}
	d, err := c.GetTask(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if d.RefineFailed {
		t.Error("a stopped run is marked as failed")
	}
	if _, err := c.StopRefinement(ctx, id, r.ID); apiStatus(t, err) != http.StatusConflict {
		t.Errorf("second stop = %v, want 409", err)
	}
	if _, err := c.StopRefinement(ctx, id, "nope"); apiStatus(t, err) != http.StatusNotFound {
		t.Errorf("stop of unknown refinement = %v, want 404", err)
	}
	// The task is free for a new run.
	if _, err := c.StartRefinement(ctx, id); err != nil {
		t.Errorf("start after stop: %v", err)
	}
	waitStarted(t, g)
}

func TestRefineStatusTakesAProject(t *testing.T) {
	t.Parallel()
	url, s := refineServerURL(t, newGateRunner(), "", "claude not found")
	c := client.New(url, "tester", "").WithHTTPClient(testHTTPClient(t))
	ctx := context.Background()
	seedTask(t, c, "")
	if _, err := s.AddRunner(ctx, "studio"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetProjectRunners(ctx, "owner", "RF", []model.ProjectRunnerInput{{Runner: "studio", RepoPath: "/x"}}); err != nil {
		t.Fatal(err)
	}
	get := func(query string) (int, model.RefineStatus) {
		t.Helper()
		resp, err := testHTTPClient(t).Get(url + "/api/v1/refine/status" + query)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		var out model.RefineStatus
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return resp.StatusCode, out
	}
	if code, st := get("?project=RF"); code != http.StatusOK || !st.Available || !st.RunnerList {
		t.Errorf("project: %d %+v", code, st)
	}
	if code, st := get(""); code != http.StatusOK || st.Available {
		t.Errorf("server: %d %+v", code, st)
	}
	if code, _ := get("?project=NONE"); code != http.StatusNotFound {
		t.Errorf("unknown project: %d", code)
	}
}
