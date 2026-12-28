package refine

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/store"
)

// call is one Run invocation seen by fakeRunner. The test answers it through
// reply, or leaves it blocked until the context is cancelled.
type call struct {
	in      Input
	workDir string
	ctx     context.Context
	reply   chan result
}

type result struct {
	out Output
	err error
}

type fakeRunner struct {
	calls chan *call
	// checkErr is what CheckModel returns.
	checkErr error
	mu       sync.Mutex
	checked  []string
	// checks receives the input of every CheckBlanks call.
	checks chan CheckInput
	// checkOut and checkBlanksErr are what CheckBlanks returns. With
	// checkBlock set it waits for ctx instead and fails. Guard with mu when
	// setting them after the manager started.
	checkOut       map[int]string
	checkBlanksErr error
	checkBlock     bool
}

func newFakeRunner() *fakeRunner {
	return &fakeRunner{calls: make(chan *call, 16), checks: make(chan CheckInput, 16)}
}

func (f *fakeRunner) CheckBlanks(ctx context.Context, in CheckInput) (map[int]string, error) {
	f.mu.Lock()
	block, out, err := f.checkBlock, f.checkOut, f.checkBlanksErr
	f.mu.Unlock()
	if block {
		<-ctx.Done()
		return nil, &Error{Kind: model.RefineErrorOther, Reason: "cancelled"}
	}
	f.checks <- in
	return out, err
}

func (f *fakeRunner) Run(ctx context.Context, in Input, workDir string) (Output, error) {
	c := &call{in: in, workDir: workDir, ctx: ctx, reply: make(chan result, 1)}
	f.calls <- c
	select {
	case r := <-c.reply:
		return r.out, r.err
	case <-ctx.Done():
		return Output{}, &Error{Kind: model.RefineErrorOther, Reason: "cancelled"}
	}
}

func (f *fakeRunner) CheckModel(_ context.Context, model string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.checked = append(f.checked, model)
	return f.checkErr
}

func (f *fakeRunner) checkedModels() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.checked...)
}

func (f *fakeRunner) next(t *testing.T) *call {
	t.Helper()
	select {
	case c := <-f.calls:
		return c
	case <-time.After(5 * time.Second):
		t.Fatal("runner was not called")
		return nil
	}
}

func ptr[T any](v T) *T { return &v }

// templateDB is a migrated, closed database file built once per test binary.
// Applying every migration costs seconds under -race, and doing it for each of
// the ~75 tests that open a store pushed the package past go test's default
// 10 minute limit when it ran alongside other packages.
var (
	templateOnce sync.Once
	templateDir  string
	templatePath string
	templateErr  error
)

func TestMain(m *testing.M) {
	code := m.Run()
	if templateDir != "" {
		_ = os.RemoveAll(templateDir)
	}
	os.Exit(code)
}

func migratedTemplate() (string, error) {
	templateOnce.Do(func() {
		templateDir, templateErr = os.MkdirTemp("", "milepost-refine-template-")
		if templateErr != nil {
			return
		}
		templatePath = filepath.Join(templateDir, "fuda.db")
		s, err := store.Open(context.Background(), templatePath)
		if err != nil {
			templateErr = err
			return
		}
		// Close checkpoints the WAL, so the main file alone is a full copy.
		templateErr = s.Close()
	})
	return templatePath, templateErr
}

func newStore(t *testing.T) *store.Store {
	t.Helper()
	src, err := migratedTemplate()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(t.TempDir(), "fuda.db")
	if err := os.WriteFile(dst, data, 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := store.Open(t.Context(), dst)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func newProject(t *testing.T, s *store.Store, prefix string, in model.CreateProjectInput) {
	t.Helper()
	in.Prefix, in.Name = prefix, prefix+" project"
	if _, err := s.CreateProject(t.Context(), "tester", in); err != nil {
		t.Fatal(err)
	}
}

func newTask(t *testing.T, s *store.Store, prefix string) model.DisplayID {
	t.Helper()
	task, err := s.CreateTask(t.Context(), "tester", prefix, model.CreateTaskInput{Title: "rough idea", Body: ptr("body")})
	if err != nil {
		t.Fatal(err)
	}
	id, err := model.ParseDisplayID(task.DisplayID)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func newTestManager(t *testing.T, s *store.Store, r Runner, cfg Config) *Manager {
	t.Helper()
	if cfg.ClaudePath == "" {
		cfg.ClaudePath = "/usr/bin/claude"
	}
	m := NewManager(s, r, cfg, "")
	// Most tests use a plain directory as repo_path. They read it in place;
	// the snapshot tests below put the real snapshotter back.
	m.snapshot = func(_ context.Context, repo string) Snapshot { return Snapshot{Dir: repo} }
	t.Cleanup(m.Close)
	return m
}

// waitFor polls until cond holds. Finishing a run happens after the fake
// returns, so there is no channel to wait on.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func refinementState(t *testing.T, s *store.Store, id model.DisplayID) model.RefinementState {
	t.Helper()
	d, err := s.GetTask(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Refinements) == 0 {
		t.Fatalf("%s has no refinement", id)
	}
	return d.Refinements[0].State
}

func waitState(t *testing.T, s *store.Store, id model.DisplayID, want model.RefinementState) {
	t.Helper()
	waitFor(t, "state "+string(want), func() bool { return refinementState(t, s, id) == want })
}

func lastComment(t *testing.T, s *store.Store, id model.DisplayID) *model.Comment {
	t.Helper()
	d, err := s.GetTask(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Comments) == 0 {
		return nil
	}
	return &d.Comments[len(d.Comments)-1]
}

func TestManagerSuccessFlow(t *testing.T) {
	s := newStore(t)
	newProject(t, s, "MGR", model.CreateProjectInput{})
	id := newTask(t, s, "MGR")
	f := newFakeRunner()
	m := newTestManager(t, s, f, Config{MaxConcurrent: 1})

	r, err := m.Start(t.Context(), "owner", id)
	if err != nil {
		t.Fatal(err)
	}
	if r.State != model.RefinementRunning {
		t.Errorf("state = %s, want running", r.State)
	}
	c := f.next(t)
	if c.in.RefinementID != r.ID || c.in.Title != "rough idea" {
		t.Errorf("input = %+v", c.in)
	}
	c.reply <- result{out: Output{Title: "Clear title", Body: "Clear body"}}

	waitState(t, s, id, model.RefinementSucceeded)
	cm := lastComment(t, s, id)
	if cm == nil || cm.Actor != model.RefineActor ||
		cm.Body != "Refine proposal\n\n**Title:** Clear title\n\nClear body" {
		t.Errorf("comment = %+v", cm)
	}
}

func TestManagerFailureFlow(t *testing.T) {
	s := newStore(t)
	newProject(t, s, "MGR", model.CreateProjectInput{})
	id := newTask(t, s, "MGR")
	f := newFakeRunner()
	m := newTestManager(t, s, f, Config{MaxConcurrent: 1})

	if _, err := m.Start(t.Context(), "owner", id); err != nil {
		t.Fatal(err)
	}
	f.next(t).reply <- result{err: &Error{Kind: model.RefineErrorUsageLimit, Reason: "Claude usage limit reached."}}

	waitState(t, s, id, model.RefinementFailed)
	cm := lastComment(t, s, id)
	if cm == nil || !strings.HasPrefix(cm.Body, "Refine failed: Claude usage limit reached.") {
		t.Errorf("comment = %+v", cm)
	}
}

func TestManagerTimeoutCommentCarriesElapsedAndRunLog(t *testing.T) {
	s := newStore(t)
	newProject(t, s, "MGR", model.CreateProjectInput{})
	id := newTask(t, s, "MGR")
	f := newFakeRunner()
	logDir := t.TempDir()
	m := newTestManager(t, s, f, Config{MaxConcurrent: 1, LogDir: logDir})

	r, err := m.Start(t.Context(), "owner", id)
	if err != nil {
		t.Fatal(err)
	}
	c := f.next(t)
	// The runner writes the log through the context, as the real one does.
	logPath := RunLogPath(logDir, r.ID)
	if err := os.WriteFile(logPath, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	c.reply <- result{err: &Error{Kind: model.RefineErrorTimeout, Reason: "Took longer than 5m.", Detail: "stdout (end):\nreading files"}}

	waitState(t, s, id, model.RefinementFailed)
	cm := lastComment(t, s, id)
	if cm == nil || !strings.HasPrefix(cm.Body, "Refine failed: Took longer than 5m.\n") {
		t.Fatalf("comment = %+v", cm)
	}
	for _, want := range []string{"Elapsed: ", "Run log: " + logPath, "reading files"} {
		if !strings.Contains(cm.Body, want) {
			t.Errorf("comment lacks %q: %s", want, cm.Body)
		}
	}
}

func TestManagerPlainErrorIsOther(t *testing.T) {
	s := newStore(t)
	newProject(t, s, "MGR", model.CreateProjectInput{})
	id := newTask(t, s, "MGR")
	f := newFakeRunner()
	m := newTestManager(t, s, f, Config{MaxConcurrent: 1})

	if _, err := m.Start(t.Context(), "owner", id); err != nil {
		t.Fatal(err)
	}
	f.next(t).reply <- result{err: errors.New("boom")}

	waitState(t, s, id, model.RefinementFailed)
	d, err := s.GetTask(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	r := d.Refinements[0]
	if r.ErrorKind == nil || *r.ErrorKind != model.RefineErrorOther || r.ErrorDetail == nil || *r.ErrorDetail != "boom" {
		t.Errorf("refinement = %+v", r)
	}
	if cm := lastComment(t, s, id); cm == nil || !strings.HasPrefix(cm.Body, "Refine failed: Refine failed.") {
		t.Errorf("comment = %+v", cm)
	}
}

func TestManagerLongDetailIsBounded(t *testing.T) {
	s := newStore(t)
	newProject(t, s, "MGR", model.CreateProjectInput{})
	id := newTask(t, s, "MGR")
	f := newFakeRunner()
	m := newTestManager(t, s, f, Config{MaxConcurrent: 1})

	if _, err := m.Start(t.Context(), "owner", id); err != nil {
		t.Fatal(err)
	}
	f.next(t).reply <- result{err: &Error{Kind: model.RefineErrorAPI, Reason: "API error.", Detail: strings.Repeat("あ", 2000)}}

	waitState(t, s, id, model.RefinementFailed)
	d, err := s.GetTask(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if got := len(*d.Refinements[0].ErrorDetail); got > maxDetailBytes || got < maxDetailBytes-3 {
		t.Errorf("stored detail = %d bytes, want about %d", got, maxDetailBytes)
	}
}

func TestManagerConcurrencyLimit(t *testing.T) {
	s := newStore(t)
	newProject(t, s, "MGR", model.CreateProjectInput{})
	ids := []model.DisplayID{newTask(t, s, "MGR"), newTask(t, s, "MGR"), newTask(t, s, "MGR")}
	f := newFakeRunner()
	m := newTestManager(t, s, f, Config{MaxConcurrent: 2})

	for _, id := range ids {
		if _, err := m.Start(t.Context(), "owner", id); err != nil {
			t.Fatal(err)
		}
	}
	first, second := f.next(t), f.next(t)

	queued := func() (notQueued, q int) {
		st, err := m.Status(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range st.Running {
			if r.Queued {
				q++
			} else {
				notQueued++
			}
		}
		return
	}
	if n, q := queued(); n != 2 || q != 1 {
		t.Fatalf("running = %d not queued, %d queued; want 2 and 1", n, q)
	}
	select {
	case <-f.calls:
		t.Fatal("third run started past the limit")
	default:
	}

	first.reply <- result{out: Output{Title: "t", Body: "b"}}
	third := f.next(t)
	second.reply <- result{out: Output{Title: "t", Body: "b"}}
	third.reply <- result{out: Output{Title: "t", Body: "b"}}
	waitFor(t, "empty status", func() bool {
		st, _ := m.Status(t.Context())
		return len(st.Running) == 0
	})
}

func TestManagerUsesTempDirWithoutRepo(t *testing.T) {
	s := newStore(t)
	newProject(t, s, "MGR", model.CreateProjectInput{})
	id := newTask(t, s, "MGR")
	f := newFakeRunner()
	m := newTestManager(t, s, f, Config{MaxConcurrent: 1})

	if _, err := m.Start(t.Context(), "owner", id); err != nil {
		t.Fatal(err)
	}
	c := f.next(t)
	if !strings.HasPrefix(filepath.Base(c.workDir), "milepost-refine-") {
		t.Errorf("workDir = %s", c.workDir)
	}
	if fi, err := os.Stat(c.workDir); err != nil || !fi.IsDir() {
		t.Errorf("workDir not usable during the run: %v", err)
	}
	c.reply <- result{out: Output{Title: "t", Body: "b"}}
	waitState(t, s, id, model.RefinementSucceeded)
	waitFor(t, "temp dir removal", func() bool { _, err := os.Stat(c.workDir); return os.IsNotExist(err) })
}

func TestManagerUsesRepoPath(t *testing.T) {
	s := newStore(t)
	repo := t.TempDir()
	newProject(t, s, "MGR", model.CreateProjectInput{RepoPath: ptr(repo)})
	id := newTask(t, s, "MGR")
	f := newFakeRunner()
	m := newTestManager(t, s, f, Config{MaxConcurrent: 1})

	if _, err := m.Start(t.Context(), "owner", id); err != nil {
		t.Fatal(err)
	}
	c := f.next(t)
	if c.workDir != repo || c.in.RepoPath != repo {
		t.Errorf("workDir = %s, in.RepoPath = %s, want %s", c.workDir, c.in.RepoPath, repo)
	}
	c.reply <- result{out: Output{Title: "t", Body: "b"}}
	waitState(t, s, id, model.RefinementSucceeded)
	if _, err := os.Stat(repo); err != nil {
		t.Errorf("repo was removed: %v", err)
	}
}

func TestManagerDefaultLanguage(t *testing.T) {
	s := newStore(t)
	newProject(t, s, "DEF", model.CreateProjectInput{})
	newProject(t, s, "ENG", model.CreateProjectInput{RefineLanguage: ptr("English")})
	f := newFakeRunner()
	m := newTestManager(t, s, f, Config{MaxConcurrent: 1, Language: "Japanese"})

	for prefix, want := range map[string]string{"DEF": "Japanese", "ENG": "English"} {
		if _, err := m.Start(t.Context(), "owner", newTask(t, s, prefix)); err != nil {
			t.Fatal(err)
		}
		c := f.next(t)
		if c.in.Language != want {
			t.Errorf("%s: language = %q, want %q", prefix, c.in.Language, want)
		}
		c.reply <- result{out: Output{Title: "t", Body: "b"}}
		waitFor(t, "run to finish", func() bool {
			st, _ := m.Status(t.Context())
			return len(st.Running) == 0
		})
	}
}

func TestManagerUnavailable(t *testing.T) {
	s := newStore(t)
	newProject(t, s, "MGR", model.CreateProjectInput{})
	id := newTask(t, s, "MGR")
	m := NewManager(s, newFakeRunner(), Config{MaxConcurrent: 1, Language: "Japanese"}, "claude was not found")
	t.Cleanup(m.Close)

	_, err := m.Start(t.Context(), "owner", id)
	if !errors.Is(err, ErrUnavailable) || !strings.Contains(err.Error(), "claude was not found") {
		t.Fatalf("err = %v, want ErrUnavailable with the reason", err)
	}
	d, err := s.GetTask(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Refinements) != 0 {
		t.Errorf("refinements = %d, want 0", len(d.Refinements))
	}
	st, err := m.Status(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if st.Available || st.Reason != "claude was not found" || st.DefaultLanguage != "Japanese" || st.Running == nil || len(st.Running) != 0 {
		t.Errorf("status = %+v", st)
	}
}

func TestManagerRepoMissingAtStart(t *testing.T) {
	s := newStore(t)
	repo := t.TempDir()
	newProject(t, s, "MGR", model.CreateProjectInput{RepoPath: ptr(repo)})
	id := newTask(t, s, "MGR")
	if err := os.Remove(repo); err != nil {
		t.Fatal(err)
	}
	m := newTestManager(t, s, newFakeRunner(), Config{MaxConcurrent: 1})

	_, err := m.Start(t.Context(), "owner", id)
	if !errors.Is(err, store.ErrInvalid) || !strings.Contains(err.Error(), repo) {
		t.Fatalf("err = %v, want ErrInvalid naming %s", err, repo)
	}
	d, err := s.GetTask(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Refinements) != 0 {
		t.Errorf("refinements = %d, want 0", len(d.Refinements))
	}
}

func TestManagerRepoMissingAtRun(t *testing.T) {
	s := newStore(t)
	repo := t.TempDir()
	newProject(t, s, "BLK", model.CreateProjectInput{})
	newProject(t, s, "MGR", model.CreateProjectInput{RepoPath: ptr(repo)})
	blocker, id := newTask(t, s, "BLK"), newTask(t, s, "MGR")
	f := newFakeRunner()
	m := newTestManager(t, s, f, Config{MaxConcurrent: 1})

	if _, err := m.Start(t.Context(), "owner", blocker); err != nil {
		t.Fatal(err)
	}
	held := f.next(t)
	if _, err := m.Start(t.Context(), "owner", id); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(repo); err != nil {
		t.Fatal(err)
	}
	held.reply <- result{out: Output{Title: "t", Body: "b"}}

	waitState(t, s, id, model.RefinementFailed)
	d, err := s.GetTask(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if k := d.Refinements[0].ErrorKind; k == nil || *k != model.RefineErrorRepoMissing {
		t.Errorf("error kind = %v, want repo_missing", k)
	}
	select {
	case <-f.calls:
		t.Error("runner was called for a missing repo")
	default:
	}
	if cm := lastComment(t, s, id); cm == nil || !strings.HasPrefix(cm.Body, "Refine failed: Repository path "+repo+" does not exist.") {
		t.Errorf("comment = %+v", cm)
	}
}

func TestManagerTaskDeletedMidRun(t *testing.T) {
	s := newStore(t)
	newProject(t, s, "MGR", model.CreateProjectInput{})
	id := newTask(t, s, "MGR")
	f := newFakeRunner()
	m := newTestManager(t, s, f, Config{MaxConcurrent: 1})

	if _, err := m.Start(t.Context(), "owner", id); err != nil {
		t.Fatal(err)
	}
	c := f.next(t)
	if err := s.DeleteTask(t.Context(), "owner", id); err != nil {
		t.Fatal(err)
	}
	c.reply <- result{out: Output{Title: "t", Body: "b"}}
	m.Close() // waits for the goroutine, so the finish attempt has happened

	if _, err := s.GetTask(t.Context(), id); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("GetTask err = %v, want ErrNotFound", err)
	}
	st, err := m.Status(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Running) != 0 {
		t.Errorf("running = %+v, want none", st.Running)
	}
}

func TestManagerRecoverMarksInterrupted(t *testing.T) {
	s := newStore(t)
	newProject(t, s, "MGR", model.CreateProjectInput{})
	id := newTask(t, s, "MGR")
	if _, _, err := s.StartRefinement(t.Context(), "owner", id); err != nil {
		t.Fatal(err)
	}
	m := newTestManager(t, s, newFakeRunner(), Config{MaxConcurrent: 1})

	if err := m.Recover(t.Context()); err != nil {
		t.Fatal(err)
	}
	d, err := s.GetTask(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	r := d.Refinements[0]
	if r.State != model.RefinementFailed || r.ErrorKind == nil || *r.ErrorKind != model.RefineErrorInterrupted {
		t.Errorf("refinement = %+v", r)
	}
	if cm := lastComment(t, s, id); cm == nil || cm.Body != "Refine failed: The server restarted while refining." {
		t.Errorf("comment = %+v", cm)
	}
}

func TestManagerCloseCancelsRuns(t *testing.T) {
	s := newStore(t)
	newProject(t, s, "MGR", model.CreateProjectInput{})
	id := newTask(t, s, "MGR")
	f := newFakeRunner()
	m := newTestManager(t, s, f, Config{MaxConcurrent: 1})

	if _, err := m.Start(t.Context(), "owner", id); err != nil {
		t.Fatal(err)
	}
	c := f.next(t)
	done := make(chan struct{})
	go func() { m.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Close did not return")
	}
	if c.ctx.Err() == nil {
		t.Error("run context was not cancelled")
	}
	if got := refinementState(t, s, id); got != model.RefinementFailed {
		t.Errorf("state = %s, want failed so the row does not stay running", got)
	}
	assertInterrupted(t, s, id)
}

func assertInterrupted(t *testing.T, s *store.Store, id model.DisplayID) {
	t.Helper()
	d, err := s.GetTask(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if k := d.Refinements[0].ErrorKind; k == nil || *k != model.RefineErrorInterrupted {
		t.Errorf("error kind = %v, want interrupted", k)
	}
	if cm := lastComment(t, s, id); cm == nil || cm.Body != "Refine failed: The server stopped while refining." {
		t.Errorf("comment = %+v", cm)
	}
}

func TestManagerCloseWhileQueued(t *testing.T) {
	s := newStore(t)
	newProject(t, s, "MGR", model.CreateProjectInput{})
	running, queued := newTask(t, s, "MGR"), newTask(t, s, "MGR")
	f := newFakeRunner()
	m := newTestManager(t, s, f, Config{MaxConcurrent: 1})

	if _, err := m.Start(t.Context(), "owner", running); err != nil {
		t.Fatal(err)
	}
	f.next(t)
	if _, err := m.Start(t.Context(), "owner", queued); err != nil {
		t.Fatal(err)
	}
	m.Close()

	assertInterrupted(t, s, queued)
	select {
	case <-f.calls:
		t.Error("queued run reached the runner")
	default:
	}
}

func TestManagerLongReasonIsBounded(t *testing.T) {
	s := newStore(t)
	newProject(t, s, "MGR", model.CreateProjectInput{})
	id := newTask(t, s, "MGR")
	f := newFakeRunner()
	m := newTestManager(t, s, f, Config{MaxConcurrent: 1})

	if _, err := m.Start(t.Context(), "owner", id); err != nil {
		t.Fatal(err)
	}
	f.next(t).reply <- result{err: &Error{Kind: model.RefineErrorAPI, Reason: strings.Repeat("あ", 2000)}}

	waitState(t, s, id, model.RefinementFailed)
	cm := lastComment(t, s, id)
	reason := strings.TrimPrefix(cm.Body, "Refine failed: ")
	if len(reason) > maxReasonBytes || len(reason) < maxReasonBytes-3 || !utf8.ValidString(reason) {
		t.Errorf("reason is %d bytes (valid=%v)", len(reason), utf8.ValidString(reason))
	}
}

func TestManagerFailsRunWhenStoreWriteFails(t *testing.T) {
	boom := errors.New("disk on fire")
	cases := []struct {
		name string
		hook func(m *Manager)
	}{
		{"mark started", func(m *Manager) {
			m.markStarted = func(context.Context, string) error { return boom }
		}},
		{"succeed", func(m *Manager) {
			m.succeed = func(context.Context, string, string, string, string, *model.Objection, string) error { return boom }
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := newStore(t)
			newProject(t, s, "MGR", model.CreateProjectInput{})
			id := newTask(t, s, "MGR")
			f := newFakeRunner()
			m := newTestManager(t, s, f, Config{MaxConcurrent: 1})
			c.hook(m)

			if _, err := m.Start(t.Context(), "owner", id); err != nil {
				t.Fatal(err)
			}
			if c.name == "succeed" {
				f.next(t).reply <- result{out: Output{Title: "t", Body: "b"}}
			}
			waitState(t, s, id, model.RefinementFailed)
			d, err := s.GetTask(t.Context(), id)
			if err != nil {
				t.Fatal(err)
			}
			r := d.Refinements[0]
			if r.ErrorKind == nil || *r.ErrorKind != model.RefineErrorOther || r.ErrorDetail == nil || *r.ErrorDetail != boom.Error() {
				t.Errorf("refinement = %+v", r)
			}
		})
	}
}

func TestManagerStartAfterCloseIsUnavailable(t *testing.T) {
	s := newStore(t)
	newProject(t, s, "MGR", model.CreateProjectInput{})
	id := newTask(t, s, "MGR")
	m := newTestManager(t, s, newFakeRunner(), Config{MaxConcurrent: 1})
	m.Close()

	if _, err := m.Start(t.Context(), "owner", id); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("err = %v, want ErrUnavailable", err)
	}
	d, err := s.GetTask(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Refinements) != 0 {
		t.Errorf("Start after Close created %d refinements", len(d.Refinements))
	}
}

func finishRun(t *testing.T, m *Manager, c *call) {
	t.Helper()
	c.reply <- result{out: Output{Title: "t", Body: "b"}}
	waitFor(t, "run to finish", func() bool {
		st, _ := m.Status(t.Context())
		return len(st.Running) == 0
	})
}

func TestManagerPassesStoredModel(t *testing.T) {
	s := newStore(t)
	newProject(t, s, "MDL", model.CreateProjectInput{})
	f := newFakeRunner()
	m := newTestManager(t, s, f, Config{MaxConcurrent: 1, Model: "sonnet"})
	if err := s.SetRefineModel(t.Context(), "owner", "opus"); err != nil {
		t.Fatal(err)
	}

	run := func(want string) {
		t.Helper()
		if _, err := m.Start(t.Context(), "owner", newTask(t, s, "MDL")); err != nil {
			t.Fatal(err)
		}
		c := f.next(t)
		if c.in.Model != want {
			t.Errorf("model = %q, want %q", c.in.Model, want)
		}
		finishRun(t, m, c)
	}
	run("opus")
	if err := s.SetRefineModel(t.Context(), "owner", ""); err != nil {
		t.Fatal(err)
	}
	run("sonnet")

	f2 := newFakeRunner()
	m2 := newTestManager(t, s, f2, Config{MaxConcurrent: 1})
	if _, err := m2.Start(t.Context(), "owner", newTask(t, s, "MDL")); err != nil {
		t.Fatal(err)
	}
	c := f2.next(t)
	if c.in.Model != "" {
		t.Errorf("model = %q, want empty", c.in.Model)
	}
	finishRun(t, m2, c)
}

func TestManagerModelResolvedPerRun(t *testing.T) {
	s := newStore(t)
	newProject(t, s, "MDL", model.CreateProjectInput{})
	f := newFakeRunner()
	m := newTestManager(t, s, f, Config{MaxConcurrent: 1, Model: "sonnet"})

	if _, err := m.Start(t.Context(), "owner", newTask(t, s, "MDL")); err != nil {
		t.Fatal(err)
	}
	a := f.next(t)
	if _, err := m.Start(t.Context(), "owner", newTask(t, s, "MDL")); err != nil {
		t.Fatal(err)
	}
	if err := s.SetRefineModel(t.Context(), "owner", "opus"); err != nil {
		t.Fatal(err)
	}
	a.reply <- result{out: Output{Title: "t", Body: "b"}}
	b := f.next(t)
	if a.in.Model != "sonnet" || b.in.Model != "opus" {
		t.Errorf("models = %q, %q; want sonnet, opus", a.in.Model, b.in.Model)
	}
	finishRun(t, m, b)
}

func TestManagerUpdateSettingsProbes(t *testing.T) {
	s := newStore(t)
	f := newFakeRunner()
	m := newTestManager(t, s, f, Config{Model: "sonnet"})

	got, err := m.UpdateSettings(t.Context(), "owner", model.UpdateSettingsInput{RefineModel: new(" opus ")})
	if err != nil {
		t.Fatal(err)
	}
	if c := f.checkedModels(); len(c) != 1 || c[0] != "opus" {
		t.Errorf("probed = %q, want [opus]", c)
	}
	if got.RefineModel == nil || *got.RefineModel != "opus" || got.RefineModelDefault == nil || *got.RefineModelDefault != "sonnet" {
		t.Errorf("settings = %+v", got)
	}
	again, err := m.Settings(t.Context())
	if err != nil || again.RefineModel == nil || *again.RefineModel != "opus" {
		t.Errorf("Settings = %+v, %v", again, err)
	}
}

func TestManagerUpdateSettingsProbeFails(t *testing.T) {
	for _, kind := range []model.RefineErrorKind{model.RefineErrorAPI, model.RefineErrorAuth, model.RefineErrorUsageLimit} {
		t.Run(string(kind), func(t *testing.T) {
			s := newStore(t)
			f := newFakeRunner()
			m := newTestManager(t, s, f, Config{})
			if err := s.SetRefineModel(t.Context(), "owner", "haiku"); err != nil {
				t.Fatal(err)
			}
			f.checkErr = &Error{Kind: kind, Reason: "R"}

			_, err := m.UpdateSettings(t.Context(), "owner", model.UpdateSettingsInput{RefineModel: new("opus")})
			if !errors.Is(err, store.ErrInvalid) || !strings.Contains(err.Error(), "R") {
				t.Fatalf("err = %v", err)
			}
			got, err := s.RefineModel(t.Context())
			if err != nil || got != "haiku" {
				t.Errorf("stored = %q, %v, want haiku", got, err)
			}
		})
	}
}

func TestManagerUpdateSettingsInvalid(t *testing.T) {
	s := newStore(t)
	f := newFakeRunner()
	m := newTestManager(t, s, f, Config{})
	_, err := m.UpdateSettings(t.Context(), "owner", model.UpdateSettingsInput{RefineModel: new("-x")})
	if !errors.Is(err, store.ErrInvalid) {
		t.Fatalf("err = %v", err)
	}
	if c := f.checkedModels(); len(c) != 0 {
		t.Errorf("probed %q", c)
	}
}

func TestManagerUpdateSettingsUnavailable(t *testing.T) {
	s := newStore(t)
	f := newFakeRunner()
	m := NewManager(s, f, Config{}, "claude was not found")
	t.Cleanup(m.Close)
	if err := s.SetRefineModel(t.Context(), "owner", "haiku"); err != nil {
		t.Fatal(err)
	}

	if _, err := m.UpdateSettings(t.Context(), "owner", model.UpdateSettingsInput{RefineModel: new("opus")}); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("err = %v, want ErrUnavailable", err)
	}
	got, err := m.UpdateSettings(t.Context(), "owner", model.UpdateSettingsInput{RefineModel: new("")})
	if err != nil {
		t.Fatal(err)
	}
	if got.RefineModel != nil {
		t.Errorf("RefineModel = %q, want nil", *got.RefineModel)
	}
	if c := f.checkedModels(); len(c) != 0 {
		t.Errorf("probed %q", c)
	}
}

func TestManagerStatusReportsModel(t *testing.T) {
	s := newStore(t)
	m := newTestManager(t, s, newFakeRunner(), Config{Model: "sonnet"})
	m2 := newTestManager(t, s, newFakeRunner(), Config{})

	status := func(m *Manager) *string {
		t.Helper()
		st, err := m.Status(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return st.Model
	}
	if got := status(m2); got != nil {
		t.Errorf("neither set: %q, want nil", *got)
	}
	if got := status(m); got == nil || *got != "sonnet" {
		t.Errorf("config only: %v", got)
	}
	if err := s.SetRefineModel(t.Context(), "owner", "opus"); err != nil {
		t.Fatal(err)
	}
	if got := status(m); got == nil || *got != "opus" {
		t.Errorf("stored: %v", got)
	}
}

// objectionRun runs one refine whose runner returns an objection and returns
// the stored refinement and the proposal comment.
func objectionRun(t *testing.T, in model.CreateProjectInput) (model.Refinement, *model.Comment) {
	t.Helper()
	s := newStore(t)
	newProject(t, s, "MGR", in)
	id := newTask(t, s, "MGR")
	f := newFakeRunner()
	m := newTestManager(t, s, f, Config{MaxConcurrent: 1})
	if _, err := m.Start(t.Context(), "owner", id); err != nil {
		t.Fatal(err)
	}
	f.next(t).reply <- result{out: Output{Title: "t", Body: "b",
		Objection: &model.Objection{Kind: model.ObjectionResolved, Reason: "r"}}}
	waitState(t, s, id, model.RefinementSucceeded)
	d, err := s.GetTask(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return d.Refinements[0], lastComment(t, s, id)
}

func TestManagerStoresObjection(t *testing.T) {
	r, cm := objectionRun(t, model.CreateProjectInput{RepoPath: ptr(t.TempDir())})
	if r.ObjectionKind == nil || *r.ObjectionKind != model.ObjectionResolved || r.ObjectionReason == nil || *r.ObjectionReason != "r" {
		t.Errorf("objection = %v %v", r.ObjectionKind, r.ObjectionReason)
	}
	if want := "Refine proposal\n\n**Objection (already resolved):** r\n\n**Title:** t\n\nb"; cm == nil || cm.Body != want {
		t.Errorf("comment = %+v, want body %q", cm, want)
	}
}

func TestManagerDropsObjectionWithoutRepo(t *testing.T) {
	r, cm := objectionRun(t, model.CreateProjectInput{})
	if r.ObjectionKind != nil || r.ObjectionReason != nil {
		t.Errorf("objection = %v %v, want none", r.ObjectionKind, r.ObjectionReason)
	}
	if want := "Refine proposal\n\n**Title:** t\n\nb"; cm == nil || cm.Body != want {
		t.Errorf("comment = %+v, want body %q", cm, want)
	}
}

func TestUpdateSettingsWatchOnly(t *testing.T) {
	s := newStore(t)
	f := newFakeRunner()
	m := newTestManager(t, s, f, Config{})
	if err := s.SetRefineModel(t.Context(), "owner", "sonnet"); err != nil {
		t.Fatal(err)
	}

	got, err := m.UpdateSettings(t.Context(), "owner", model.UpdateSettingsInput{PRWatchMinutes: new(10)})
	if err != nil {
		t.Fatal(err)
	}
	if got.RefineModel == nil || *got.RefineModel != "sonnet" || got.PRWatchMinutes != 10 {
		t.Errorf("settings = %+v", got)
	}
	if c := f.checkedModels(); len(c) != 0 {
		t.Errorf("probed %q", c)
	}
}

func TestUpdateSettingsRefineOnlyKeepsWatch(t *testing.T) {
	s := newStore(t)
	m := newTestManager(t, s, newFakeRunner(), Config{})
	if err := s.SetPRWatchMinutes(t.Context(), "owner", 10); err != nil {
		t.Fatal(err)
	}
	if err := s.SetRefineModel(t.Context(), "owner", "sonnet"); err != nil {
		t.Fatal(err)
	}

	got, err := m.UpdateSettings(t.Context(), "owner", model.UpdateSettingsInput{RefineModel: new("")})
	if err != nil {
		t.Fatal(err)
	}
	if got.RefineModel != nil || got.PRWatchMinutes != 10 {
		t.Errorf("settings = %+v", got)
	}
}

func TestUpdateSettingsWatchOutOfRange(t *testing.T) {
	s := newStore(t)
	m := newTestManager(t, s, newFakeRunner(), Config{})
	_, err := m.UpdateSettings(t.Context(), "owner", model.UpdateSettingsInput{PRWatchMinutes: new(241)})
	if !errors.Is(err, store.ErrInvalid) {
		t.Fatalf("err = %v, want ErrInvalid", err)
	}
}

func TestSettingsDefaultWatch(t *testing.T) {
	m := newTestManager(t, newStore(t), newFakeRunner(), Config{})
	got, err := m.Settings(t.Context())
	if err != nil || got.PRWatchMinutes != 30 {
		t.Errorf("settings = %+v, %v; want watch 30", got, err)
	}
}

func TestSettingsAgentDefaults(t *testing.T) {
	s := newStore(t)
	m := newTestManager(t, s, newFakeRunner(), Config{AgentDefaults: model.AgentDefaults{Model: "sonnet", Mode: "plan"}})
	if err := s.SetAgentDefaults(t.Context(), "owner", model.AgentDefaultsPatch{Effort: new("high")}); err != nil {
		t.Fatal(err)
	}
	got, err := m.Settings(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if got.AgentModel != nil || got.AgentModelDefault == nil || *got.AgentModelDefault != "sonnet" ||
		got.AgentEffort == nil || *got.AgentEffort != "high" || got.AgentEffortDefault != nil ||
		got.AgentMode != nil || got.AgentModeDefault == nil || *got.AgentModeDefault != "plan" {
		t.Errorf("settings = %+v", got)
	}
}

func TestUpdateSettingsAgentModelProbedOnlyWhenChanged(t *testing.T) {
	s := newStore(t)
	f := newFakeRunner()
	m := newTestManager(t, s, f, Config{})

	got, err := m.UpdateSettings(t.Context(), "owner", model.UpdateSettingsInput{AgentModel: new("opus"), AgentEffort: new("max"), AgentMode: new("manual")})
	if err != nil {
		t.Fatal(err)
	}
	if c := f.checkedModels(); len(c) != 1 || c[0] != "opus" {
		t.Errorf("probed = %q, want [opus]", c)
	}
	if got.AgentModel == nil || *got.AgentModel != "opus" || got.AgentEffort == nil || *got.AgentEffort != "max" ||
		got.AgentMode == nil || *got.AgentMode != "manual" {
		t.Errorf("settings = %+v", got)
	}
	// The dialog's form sends all three; the unchanged model costs no probe.
	if _, err := m.UpdateSettings(t.Context(), "owner", model.UpdateSettingsInput{AgentModel: new("opus"), AgentEffort: new("")}); err != nil {
		t.Fatal(err)
	}
	if c := f.checkedModels(); len(c) != 1 {
		t.Errorf("probed = %q, want one probe", c)
	}
	if d, _ := s.AgentDefaults(t.Context()); d != (model.AgentDefaults{Model: "opus", Mode: "manual"}) {
		t.Errorf("stored = %+v", d)
	}
}

func TestUpdateSettingsAgentInvalidWritesNothing(t *testing.T) {
	s := newStore(t)
	f := newFakeRunner()
	m := newTestManager(t, s, f, Config{})
	_, err := m.UpdateSettings(t.Context(), "owner", model.UpdateSettingsInput{RefineModel: new("opus"), AgentEffort: new("huge")})
	if !errors.Is(err, store.ErrInvalid) {
		t.Fatalf("err = %v, want ErrInvalid", err)
	}
	if c := f.checkedModels(); len(c) != 0 {
		t.Errorf("probed %q", c)
	}
	if got, _ := s.RefineModel(t.Context()); got != "" {
		t.Errorf("refine model = %q, want nothing stored", got)
	}
}

func TestUpdateSettingsAgentModelProbeFailsWritesNothing(t *testing.T) {
	s := newStore(t)
	f := newFakeRunner()
	m := newTestManager(t, s, f, Config{})
	f.checkErr = &Error{Kind: model.RefineErrorAPI, Reason: "R"}
	_, err := m.UpdateSettings(t.Context(), "owner", model.UpdateSettingsInput{AgentModel: new("fable"), AgentMode: new("plan")})
	if !errors.Is(err, store.ErrInvalid) || !strings.Contains(err.Error(), "R") {
		t.Fatalf("err = %v", err)
	}
	if d, _ := s.AgentDefaults(t.Context()); d != (model.AgentDefaults{}) {
		t.Errorf("stored = %+v, want nothing", d)
	}
}

func TestUpdateSettingsAgentModelUnavailable(t *testing.T) {
	s := newStore(t)
	m := NewManager(s, newFakeRunner(), Config{}, "claude was not found")
	t.Cleanup(m.Close)
	if _, err := m.UpdateSettings(t.Context(), "owner", model.UpdateSettingsInput{AgentModel: new("opus")}); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("err = %v, want ErrUnavailable", err)
	}
	// Effort and mode need no claude.
	if _, err := m.UpdateSettings(t.Context(), "owner", model.UpdateSettingsInput{AgentEffort: new("low")}); err != nil {
		t.Fatal(err)
	}
}

const blankBody = "a **[要確認: どちらにするか]** b"

// checkRun starts one refine whose runner answers with body, and returns the
// manager, the store and the task so the test can wait for the outcome.
func checkRun(t *testing.T, cfg Config, f *fakeRunner, body string) (*Manager, *store.Store, model.DisplayID) {
	t.Helper()
	s := newStore(t)
	newProject(t, s, "MGR", model.CreateProjectInput{RefineLanguage: ptr("Japanese")})
	id := newTask(t, s, "MGR")
	cfg.MaxConcurrent = 1
	m := newTestManager(t, s, f, cfg)
	if _, err := m.Start(t.Context(), "owner", id); err != nil {
		t.Fatal(err)
	}
	f.next(t).reply <- result{out: Output{Title: "t", Body: body}}
	return m, s, id
}

func storedRefinement(t *testing.T, s *store.Store, id model.DisplayID) model.Refinement {
	t.Helper()
	d, err := s.GetTask(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return d.Refinements[0]
}

func TestRunChecksBlanks(t *testing.T) {
	f := newFakeRunner()
	f.checkOut = map[int]string{1: "保存先は SQLite と JSON のどちらにするか"}
	_, s, id := checkRun(t, Config{}, f, blankBody)
	waitState(t, s, id, model.RefinementSucceeded)
	select {
	case in := <-f.checks:
		if !reflect.DeepEqual(in.Labels, []string{"どちらにするか"}) || in.Model != "haiku" ||
			in.Language != "Japanese" || in.Title != "t" || in.Body != blankBody {
			t.Errorf("check input = %+v", in)
		}
	default:
		t.Fatal("CheckBlanks was not called")
	}
	want := "a **[要確認: 保存先は SQLite と JSON のどちらにするか]** b"
	if r := storedRefinement(t, s, id); r.ProposedBody == nil || *r.ProposedBody != want {
		t.Errorf("proposed body = %v, want %q", r.ProposedBody, want)
	}
	if cm := lastComment(t, s, id); cm == nil || !strings.Contains(cm.Body, want) {
		t.Errorf("comment = %+v", cm)
	}
}

func TestRunSkipsCheckWithoutBlanks(t *testing.T) {
	f := newFakeRunner()
	_, s, id := checkRun(t, Config{}, f, "plain body")
	waitState(t, s, id, model.RefinementSucceeded)
	if len(f.checks) != 0 {
		t.Error("CheckBlanks was called")
	}
	if r := storedRefinement(t, s, id); r.ProposedBody == nil || *r.ProposedBody != "plain body" {
		t.Errorf("proposed body = %v", r.ProposedBody)
	}
}

func TestRunCheckFailureKeepsProposal(t *testing.T) {
	f := newFakeRunner()
	f.checkBlanksErr = &Error{Kind: model.RefineErrorOther, Reason: "nope"}
	_, s, id := checkRun(t, Config{}, f, blankBody)
	waitState(t, s, id, model.RefinementSucceeded)
	if r := storedRefinement(t, s, id); r.ProposedBody == nil || *r.ProposedBody != blankBody {
		t.Errorf("proposed body = %v", r.ProposedBody)
	}
	if cm := lastComment(t, s, id); cm == nil || strings.Contains(cm.Body, "Refine failed") {
		t.Errorf("comment = %+v", cm)
	}
}

func TestRunCheckCancelledKeepsProposal(t *testing.T) {
	f := newFakeRunner()
	f.checkBlock = true
	m, s, id := checkRun(t, Config{}, f, blankBody)
	time.Sleep(50 * time.Millisecond)
	m.Close()
	if st := refinementState(t, s, id); st != model.RefinementSucceeded {
		t.Fatalf("state = %s, want succeeded", st)
	}
	if r := storedRefinement(t, s, id); r.ProposedBody == nil || *r.ProposedBody != blankBody {
		t.Errorf("proposed body = %v", r.ProposedBody)
	}
}

func TestRunCheckModelPrecedence(t *testing.T) {
	f := newFakeRunner()
	m, s, id := checkRun(t, Config{CheckModel: "sonnet"}, f, blankBody)
	waitState(t, s, id, model.RefinementSucceeded)
	if in := <-f.checks; in.Model != "sonnet" {
		t.Errorf("model = %q, want sonnet", in.Model)
	}
	if err := s.SetRefineCheckModel(t.Context(), "owner", "opus"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Start(t.Context(), "owner", id); err != nil {
		t.Fatal(err)
	}
	f.next(t).reply <- result{out: Output{Title: "t", Body: blankBody}}
	select {
	case in := <-f.checks:
		if in.Model != "opus" {
			t.Errorf("model = %q, want opus", in.Model)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("CheckBlanks was not called")
	}
}

func TestRunChecksBlanksWithObjection(t *testing.T) {
	s := newStore(t)
	newProject(t, s, "MGR", model.CreateProjectInput{RepoPath: ptr(t.TempDir())})
	id := newTask(t, s, "MGR")
	f := newFakeRunner()
	m := newTestManager(t, s, f, Config{MaxConcurrent: 1})
	if _, err := m.Start(t.Context(), "owner", id); err != nil {
		t.Fatal(err)
	}
	f.next(t).reply <- result{out: Output{Title: "t", Body: blankBody,
		Objection: &model.Objection{Kind: model.ObjectionResolved, Reason: "r"}}}
	waitState(t, s, id, model.RefinementSucceeded)
	if len(f.checks) != 1 {
		t.Errorf("CheckBlanks calls = %d, want 1", len(f.checks))
	}
}

func TestSettingsCheckModel(t *testing.T) {
	m := newTestManager(t, newStore(t), newFakeRunner(), Config{})
	got, err := m.Settings(t.Context())
	if err != nil || got.RefineCheckModel != nil || got.RefineCheckModelDefault != "haiku" {
		t.Errorf("settings = %+v, %v; want default haiku", got, err)
	}

	s := newStore(t)
	m = newTestManager(t, s, newFakeRunner(), Config{CheckModel: "sonnet"})
	if err := s.SetRefineCheckModel(t.Context(), "owner", "opus"); err != nil {
		t.Fatal(err)
	}
	got, err = m.Settings(t.Context())
	if err != nil || got.RefineCheckModel == nil || *got.RefineCheckModel != "opus" || got.RefineCheckModelDefault != "sonnet" {
		t.Errorf("settings = %+v, %v; want stored opus, default sonnet", got, err)
	}
}

func TestSettingsCheckModelCodexHasNoBuiltinDefault(t *testing.T) {
	s := newStore(t)
	m := newTestManager(t, s, newFakeRunner(), Config{Backend: model.RefineBackendCodex})
	got, err := m.Settings(t.Context())
	if err != nil || got.RefineCodexCheckModelDefault != nil || got.RefineCheckModelDefault != model.DefaultCheckModel {
		t.Errorf("settings = %+v, %v; want no codex default so codex picks its own, and haiku for claude", got, err)
	}
	if mdl, err := m.checkModel(t.Context(), model.RefineBackendCodex); err != nil || mdl != "" {
		t.Errorf("checkModel = %q, %v; want empty", mdl, err)
	}
	if mdl, err := m.checkModel(t.Context(), model.RefineBackendClaude); err != nil || mdl != model.DefaultCheckModel {
		t.Errorf("claude checkModel = %q, %v; want the built-in default", mdl, err)
	}
	m = newTestManager(t, s, newFakeRunner(), Config{Backend: model.RefineBackendCodex, CodexCheckModel: "gpt-5.5"})
	if mdl, err := m.checkModel(t.Context(), model.RefineBackendCodex); err != nil || mdl != "gpt-5.5" {
		t.Errorf("checkModel = %q, %v; want the configured model", mdl, err)
	}
}

func TestUpdateSettingsCheckModelProbes(t *testing.T) {
	s := newStore(t)
	f := newFakeRunner()
	m := newTestManager(t, s, f, Config{})

	got, err := m.UpdateSettings(t.Context(), "owner", model.UpdateSettingsInput{RefineCheckModel: new("sonnet")})
	if err != nil {
		t.Fatal(err)
	}
	if c := f.checkedModels(); len(c) != 1 || c[0] != "sonnet" {
		t.Errorf("probed = %q, want [sonnet]", c)
	}
	if got.RefineCheckModel == nil || *got.RefineCheckModel != "sonnet" {
		t.Errorf("settings = %+v", got)
	}

	f.checkErr = &Error{Kind: model.RefineErrorAPI, Reason: "R"}
	_, err = m.UpdateSettings(t.Context(), "owner", model.UpdateSettingsInput{RefineCheckModel: new("opus"), PRWatchMinutes: new(10)})
	if !errors.Is(err, store.ErrInvalid) || !strings.Contains(err.Error(), "R") {
		t.Fatalf("err = %v", err)
	}
	if v, _ := s.RefineCheckModel(t.Context()); v != "sonnet" {
		t.Errorf("stored = %q, want sonnet unchanged", v)
	}
	if w, _ := s.PRWatchMinutes(t.Context()); w == 10 {
		t.Error("watch minutes written by a refused request")
	}

	n := len(f.checkedModels())
	got, err = m.UpdateSettings(t.Context(), "owner", model.UpdateSettingsInput{RefineCheckModel: new("")})
	if err != nil {
		t.Fatal(err)
	}
	if got.RefineCheckModel != nil || len(f.checkedModels()) != n {
		t.Errorf("clear: settings = %+v, probes %d -> %d", got, n, len(f.checkedModels()))
	}
}

func TestAutoStartDelayPrecedence(t *testing.T) {
	s := newStore(t)
	m := newTestManager(t, s, newFakeRunner(), Config{})
	if d, err := m.AutoStartDelay(t.Context()); err != nil || d != 5*time.Minute {
		t.Fatalf("default = %v, %v; want 5m", d, err)
	}
	m = newTestManager(t, s, newFakeRunner(), Config{AutoStartDelay: 20 * time.Minute})
	if d, err := m.AutoStartDelay(t.Context()); err != nil || d != 20*time.Minute {
		t.Fatalf("config = %v, %v; want 20m", d, err)
	}
	if err := s.SetRefineAutoStartDelay(t.Context(), "owner", 7*time.Minute); err != nil {
		t.Fatal(err)
	}
	if d, err := m.AutoStartDelay(t.Context()); err != nil || d != 7*time.Minute {
		t.Fatalf("stored = %v, %v; want 7m", d, err)
	}
}

func TestSettingsAutoStartDelay(t *testing.T) {
	s := newStore(t)
	m := newTestManager(t, s, newFakeRunner(), Config{})
	got, err := m.Settings(t.Context())
	if err != nil || got.RefineAutoStartDelay != nil || got.RefineAutoStartDelayDefault != "5m" {
		t.Fatalf("settings = %+v, %v; want unset, default 5m", got, err)
	}
	got, err = m.UpdateSettings(t.Context(), "owner", model.UpdateSettingsInput{RefineAutoStartDelay: new("15m")})
	if err != nil || got.RefineAutoStartDelay == nil || *got.RefineAutoStartDelay != "15m" {
		t.Fatalf("after set = %+v, %v", got, err)
	}
	got, err = m.UpdateSettings(t.Context(), "owner", model.UpdateSettingsInput{RefineAutoStartDelay: new("")})
	if err != nil || got.RefineAutoStartDelay != nil {
		t.Fatalf("after clear = %+v, %v", got, err)
	}
}

func TestUpdateSettingsRejectsShortAutoStartDelay(t *testing.T) {
	s := newStore(t)
	m := newTestManager(t, s, newFakeRunner(), Config{})
	for _, v := range []string{"30s", "soon", "-5m"} {
		_, err := m.UpdateSettings(t.Context(), "owner", model.UpdateSettingsInput{RefineAutoStartDelay: new(v), PRWatchMinutes: new(10)})
		if !errors.Is(err, store.ErrInvalid) {
			t.Fatalf("%s: err = %v, want ErrInvalid", v, err)
		}
	}
	// A refused request changes nothing.
	if w, _ := s.PRWatchMinutes(t.Context()); w == 10 {
		t.Fatal("pr_watch_minutes was written by a refused request")
	}
}

func TestAutoStartLimitPrecedence(t *testing.T) {
	s := newStore(t)
	m := newTestManager(t, s, newFakeRunner(), Config{})
	if n, err := m.AutoStartLimit(t.Context()); err != nil || n != 1 {
		t.Fatalf("default = %v, %v; want 1", n, err)
	}
	m = newTestManager(t, s, newFakeRunner(), Config{AutoStartLimit: 3})
	if n, err := m.AutoStartLimit(t.Context()); err != nil || n != 3 {
		t.Fatalf("config = %v, %v; want 3", n, err)
	}
	if err := s.SetRefineAutoStartLimit(t.Context(), "owner", 6); err != nil {
		t.Fatal(err)
	}
	if n, err := m.AutoStartLimit(t.Context()); err != nil || n != 6 {
		t.Fatalf("stored = %v, %v; want 6", n, err)
	}
}

func TestSettingsAutoStartLimit(t *testing.T) {
	m := newTestManager(t, newStore(t), newFakeRunner(), Config{})
	got, err := m.Settings(t.Context())
	if err != nil || got.RefineAutoStartLimit != nil || got.RefineAutoStartLimitDefault != 1 {
		t.Fatalf("settings = %+v, %v; want unset, default 1", got, err)
	}
	got, err = m.UpdateSettings(t.Context(), "owner", model.UpdateSettingsInput{RefineAutoStartLimit: new(4)})
	if err != nil || got.RefineAutoStartLimit == nil || *got.RefineAutoStartLimit != 4 {
		t.Fatalf("after set = %+v, %v", got, err)
	}
	got, err = m.UpdateSettings(t.Context(), "owner", model.UpdateSettingsInput{RefineAutoStartLimit: new(0)})
	if err != nil || got.RefineAutoStartLimit != nil {
		t.Fatalf("after clear = %+v, %v", got, err)
	}
}

func TestUpdateSettingsRejectsOutOfRangeAutoStartLimit(t *testing.T) {
	s := newStore(t)
	m := newTestManager(t, s, newFakeRunner(), Config{})
	for _, v := range []int{-1, 21} {
		_, err := m.UpdateSettings(t.Context(), "owner", model.UpdateSettingsInput{RefineAutoStartLimit: new(v), PRWatchMinutes: new(10)})
		if !errors.Is(err, store.ErrInvalid) {
			t.Fatalf("%d: err = %v, want ErrInvalid", v, err)
		}
	}
	if w, _ := s.PRWatchMinutes(t.Context()); w == 10 {
		t.Fatal("pr_watch_minutes was written by a refused request")
	}
}

// gitProject makes a clone whose origin is ahead and a project that uses it.
func gitProject(t *testing.T) (*store.Store, model.DisplayID, string) {
	t.Helper()
	clone, latest := remoteSetup(t)
	s := newStore(t)
	newProject(t, s, "MGR", model.CreateProjectInput{RepoPath: ptr(clone)})
	return s, newTask(t, s, "MGR"), latest
}

func TestManagerReadsSnapshotOfOrigin(t *testing.T) {
	s, id, latest := gitProject(t)
	f := newFakeRunner()
	m := newTestManager(t, s, f, Config{MaxConcurrent: 1})
	m.snapshot = (&snapshotter{}).Take

	if _, err := m.Start(t.Context(), "owner", id); err != nil {
		t.Fatal(err)
	}
	c := f.next(t)
	if c.workDir == c.in.RepoPath {
		t.Fatalf("workDir is the main checkout")
	}
	if _, err := os.Stat(filepath.Join(c.workDir, "docs/new.md")); err != nil {
		t.Errorf("origin file missing in workDir: %v", err)
	}
	c.reply <- result{out: Output{Title: "t", Body: "b",
		Objection: &model.Objection{Kind: model.ObjectionGone, Reason: "No such file."}}}
	waitState(t, s, id, model.RefinementSucceeded)
	waitFor(t, "snapshot removal", func() bool { _, err := os.Stat(c.workDir); return os.IsNotExist(err) })

	d, err := s.GetTask(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	want := "No such file. Checked against origin/main at " + latest[:7] + "."
	if got := *d.Refinements[0].ObjectionReason; got != want {
		t.Errorf("reason = %q, want %q", got, want)
	}
	if body := lastComment(t, s, id).Body; strings.Contains(body, "> Note:") ||
		!strings.Contains(body, "**Objection (target gone):** "+want) {
		t.Errorf("comment = %q", body)
	}
}

func TestManagerWarnsWhenFetchFails(t *testing.T) {
	s, id, _ := gitProject(t)
	var repo string
	if err := s.DB().QueryRow(`SELECT repo_path FROM projects WHERE prefix = 'MGR'`).Scan(&repo); err != nil {
		t.Fatal(err)
	}
	git(t, repo, "remote", "set-url", "origin", filepath.Join(t.TempDir(), "gone.git"))
	f := newFakeRunner()
	m := newTestManager(t, s, f, Config{MaxConcurrent: 1})
	m.snapshot = (&snapshotter{}).Take

	if _, err := m.Start(t.Context(), "owner", id); err != nil {
		t.Fatal(err)
	}
	f.next(t).reply <- result{out: Output{Title: "t", Body: "b"}}
	waitState(t, s, id, model.RefinementSucceeded)
	if body := lastComment(t, s, id).Body; !strings.HasSuffix(body, "\n\n> Note: Could not fetch origin, so the local HEAD was read instead of the latest remote default branch.") {
		t.Errorf("comment = %q", body)
	}
}

func imageID(c byte) string { return strings.Repeat(string(c), 64) + ".png" }

// imageTask is a task with one image on the description and one on each of two
// comments.
func imageTask(t *testing.T, s *store.Store) model.DisplayID {
	t.Helper()
	newProject(t, s, "IMG", model.CreateProjectInput{})
	task, err := s.CreateTask(t.Context(), "tester", "IMG", model.CreateTaskInput{Title: "see the shot", Body: ptr("b")})
	if err != nil {
		t.Fatal(err)
	}
	id, err := model.ParseDisplayID(task.DisplayID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateTask(t.Context(), "tester", id, model.UpdateTaskInput{ImageIDs: &[]string{imageID('a')}}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []byte{'b', 'c'} {
		if _, err := s.AddComment(t.Context(), "tester", id, model.CreateCommentInput{Body: "c", ImageIDs: []string{imageID(c)}}); err != nil {
			t.Fatal(err)
		}
	}
	return id
}

func fakeLoader(missing ...string) ImageLoader {
	return func(taskID, id string) ([]byte, string, error) {
		if taskID == "" {
			return nil, "", errors.New("no task id")
		}
		if slices.Contains(missing, id) {
			return nil, "", errors.New("not found")
		}
		return []byte(id), "image/png", nil
	}
}

func runImageTask(t *testing.T, cfg Config, l ImageLoader) (*call, *store.Store, model.DisplayID, *fakeRunner) {
	t.Helper()
	s := newStore(t)
	id := imageTask(t, s)
	f := newFakeRunner()
	cfg.MaxConcurrent = 1
	m := newTestManager(t, s, f, cfg)
	m.SetImageLoader(l)
	if _, err := m.Start(t.Context(), "owner", id); err != nil {
		t.Fatal(err)
	}
	return f.next(t), s, id, f
}

func TestManagerAttachesTaskImages(t *testing.T) {
	c, s, id, _ := runImageTask(t, Config{}, fakeLoader())
	if len(c.in.Attached) != 3 || c.in.Attached[imageID('a')].MediaType != "image/png" {
		t.Errorf("Attached = %v", c.in.Attached)
	}
	c.reply <- result{out: Output{Title: "t", Body: "b"}}
	waitState(t, s, id, model.RefinementSucceeded)
	if body := lastComment(t, s, id).Body; strings.Contains(body, "> Note:") {
		t.Errorf("a clean run has a note: %s", body)
	}
}

func TestManagerGoesOnTextOnlyWhenAnImageCannotBeRead(t *testing.T) {
	c, s, id, _ := runImageTask(t, Config{}, fakeLoader(imageID('b')))
	if _, ok := c.in.Attached[imageID('b')]; ok || len(c.in.Attached) != 2 {
		t.Errorf("Attached = %v", c.in.Attached)
	}
	c.reply <- result{out: Output{Title: "t", Body: "b"}}
	waitState(t, s, id, model.RefinementSucceeded)
	if body := lastComment(t, s, id).Body; !strings.Contains(body, "> Note: Some attached images were not shown to the AI (1 could not be read)") {
		t.Errorf("comment = %s", body)
	}
}

func TestManagerKeepsAnImageWarningNextToTheRepositoryNote(t *testing.T) {
	// The Note the manager adds for the repository and the image warning both show.
	c, s, id, _ := runImageTask(t, Config{}, fakeLoader(imageID('b')))
	c.reply <- result{out: Output{Title: "t", Body: "b", Note: "earlier note."}}
	waitState(t, s, id, model.RefinementSucceeded)
	if body := lastComment(t, s, id).Body; !strings.Contains(body, "> Note: earlier note. Some attached images") {
		t.Errorf("comment = %s", body)
	}
}

func TestManagerLimitsImagesPerRun(t *testing.T) {
	var loaded int
	l := func(taskID, id string) ([]byte, string, error) {
		loaded++
		return make([]byte, maxRunImageBytes/2), "image/png", nil
	}
	c, s, id, _ := runImageTask(t, Config{}, l)
	// The description's image and the newest comment's fit in 16 MB, the third does not.
	if len(c.in.Attached) != 2 || loaded != 3 {
		t.Errorf("Attached = %d images after %d loads", len(c.in.Attached), loaded)
	}
	if _, ok := c.in.Attached[imageID('b')]; ok {
		t.Errorf("the oldest comment's image was kept over a newer one")
	}
	c.reply <- result{out: Output{Title: "t", Body: "b"}}
	waitState(t, s, id, model.RefinementSucceeded)
	if body := lastComment(t, s, id).Body; !strings.Contains(body, "1 were over the limit") {
		t.Errorf("comment = %s", body)
	}
}

func TestManagerSkipsImagesForCodexAndWithoutLoader(t *testing.T) {
	for name, tc := range map[string]struct {
		cfg Config
		l   ImageLoader
	}{
		"codex":     {Config{Backend: model.RefineBackendCodex}, fakeLoader()},
		"no loader": {Config{}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			c, s, id, _ := runImageTask(t, tc.cfg, tc.l)
			if len(c.in.Attached) != 0 {
				t.Errorf("Attached = %v", c.in.Attached)
			}
			c.reply <- result{out: Output{Title: "t", Body: "b"}}
			waitState(t, s, id, model.RefinementSucceeded)
			if body := lastComment(t, s, id).Body; strings.Contains(body, "> Note:") {
				t.Errorf("comment = %s", body)
			}
		})
	}
}

type difficultyRunner struct {
	*fakeRunner
	difficulty string
	err        error
}

func (r *difficultyRunner) ClassifyDifficulty(_ context.Context, _ Input, _ string) (string, error) {
	return r.difficulty, r.err
}

func TestSelectDifficultyModel(t *testing.T) {
	s := newStore(t)
	r := &difficultyRunner{fakeRunner: newFakeRunner(), difficulty: "simple"}
	m := newTestManager(t, s, r.fakeRunner, Config{})
	for _, tc := range []struct {
		difficulty, light, wantModel, wantResult string
		err                                      error
	}{
		{"simple", "haiku", "haiku", "simple", nil},
		{"design", "haiku", "opus", "design", nil},
		{"", "haiku", "opus", "failed", errors.New("unavailable")},
		{"simple", "", "opus", "disabled", nil},
	} {
		r.difficulty, r.err = tc.difficulty, tc.err
		if err := s.SetRefineLightModel(t.Context(), "owner", "claude", tc.light); err != nil {
			t.Fatal(err)
		}
		got, result := m.selectDifficultyModel(t.Context(), model.RefineContext{Model: "opus"}, r, "claude")
		if got != tc.wantModel || result != tc.wantResult {
			t.Errorf("%+v: got %q %q", tc, got, result)
		}
	}
}

func TestManagerRecordsDifficultyAndSelectedModel(t *testing.T) {
	s := newStore(t)
	newProject(t, s, "MGR", model.CreateProjectInput{})
	id := newTask(t, s, "MGR")
	runner := &difficultyRunner{fakeRunner: newFakeRunner(), difficulty: "simple"}
	dir := t.TempDir()
	m := newTestManager(t, s, runner, Config{MaxConcurrent: 1, Model: "opus", LogDir: dir})
	run, err := m.Start(t.Context(), "owner", id)
	if err != nil {
		t.Fatal(err)
	}
	call := runner.next(t)
	if call.in.Model != "haiku" {
		t.Fatalf("model = %q", call.in.Model)
	}
	call.reply <- result{out: Output{Title: "Title", Body: "Body"}}
	waitState(t, s, id, model.RefinementSucceeded)
	comment := lastComment(t, s, id)
	if comment == nil || !strings.Contains(comment.Body, "simple") || !strings.Contains(comment.Body, "haiku") {
		t.Fatalf("comment = %+v", comment)
	}
	log, err := os.ReadFile(RunLogPath(dir, run.ID))
	if err != nil || !strings.Contains(string(log), "simple") || !strings.Contains(string(log), "haiku") {
		t.Fatalf("log = %s, %v", log, err)
	}
}

func TestLightModelSettings(t *testing.T) {
	s := newStore(t)
	m, _, _ := newBothManager(t, s, Config{})
	got, err := m.Settings(t.Context())
	if err != nil || got.RefineLightModel != nil || got.RefineLightModelDefault != "haiku" || got.RefineCodexLightModelDefault != "" {
		t.Fatalf("defaults: %+v, %v", got, err)
	}
	got, err = m.UpdateSettings(t.Context(), "owner", model.UpdateSettingsInput{RefineLightModel: ptr(""), RefineCodexLightModel: ptr("mini")})
	if err != nil || got.RefineLightModel == nil || *got.RefineLightModel != "" || got.RefineCodexLightModel == nil || *got.RefineCodexLightModel != "mini" {
		t.Fatalf("saved: %+v, %v", got, err)
	}
}

func TestLightModelProbeFailureDoesNotSave(t *testing.T) {
	s := newStore(t)
	m, claude, codex := newBothManager(t, s, Config{})
	codex.checkErr = &Error{Kind: model.RefineErrorAPI, Reason: "unknown model"}
	_, err := m.UpdateSettings(t.Context(), "owner", model.UpdateSettingsInput{RefineLightModel: ptr("haiku"), RefineCodexLightModel: ptr("missing")})
	if err == nil || !strings.Contains(err.Error(), "unknown model") {
		t.Fatalf("error = %v", err)
	}
	if len(claude.checkedModels()) != 1 || len(codex.checkedModels()) != 1 {
		t.Fatalf("probes: %v %v", claude.checkedModels(), codex.checkedModels())
	}
	a, _ := s.RefineLightModel(t.Context(), "claude")
	b, _ := s.RefineLightModel(t.Context(), "codex")
	if a != nil || b != nil {
		t.Fatalf("failed update saved values: %v, %v", a, b)
	}
}

func TestCheckTaskBlanks(t *testing.T) {
	f := newFakeRunner()
	f.checkOut = map[int]string{1: "保存先は SQLite と JSON のどちらにするか"}
	m := newTestManager(t, newStore(t), f, Config{Language: "Japanese"})

	if got := m.CheckTaskBlanks(t.Context(), "", "", "t", "plain"); got != "plain" || len(f.checks) != 0 {
		t.Errorf("no blanks: got %q, checks %d", got, len(f.checks))
	}
	got := m.CheckTaskBlanks(t.Context(), "", "", "t", blankBody)
	if want := "a **[要確認: 保存先は SQLite と JSON のどちらにするか]** b"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if in := <-f.checks; in.Language != "Japanese" || in.Title != "t" {
		t.Errorf("input = %+v", in)
	}

	f.mu.Lock()
	f.checkBlanksErr = &Error{Kind: model.RefineErrorOther, Reason: "nope"}
	f.mu.Unlock()
	if got := m.CheckTaskBlanks(t.Context(), "", "English", "t", blankBody); got != blankBody {
		t.Errorf("on failure got %q, want the body unchanged", got)
	}
}
