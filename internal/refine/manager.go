package refine

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/store"
)

// ErrUnavailable means refine cannot start, for example because no claude
// binary was found. The wrapped message says why.
var ErrUnavailable = errors.New("refine unavailable")

// Config is the refine configuration after defaults and lookup are applied.
type Config struct {
	// ClaudePath is the already resolved path of the CLI of the default backend,
	// claude or codex (the name is historical). Empty means that backend is
	// unavailable. The other backend is added with Manager.AddBackend.
	ClaudePath string
	// Backend is the default backend: model.RefineBackendClaude or
	// RefineBackendCodex, empty for claude. A start that names none uses it.
	Backend       string
	Timeout       time.Duration
	MaxConcurrent int
	// Language is used when a project has no refine language of its own.
	Language string
	// Model is the config or environment value for claude, used when no model
	// is stored.
	Model string
	// CheckModel is the config or environment model of the blank-label check for
	// claude, used when none is stored. Empty falls back to model.DefaultCheckModel.
	CheckModel string
	// CodexModel and CodexCheckModel are the same for codex. Empty leaves the
	// choice to Codex, because a Claude alias means nothing to it.
	CodexModel, CodexCheckModel string
	LightModel, CodexLightModel *string
	// AutoStartDelay is the config or environment wait before automatic
	// refine, used when none is stored. Zero falls back to
	// model.DefaultRefineAutoStartDelay.
	AutoStartDelay time.Duration
	// AutoStartLimit is the config or environment number of runs one tick may
	// start, used when none is stored. Zero falls back to
	// model.DefaultRefineAutoStartLimit.
	AutoStartLimit int
	// AgentDefaults are the config or environment agent defaults, reported
	// next to the stored ones. Settings lives here, so they do too.
	AgentDefaults model.AgentDefaults
	// SortReadTools are the [sort] read_tools entries: the tools the read step
	// of an inbox sort may call with claude. Empty means no read step.
	SortReadTools []string
	// LogDir is where the run log of each refinement is kept. Empty means no
	// run logs.
	LogDir string
	// SortCodexRead lets the read step run with codex, with the owner's whole
	// Codex configuration ([sort] codex_read).
	SortCodexRead bool
	// AgentAutoResume is the config value reported as the default of the
	// agent_auto_resume setting. The server persists the same value in the
	// store at startup, where task reads apply it.
	AgentAutoResume bool
	// Workspace prepares the directories runs read; nil means the server's own
	// machine.
	Workspace Workspace
}

// Limits on the images one run carries. Each image is already bounded by the
// attachment limits (images.MaxBytes, store.MaxPartImages per description or
// comment). These bound the sum, so a task with many commented screenshots
// stays under the API's request size.
const (
	maxRunImages     = 20
	maxRunImageBytes = 16 << 20
)

// ImageLoader reads the bytes and media type of a task's image. taskID is the
// task's internal ID.
type ImageLoader func(taskID, imageID string) (data []byte, mediaType string, err error)

// backend is one refine CLI: its runner, resolved path and, when the path is
// empty, why the CLI cannot run.
type backend struct {
	runner Runner
	path   string
	reason string
	// queued marks a backend whose calls are jobs for the runners, runnerID
	// the runner a new one would go to.
	queued   bool
	runnerID string
}

// limitedOn names the backend of one runner: each machine has its own account.
func limitedOn(runnerID, name string) string {
	if runnerID == "" || runnerID == model.LocalRunnerID {
		return name
	}
	return runnerID + "/" + name
}

// Manager queues refine runs and records their outcome through the store.
type Manager struct {
	st  *store.Store
	cfg Config
	// backends holds claude and codex when both were added. defaultBackend is
	// the one a start without a choice uses.
	backends       map[string]*backend
	defaultBackend string
	// bmu guards backends: SetBackend swaps an entry while runs and status
	// reads are in flight. A run keeps the *backend it picked.
	bmu sync.RWMutex

	// ctx outlives the HTTP request that started a run (the request returns
	// 202 at once) and is cancelled by Close.
	ctx    context.Context
	cancel context.CancelFunc
	// writeCtx survives Close so runs cut short by shutdown can still record how
	// they ended.
	writeCtx context.Context
	sem      chan struct{}
	wg       sync.WaitGroup

	// mu orders Start's wg.Add before Close's wait: without it a Start racing
	// Close could add to a WaitGroup that is already being waited on.
	mu     sync.Mutex
	closed bool
	// runs holds each run in flight by refinement ID, for Stop. Guarded by mu,
	// and filled under the same lock as the row is created, so a Stop that
	// sees a running row also finds its entry.
	runs map[string]*runHandle

	// images loads the task images a run shows to claude. Nil means none.
	images ImageLoader

	// limited holds the backends (limitedOn) an automatic run found at their usage limit,
	// with the time they are tried again. It is memory only: after a restart
	// the first run finds out again, at the cost of one failed call.
	lmu     sync.Mutex
	limited map[string]time.Time
	now     func() time.Time

	// analysisNotifier hears of automatic analyses that found suggestions.
	analysisNotifier func(model.AnalysisFinished)

	// Store writes that end a run, replaceable so tests can force failures.
	// snapshot takes the tree a run reads (refine origin design 2.1).
	snapshot    func(ctx context.Context, repo string) Snapshot
	markStarted func(ctx context.Context, rid string) error
	succeed     func(ctx context.Context, rid, title, body string, label string, obj *model.Objection, comment string) error
}

// runHandle lets Stop cancel one run and wait until it recorded how it ended.
type runHandle struct {
	cancel context.CancelFunc
	done   chan struct{}
}

// NewManager returns a manager. unavailableReason is shown by Status and in
// ErrUnavailable when cfg.ClaudePath is empty.
func NewManager(st *store.Store, r Runner, cfg Config, unavailableReason string) *Manager {
	ctx, cancel := context.WithCancel(context.Background())
	def := cmp.Or(cfg.Backend, model.RefineBackendClaude)
	if cfg.Workspace == nil {
		cfg.Workspace = &localWorkspace{}
	}
	return &Manager{
		st: st, cfg: cfg, defaultBackend: def,
		backends: map[string]*backend{def: {runner: r, path: cfg.ClaudePath, reason: unavailableReason}},
		ctx:      ctx, cancel: cancel, writeCtx: context.WithoutCancel(ctx),
		sem:         make(chan struct{}, max(cfg.MaxConcurrent, 1)),
		limited:     map[string]time.Time{},
		runs:        map[string]*runHandle{},
		now:         time.Now,
		snapshot:    cfg.Workspace.Snapshot,
		markStarted: st.MarkRefinementProcessStarted,
		succeed:     st.SucceedRefinementLabeled,
	}
}

// SetImageLoader makes runs show the images attached to a task's description
// and comments to the runner. Call it before Start.
func (m *Manager) SetImageLoader(l ImageLoader) { m.images = l }

// attachImages loads the images the run can see into rc.Attached and returns a
// warning for the owner when some could not be loaded. A run that cannot show
// an image still goes on, text only: a missing file must not cost the owner
// the proposal. The description's images come first, then the comments' from
// the newest, which is the order of value when the limits cut the rest.
func (m *Manager) attachImages(rc *model.RefineContext, backendName string) string {
	// codex has no image input; the prompt says it cannot see them.
	if m.images == nil || backendName == model.RefineBackendCodex {
		return ""
	}
	ids := slices.Clone(rc.ImageIDs)
	for i := len(rc.Comments) - 1; i >= 0; i-- {
		ids = append(ids, rc.Comments[i].ImageIDs...)
	}
	rc.Attached = map[string]model.RefineImage{}
	var failed, over, size int
	for _, id := range ids {
		if _, ok := rc.Attached[id]; ok {
			continue
		}
		if len(rc.Attached) >= maxRunImages {
			over++
			continue
		}
		data, mt, err := m.images(rc.TaskID, id)
		if err != nil {
			slog.Warn("refine image not loaded", "refinement", rc.RefinementID, "image", id, "err", err)
			failed++
			continue
		}
		if size+len(data) > maxRunImageBytes {
			over++
			continue
		}
		size += len(data)
		rc.Attached[id] = model.RefineImage{MediaType: mt, Data: data}
	}
	var parts []string
	if failed > 0 {
		parts = append(parts, fmt.Sprintf("%d could not be read", failed))
	}
	if over > 0 {
		parts = append(parts, fmt.Sprintf("%d were over the limit of %d images or %d MB per run", over, maxRunImages, maxRunImageBytes>>20))
	}
	if len(parts) == 0 {
		return ""
	}
	return fmt.Sprintf("Some attached images were not shown to the AI (%s), so the proposal was written without seeing them.", strings.Join(parts, ", "))
}

// AddBackend registers the runner of the other backend, with the path it was
// resolved to (empty when the CLI was not found, reason then says why).
func (m *Manager) AddBackend(name string, r Runner, path, reason string) {
	m.SetBackend(name, r, path, reason)
}

// SetBackend replaces the runner and path of a backend, so a CLI found by a
// later detection is used by the next run. Runs already started keep the
// runner they picked.
func (m *Manager) SetBackend(name string, r Runner, path, reason string) {
	m.bmu.Lock()
	defer m.bmu.Unlock()
	m.backends[name] = &backend{runner: r, path: path, reason: reason}
}

func (m *Manager) backend(name string) *backend {
	m.bmu.RLock()
	defer m.bmu.RUnlock()
	return m.backends[name]
}

func (b *backend) unavailableError() error {
	if b.reason == "" {
		return ErrUnavailable
	}
	return fmt.Errorf("%w: %s", ErrUnavailable, b.reason)
}

// pick returns the backend a start uses: name, or the default when it is empty.
// An unknown name is ErrInvalid, a CLI that was not found ErrUnavailable.
func (m *Manager) pick(name string) (*backend, string, error) {
	name = cmp.Or(name, m.defaultBackend)
	if !model.ValidRefineBackend(name) {
		return nil, "", fmt.Errorf("%w: refine backend %q must be %q or %q", store.ErrInvalid, name, model.RefineBackendClaude, model.RefineBackendCodex)
	}
	b := m.backend(name)
	if b == nil {
		return nil, "", fmt.Errorf("%w: refine backend %s is not configured", ErrUnavailable, name)
	}
	if b.path == "" {
		return nil, "", b.unavailableError()
	}
	return b, name, nil
}

// checkRepo reports a repo_path that is set but is not a directory.
func (m *Manager) checkRepo(ctx context.Context, path string) error {
	if path == "" {
		return nil
	}
	return m.cfg.Workspace.CheckRepo(ctx, path)
}

// Start records a running refinement on the default backend and runs it in the
// background.
func (m *Manager) Start(ctx context.Context, actor string, id model.DisplayID) (*model.Refinement, error) {
	return m.StartOn(ctx, actor, id, "")
}

// StartAuto starts a refinement for automatic refine, on the backend the
// project chose, else the default one.
func (m *Manager) StartAuto(ctx context.Context, id model.DisplayID) (*model.Refinement, error) {
	return m.start(ctx, AutoActor, id, "", true)
}

// StartOn is Start on the named backend, which is the default when empty.
func (m *Manager) StartOn(ctx context.Context, actor string, id model.DisplayID, name string) (*model.Refinement, error) {
	return m.start(ctx, actor, id, name, false)
}

func (m *Manager) start(ctx context.Context, actor string, id model.DisplayID, name string, auto bool) (*model.Refinement, error) {
	var b *backend
	var err error
	// rest is what automatic refine falls back to if this run hits the usage limit.
	var rest []string
	var skipped string
	// Looked up before StartRefinement so a bad path leaves no row behind.
	// The task's project, not id.Prefix: an old ID of a moved task names
	// another project.
	p, err := m.st.TaskProject(ctx, id)
	if err != nil {
		return nil, err
	}
	if auto {
		b, name, rest, skipped, err = m.pickAuto(ctx, p.ID, model.RunnerJobAIRefine, p.RefineAutoBackend)
	} else {
		b, name, err = m.pickOn(ctx, p.ID, name, model.RunnerJobAIRefine, false)
	}
	if err != nil {
		return nil, err
	}
	if p.RepoPath != nil && !b.queued {
		if err := m.checkRepo(ctx, *p.RepoPath); err != nil {
			return nil, fmt.Errorf("%w: repo_path %s: %v", store.ErrInvalid, *p.RepoPath, err)
		}
	}
	// Held across StartRefinement so no row is created once Close has begun.
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil, fmt.Errorf("%w: refine is shutting down", ErrUnavailable)
	}
	r, rc, err := m.st.StartRefinementOn(ctx, actor, name, id)
	if err != nil {
		return nil, err
	}
	if skipped != "" {
		m.noteSwitch(*rc, skipped, name, model.RefineErrorUsageLimit)
	}
	if err := m.launch(ctx, p.ID, *rc, b, name, rest, false); err != nil {
		return nil, err
	}
	return r, nil
}

// RetryAuto starts the retry of an automatic run that failed for want of a
// sign-in, on the backend that run used and with no fallback left to switch to.
// ErrConflict means the retry is no longer wanted, for instance because the
// owner pressed Retry first.
func (m *Manager) RetryAuto(ctx context.Context, retry store.SignInRetry) (*model.Refinement, error) {
	p, err := m.st.GetProject(ctx, retry.Task.Prefix)
	if err != nil {
		return nil, err
	}
	b, name, err := m.pickOn(ctx, p.ID, retry.Backend, model.RunnerJobAIRefine, false)
	if err != nil {
		return nil, err
	}
	if p.RepoPath != nil && !b.queued {
		if err := m.checkRepo(ctx, *p.RepoPath); err != nil {
			return nil, fmt.Errorf("%w: repo_path %s: %v", store.ErrInvalid, *p.RepoPath, err)
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil, fmt.Errorf("%w: refine is shutting down", ErrUnavailable)
	}
	r, rc, err := m.st.StartSignInRetry(ctx, retry)
	if err != nil {
		return nil, err
	}
	// An empty rest that is not nil marks the run as automatic.
	if err := m.launch(ctx, p.ID, *rc, b, name, []string{}, true); err != nil {
		return nil, err
	}
	return r, nil
}

// launch runs a refinement whose row was just created. Call it with mu held.
func (m *Manager) launch(ctx context.Context, projectID string, rc model.RefineContext, b *backend, name string, rest []string, retry bool) error {
	task := model.PackRefineContext(rc)
	w, err := m.beginWork(ctx, b, model.RunnerWorkRefinement, rc.RefinementID,
		workState{ProjectID: projectID, Backend: name, Rest: rest, Retry: retry, Context: &task})
	if err != nil {
		m.finishFailed(rc.RefinementID, err)
		return err
	}
	m.wg.Add(1)
	go m.run(m.track(rc.RefinementID), rc, b, name, rest, retry, w)
	return nil
}

// track registers a run for Stop and returns its context. Call it with mu held.
func (m *Manager) track(rid string) context.Context {
	ctx, cancel := context.WithCancel(m.ctx)
	m.runs[rid] = &runHandle{cancel: cancel, done: make(chan struct{})}
	return ctx
}

// untrack ends what track registered, after the run recorded its end.
func (m *Manager) untrack(rid string) {
	m.mu.Lock()
	h := m.runs[rid]
	delete(m.runs, rid)
	m.mu.Unlock()
	if h != nil {
		h.cancel()
		close(h.done)
	}
}

// cutShort is how a run whose context ended is recorded: interrupted when the
// server is stopping (Close), cancelled when the owner stopped this run.
func (m *Manager) cutShort() *Error {
	if m.ctx.Err() != nil {
		return &Error{Kind: model.RefineErrorInterrupted, Reason: "The server stopped while refining."}
	}
	return &Error{Kind: model.RefineErrorCancelled, Reason: stoppedReason}
}

// Stop cancels the running refinement rid of task id, whether its process runs
// or it still waits for a free slot, and waits until the run recorded how it
// ended. It returns the refinement as stored then. ErrNotFound when the
// refinement is not on the task, ErrConflict when it is not running.
func (m *Manager) Stop(ctx context.Context, id model.DisplayID, rid string) (*model.Refinement, error) {
	r, err := m.st.GetRefinement(ctx, id, rid)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	h := m.runs[rid]
	m.mu.Unlock()
	if r.State != model.RefinementRunning || h == nil {
		return nil, fmt.Errorf("%w: refinement %s is not running", store.ErrConflict, rid)
	}
	h.cancel()
	select {
	case <-h.done:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return m.st.GetRefinement(ctx, id, rid)
}

// run executes one refinement. ctx is the run's own context (track), which
// Stop and Close cancel. retry marks the retry of a run that failed for want
// of a sign-in (RetryAuto). w is nil when the CLI runs in this process.
func (m *Manager) run(ctx context.Context, rc model.RefineContext, b *backend, name string, rest []string, retry bool, w *work) {
	defer m.wg.Done()
	// Deferred second so it runs after every other deferred cleanup: Stop
	// returns only when the run is fully over.
	defer m.untrack(rc.RefinementID)
	var snap Snapshot
	if w == nil {
		select {
		case m.sem <- struct{}{}:
			defer func() { <-m.sem }()
		case <-ctx.Done():
			m.fail(rc.RefinementID, m.cutShort())
			return
		}
		var ok bool
		if snap, ok = m.prepare(ctx, rc); !ok {
			return
		}
		defer snap.Close()
	} else {
		// The runner counts its own runs, and takes the snapshot.
		defer w.release()
		w.onRun = func() {
			if err := m.markStarted(m.writeCtx, rc.RefinementID); err != nil {
				slog.Warn("could not mark the refinement started", "refinement_id", rc.RefinementID, "err", err)
			}
		}
	}
	workDir := snap.Dir
	if rc.Language == "" {
		rc.Language = m.cfg.Language
	}

	// Read per run so a change applies to the next run without a restart.
	// Runs already started keep the value they read.
	var out Output
	var imageWarning string
	var difficulty, selectedModel string
	for {
		stored, err := m.refineModel(m.writeCtx, name)
		if err != nil {
			m.finishFailed(rc.RefinementID, err)
			return
		}
		rc.Model = cmp.Or(stored, m.configModel(name))
		if classifier, ok := b.runner.(difficultyClassifier); ok {
			rc.Model, difficulty = m.selectDifficultyModel(ctx, rc, classifier, name)
			selectedModel = rc.Model
			if selectedModel == "" {
				selectedModel = "backend default"
			}
			slog.Info("refine model selected", "refinement_id", rc.RefinementID, "backend", name, "difficulty", difficulty, "model", selectedModel)
			logDifficulty(withRunLog(ctx, RunLogPath(m.cfg.LogDir, rc.RefinementID)), name, difficulty, selectedModel)
		}
		if w != nil && (ctx.Err() != nil || w.isCanceled()) {
			m.cut(rc.RefinementID, w)
			return
		}
		rc.Attached = nil
		imageWarning = m.attachImages(&rc, name)

		logPath := RunLogPath(m.cfg.LogDir, rc.RefinementID)
		began := time.Now()
		out, err = b.runner.Run(withRunLog(ctx, logPath), rc, workDir)
		if err == nil {
			break
		}
		if ctx.Err() != nil {
			// Close or Stop cancelled the run, whatever the runner called it.
			m.cut(rc.RefinementID, w)
			return
		}
		var re *Error
		if !errors.As(err, &re) {
			re = &Error{Kind: model.RefineErrorOther, Reason: "Refine failed.", Detail: err.Error()}
		}
		if next, nextB, left, ok := m.switchOnLimit(rc, w, name, rest, re); ok {
			b, name, rest = nextB, next, left
			continue
		}
		if m.waitForSignIn(rc, rest, retry, re) {
			return
		}
		elapsed := time.Since(began)
		if w != nil {
			elapsed, logPath = w.lastRun()
		}
		re = m.noteRunFailure(rc, name, re, elapsed, logPath)
		m.fail(rc.RefinementID, re)
		return
	}
	warning, checked := snap.Warning, snap.Checked()
	if w != nil {
		warning, checked = w.refined.Warning, w.refined.Checked
		if n := w.refined.Images; n > 0 {
			imageWarning = strings.TrimSpace(fmt.Sprintf("%s The runner could not load %d attached images, so the proposal was written without seeing them.", imageWarning, n))
		}
	}
	hasRepo := w != nil || rc.RepoPath != ""
	if !hasRepo {
		// Without a repository there is no evidence to cite (the prompt does
		// not ask), so an objection here is unfounded.
		out.Objection = nil
	}
	if hasRepo {
		out.Note = warning
		if o := out.Objection; o != nil && checked != "" {
			o.Reason = strings.TrimSpace(o.Reason + " " + checked)
		}
	}
	out.Note = strings.TrimSpace(out.Note + " " + imageWarning)
	out.Body = m.checkBlanks(ctx, rc, out, b, name)
	if (ctx.Err() != nil && m.ctx.Err() == nil) || w.isCanceled() || w.parked() {
		// The owner stopped the run during the blank check: no proposal should
		// appear after Stop. Close still keeps the proposal (checkBlanks).
		m.cut(rc.RefinementID, w)
		return
	}
	if difficulty != "" {
		out.ModelInfo = fmt.Sprintf("Difficulty: %s. Model: %s (%s).", difficulty, selectedModel, name)
	}
	if err := m.succeed(m.writeCtx, rc.RefinementID, out.Title, out.Body, out.Label, out.Objection, ProposalComment(out)); err != nil {
		m.finishFailed(rc.RefinementID, err)
	}
}

// prepare readies the directory a run in this process reads. When it cannot it
// records the failure and returns false.
func (m *Manager) prepare(ctx context.Context, rc model.RefineContext) (snap Snapshot, ok bool) {
	if err := m.checkRepo(ctx, rc.RepoPath); err != nil {
		m.fail(rc.RefinementID, &Error{
			Kind: model.RefineErrorRepoMissing, Reason: "Repository path " + rc.RepoPath + " does not exist.",
			Detail: err.Error(),
		})
		return snap, false
	}
	if err := m.markStarted(m.writeCtx, rc.RefinementID); err != nil {
		m.finishFailed(rc.RefinementID, err)
		return snap, false
	}
	if rc.RepoPath != "" {
		return m.snapshot(ctx, rc.RepoPath), true
	}
	snap, err := m.cfg.Workspace.Empty(ctx)
	if err != nil {
		m.fail(rc.RefinementID, &Error{Kind: model.RefineErrorOther, Reason: "Refine failed.", Detail: err.Error()})
		return snap, false
	}
	return snap, true
}

// cut ends a run that was cut short. Queued work that the server's stop cut
// short stays running, for the next server to go on with.
func (m *Manager) cut(rid string, w *work) {
	if !w.parked() {
		m.fail(rid, m.cutShort())
	}
}

// noteRunFailure logs a failed run and, for a timeout, puts the elapsed time
// and the run log's place in front of the detail. The one-line reason stays as
// the design words it. Nothing else in the failure record says what the run did.
func (m *Manager) noteRunFailure(rc model.RefineContext, backend string, re *Error, elapsed time.Duration, logPath string) *Error {
	_, statErr := os.Stat(logPath)
	hasLog := logPath != "" && statErr == nil
	slog.Warn("refine run failed", "refinement_id", rc.RefinementID, "task", rc.DisplayID, "backend", backend, "model", rc.Model,
		"kind", re.Kind, "reason", truncateUTF8(re.Reason, maxReasonBytes), "elapsed", elapsed.Round(time.Second), "run_log", logPath)
	if re.Kind != model.RefineErrorTimeout {
		return re
	}
	head := "Elapsed: " + elapsed.Round(time.Second).String() + "."
	if hasLog {
		head += "\nRun log: " + logPath
	}
	return &Error{Kind: re.Kind, Reason: re.Reason, Detail: strings.TrimSpace(head + "\n\n" + re.Detail)}
}

// usageLimitCooldown is how long an automatic run avoids a backend whose CLI
// reported the usage limit. The reset time is only free text in the CLI's
// message, so the backend is tried again after this long instead.
const usageLimitCooldown = 30 * time.Minute

// autoChain returns the backends automatic refine may use for a project, in
// priority order: the project's choice (else the server default), then the
// server-wide fallbacks without repeats.
func (m *Manager) autoChain(ctx context.Context, projectBackend string) ([]string, error) {
	fallbacks, err := m.st.RefineAutoFallbacks(ctx)
	if err != nil {
		return nil, err
	}
	chain := []string{cmp.Or(projectBackend, m.defaultBackend)}
	for _, f := range fallbacks {
		if !slices.Contains(chain, f) {
			chain = append(chain, f)
		}
	}
	return chain, nil
}

// pickAuto chooses the backend of an automatic run: the first of the chain that
// is installed and not at its usage limit. When every installed backend is at
// its limit the run goes to the first installed one anyway, so the owner gets
// the usual usage_limit failure comment. rest is what remains after the pick,
// and skipped names the first backend of the chain when the pick is another one
// because that one was at its limit.
func (m *Manager) pickAuto(ctx context.Context, projectID, kind, projectBackend string) (b *backend, name string, rest []string, skipped string, err error) {
	chain, err := m.autoChain(ctx, projectBackend)
	if err != nil {
		return nil, "", nil, "", err
	}
	// The first backend decides the error when nothing in the chain can run,
	// as before the fallbacks existed.
	first, _, firstErr := m.pickOn(ctx, projectID, chain[0], kind, true)
	if errors.Is(firstErr, store.ErrInvalid) {
		// A bad project setting must not be hidden by a fallback.
		return nil, "", nil, "", firstErr
	}
	choice := -1
	for i, n := range chain {
		nb, _, perr := m.pickOn(ctx, projectID, n, kind, true)
		if perr != nil {
			continue
		}
		if choice < 0 {
			choice, b = i, nb
		}
		limited, lerr := m.atLimit(ctx, nb.runnerID, n)
		if lerr != nil {
			return nil, "", nil, "", lerr
		}
		if !limited {
			choice, b = i, nb
			break
		}
	}
	if choice < 0 {
		return nil, "", nil, "", firstErr
	}
	if choice > 0 {
		// No runner that has the first backend is another reason than its limit.
		// On the direct path the limit counts even when the CLI is missing here.
		on := ""
		if first != nil {
			on = first.runnerID
		}
		if first != nil || !b.queued {
			if limited, _ := m.atLimit(ctx, on, chain[0]); limited {
				skipped = chain[0]
			}
		}
	}
	return b, chain[choice], chain[choice+1:], skipped, nil
}

// switchOnLimit decides what an automatic run does when its backend reports the
// usage limit or is not signed in: for the limit it marks the backend limited,
// then, when another backend of rest is installed and free, it moves the
// refinement there and returns it. ok is false for any other error, for a manual
// run (rest is nil) and when nothing is left, which leaves the usual failure (or,
// for a missing sign-in, the wait of waitForSignIn).
func (m *Manager) switchOnLimit(rc model.RefineContext, w *work, name string, rest []string, re *Error) (next string, nb *backend, left []string, ok bool) {
	if re.Kind != model.RefineErrorUsageLimit && re.Kind != model.RefineErrorAuth {
		return "", nil, nil, false
	}
	// Only automatic runs (rest is non-nil, possibly empty) switch.
	if rest == nil {
		return "", nil, nil, false
	}
	if re.Kind == model.RefineErrorUsageLimit {
		m.lmu.Lock()
		m.limited[limitedOn(w.runner(), name)] = m.now().Add(usageLimitCooldown)
		m.lmu.Unlock()
	}
	for i, n := range rest {
		cb, err := m.pickNext(m.writeCtx, w, model.RunnerJobAIRefine, n)
		if err != nil {
			continue
		}
		if limited, err := m.atLimit(m.writeCtx, cb.runnerID, n); err != nil || limited {
			continue
		}
		if err := w.switchTo(m.writeCtx, n, rest[i+1:], re.Kind); err != nil {
			slog.Warn("refine auto switch: could not save the next step", "refinement_id", rc.RefinementID, "err", err)
			return "", nil, nil, false
		}
		if err := m.st.SwitchRefinementBackend(m.writeCtx, rc.RefinementID, n); err != nil {
			slog.Warn("refine auto switch: could not move the refinement", "refinement_id", rc.RefinementID, "err", err)
			return "", nil, nil, false
		}
		m.noteSwitch(rc, name, n, re.Kind)
		return n, cb, rest[i+1:], true
	}
	return "", nil, nil, false
}

// noteSwitch comments on the task that automatic refine used another backend
// because the first was at its usage limit or not signed in.
func (m *Manager) noteSwitch(rc model.RefineContext, from, to string, why model.RefineErrorKind) {
	id, err := model.ParseDisplayID(rc.DisplayID)
	if err != nil {
		return
	}
	reason := " hit its usage limit."
	if why == model.RefineErrorAuth {
		reason = " is not signed in."
	}
	body := model.RefineSwitchCommentPrefix + backendLabel(to) + " because " + backendLabel(from) + reason
	if _, err := m.st.AddComment(m.writeCtx, AutoActor, id, model.CreateCommentInput{Body: body}); err != nil {
		slog.Warn("refine auto switch: could not comment", "refinement_id", rc.RefinementID, "err", err)
	}
}

// waitForSignIn handles an automatic run that failed for want of a sign-in and
// has no backend left to switch to. The owner signing in again fixes it, and a
// refused call costs nothing, so instead of waiting for Retry the run is tried
// again every store.SignInRetryInterval (see the sign-in retry design). The
// first failure is recorded as usual, with the failure comment. A retry that
// fails the same way is dropped so the comments do not pile up. It reports
// whether it took over; false leaves the usual failure.
func (m *Manager) waitForSignIn(rc model.RefineContext, rest []string, retry bool, re *Error) bool {
	if re.Kind != model.RefineErrorAuth || rest == nil {
		return false
	}
	if retry {
		if err := m.st.AbandonSignInRetry(m.writeCtx, rc.RefinementID, m.now()); err != nil {
			slog.Warn("refine sign-in retry: could not drop the retry", "refinement_id", rc.RefinementID, "err", err)
			return false
		}
		return true
	}
	m.fail(rc.RefinementID, re)
	if err := m.st.ScheduleSignInRetry(m.writeCtx, rc.RefinementID, m.now()); err != nil {
		slog.Warn("refine sign-in retry: could not schedule", "refinement_id", rc.RefinementID, "err", err)
	}
	return true
}

func backendLabel(name string) string {
	if name == model.RefineBackendCodex {
		return "Codex"
	}
	return "Claude Code"
}

// atLimit reports whether the backend is at its usage limit on the runner now
// (an empty runnerID is this machine). Two sources:
// a limit an automatic run met itself, and what agent sessions on the same CLI
// stored (a rejected rate_limit_event, or plan usage with a window used up whose
// reset is still ahead). A rejection without a usable reset time says nothing
// about how long it lasts, so it does not count here.
func (m *Manager) atLimit(ctx context.Context, runnerID, name string) (bool, error) {
	now := m.now()
	runnerID = cmp.Or(runnerID, model.LocalRunnerID)
	m.lmu.Lock()
	until, ok := m.limited[limitedOn(runnerID, name)]
	m.lmu.Unlock()
	if ok && until.After(now) {
		return true, nil
	}
	// Reset times are at most a week ahead, so older events cannot matter.
	found, until, err := m.st.AgentRateLimitRejectedUntil(ctx, now.Add(-7*24*time.Hour), runnerID, name)
	if err != nil {
		return false, err
	}
	if found && until.After(now) {
		return true, nil
	}
	rl, err := m.st.LatestAgentRateLimit(ctx, runnerID, name)
	if err != nil {
		return false, err
	}
	for _, w := range []*model.RateLimitWindow{rl.FiveHour, rl.SevenDay} {
		if w != nil && w.Utilization >= 1 && w.ResetsAt.After(now) {
			return true, nil
		}
	}
	return false, nil
}

// refineModel is the model stored from Preferences for the backend, "" if none.
// Each backend has its own: a Claude alias must never reach codex.
func (m *Manager) refineModel(ctx context.Context, name string) (string, error) {
	if name == model.RefineBackendCodex {
		return m.st.RefineCodexModel(ctx)
	}
	return m.st.RefineModel(ctx)
}

// configModel is the config or environment refine model of the backend.
func (m *Manager) configModel(name string) string {
	if name == model.RefineBackendCodex {
		return m.cfg.CodexModel
	}
	return m.cfg.Model
}

type difficultyClassifier interface {
	ClassifyDifficulty(context.Context, Input, string) (string, error)
}

// The manager finds the optional interfaces by type assertion, so a method that
// went missing would turn the feature off without an error.
var (
	_ Runner               = (*ClaudeRunner)(nil)
	_ Runner               = (*CodexRunner)(nil)
	_ difficultyClassifier = (*ClaudeRunner)(nil)
	_ difficultyClassifier = (*CodexRunner)(nil)
	_ Searcher             = (*ClaudeRunner)(nil)
	_ Searcher             = (*CodexRunner)(nil)
	_ Analyzer             = (*ClaudeRunner)(nil)
	_ Analyzer             = (*CodexRunner)(nil)
	_ Relater              = (*ClaudeRunner)(nil)
	_ Relater              = (*CodexRunner)(nil)
	_ Sorter               = (*ClaudeRunner)(nil)
	_ Sorter               = (*CodexRunner)(nil)
)

func (m *Manager) lightModel(ctx context.Context, name string) (string, error) {
	stored, err := m.st.RefineLightModel(ctx, name)
	if err != nil {
		return "", err
	}
	if stored != nil {
		return *stored, nil
	}
	if name == model.RefineBackendCodex {
		if m.cfg.CodexLightModel != nil {
			return *m.cfg.CodexLightModel, nil
		}
		return "", nil
	}
	if m.cfg.LightModel != nil {
		return *m.cfg.LightModel, nil
	}
	return model.DefaultLightModel, nil
}

func (m *Manager) selectDifficultyModel(ctx context.Context, rc model.RefineContext, runner difficultyClassifier, name string) (string, string) {
	light, err := m.lightModel(ctx, name)
	if err != nil {
		slog.Warn("refine difficulty setting failed", "err", err)
		return rc.Model, "failed"
	}
	if light == "" {
		return rc.Model, "disabled"
	}
	check, err := m.checkModel(ctx, name)
	if err != nil {
		slog.Warn("refine difficulty check model failed", "err", err)
		return rc.Model, "failed"
	}
	difficulty, err := runner.ClassifyDifficulty(ctx, rc, check)
	if err != nil || (difficulty != "simple" && difficulty != "design") {
		slog.Warn("refine difficulty classification failed", "refinement_id", rc.RefinementID, "backend", name, "err", err)
		return rc.Model, "failed"
	}
	if difficulty == "simple" {
		return light, difficulty
	}
	return rc.Model, difficulty
}

// checkModel resolves the model of the blank-label check at call time, like
// the refine model, so a change applies to the next run.
func (m *Manager) checkModel(ctx context.Context, name string) (string, error) {
	if name == model.RefineBackendCodex {
		stored, err := m.st.RefineCodexCheckModel(ctx)
		if err != nil {
			return "", err
		}
		// No built-in default: which models a ChatGPT plan offers changes, so
		// an empty model leaves the choice to Codex.
		return cmp.Or(stored, m.cfg.CodexCheckModel), nil
	}
	stored, err := m.st.RefineCheckModel(ctx)
	if err != nil {
		return "", err
	}
	return cmp.Or(stored, m.cfg.CheckModel, model.DefaultCheckModel), nil
}

// checkBlanks returns out.Body with the blank labels that cannot stand alone
// rewritten. Any failure, including Close cancelling the call, returns the body
// unchanged: the proposal is already good and must not be lost over a polish step.
func (m *Manager) checkBlanks(ctx context.Context, rc model.RefineContext, out Output, b *backend, name string) string {
	blanks := FindBlanks(out.Body)
	if len(blanks) == 0 || ctx.Err() != nil {
		return out.Body
	}
	mdl, err := m.checkModel(m.writeCtx, name)
	if err != nil {
		slog.Warn("refine blank check failed", "refinement", rc.RefinementID, "err", err)
		return out.Body
	}
	labels := make([]string, len(blanks))
	for i, b := range blanks {
		labels[i] = b.Label
	}
	rewrites, err := b.runner.CheckBlanks(ctx, CheckInput{
		Language: rc.Language, Title: out.Title, Body: out.Body, Model: mdl, Labels: labels,
	})
	if err != nil {
		slog.Warn("refine blank check failed", "refinement", rc.RefinementID, "model", mdl, "err", err)
		return out.Body
	}
	return ReplaceLabels(out.Body, blanks, rewrites)
}

// CheckTaskBlanks returns body with the blank labels that cannot stand alone
// rewritten, for a task an agent wrote directly (no refine run). It uses the
// default backend and the same check as a refine run. Any failure, including
// an unavailable backend, returns body unchanged: the write must not be lost
// over a polish step. language "" means the server default. A project with a
// runner list uses its runners, when one is online now.
func (m *Manager) CheckTaskBlanks(ctx context.Context, prefix, language, title, body string) string {
	blanks := FindBlanks(body)
	if len(blanks) == 0 {
		return body
	}
	projectID := ""
	if prefix != "" {
		p, err := m.st.GetProject(ctx, prefix)
		if err != nil {
			// The write itself reports it.
			return body
		}
		projectID = p.ID
	}
	b, name, err := m.pickOn(ctx, projectID, "", model.RunnerJobAIBlanks, true)
	if err != nil {
		return body
	}
	mdl, err := m.checkModel(ctx, name)
	if err != nil {
		slog.Warn("task blank check failed", "err", err)
		return body
	}
	if b.queued {
		var release func()
		b, release = m.transient(name, transientBlanks, projectID)
		defer release()
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, shortWait)
		defer cancel()
	}
	labels := make([]string, len(blanks))
	for i, bl := range blanks {
		labels[i] = bl.Label
	}
	rewrites, err := b.runner.CheckBlanks(ctx, CheckInput{
		Language: cmp.Or(language, m.cfg.Language), Title: title, Body: body, Model: mdl, Labels: labels,
	})
	if err != nil {
		slog.Warn("task blank check failed", "model", mdl, "err", err)
		return body
	}
	return ReplaceLabels(body, blanks, rewrites)
}

// finishFailed handles a store write that did not go through. A vanished task
// needs nothing more. Any other error would leave the run in running forever,
// so it is recorded as a failure (one attempt).
func (m *Manager) finishFailed(rid string, err error) {
	if errors.Is(err, store.ErrNotFound) {
		m.logFinish(rid, err)
		return
	}
	slog.Error("finish refinement", "refinement_id", rid, "error", err)
	m.fail(rid, &Error{Kind: model.RefineErrorOther, Reason: "Refine failed.", Detail: err.Error()})
}

func (m *Manager) fail(rid string, e *Error) {
	// Bound the stored text as well as the comment: reasons can embed output
	// from claude.
	e = &Error{
		Kind: e.Kind, Reason: truncateUTF8(e.Reason, maxReasonBytes),
		Detail: truncateUTF8(e.Detail, maxDetailBytes),
	}
	m.logFinish(rid, m.st.FailRefinement(m.writeCtx, rid, e.Kind, e.Detail, FailureComment(e)))
}

// logFinish drops ErrNotFound: the task was deleted while the run was going.
func (m *Manager) logFinish(rid string, err error) {
	switch {
	case err == nil:
	case errors.Is(err, store.ErrNotFound):
		slog.Info("refinement vanished before it finished", "refinement_id", rid)
	default:
		slog.Error("finish refinement", "refinement_id", rid, "error", err)
	}
}

// Status is StatusOf no project.
func (m *Manager) Status(ctx context.Context) (*model.RefineStatus, error) {
	return m.StatusOf(ctx, "")
}

// StatusOf reports availability and the running refinements. Availability is
// that of a refine of the project, or of a model check when prefix is empty:
// each follows its own runner list.
func (m *Manager) StatusOf(ctx context.Context, prefix string) (*model.RefineStatus, error) {
	projectID, kind := "", model.RunnerJobAIModel
	if prefix != "" {
		p, err := m.st.GetProject(ctx, prefix)
		if err != nil {
			return nil, err
		}
		projectID, kind = p.ID, model.RunnerJobAIRefine
	}
	running, err := m.st.ListRunningRefinements(ctx)
	if err != nil {
		return nil, err
	}
	if running == nil {
		running = []model.RunningRefinement{}
	}
	stored, err := m.refineModel(ctx, m.defaultBackend)
	if err != nil {
		return nil, err
	}
	s := &model.RefineStatus{
		DefaultLanguage: m.cfg.Language, Running: running, DefaultBackend: m.defaultBackend,
		Model:         nonEmpty(cmp.Or(stored, m.configModel(m.defaultBackend))),
		Backends:      []model.RefineBackendStatus{},
		SortReadTools: append([]string{}, m.cfg.SortReadTools...), SortCodexRead: m.cfg.SortCodexRead,
	}
	for _, name := range []string{model.RefineBackendClaude, model.RefineBackendCodex} {
		c, err := m.st.ChooseRunner(ctx, projectID, name, kind)
		if err != nil {
			return nil, err
		}
		st := model.RefineBackendStatus{Name: name}
		if c.Queued {
			s.RunnerList = true
			// A refine waits for a runner, a model check needs one now.
			st.Reason = refusal(c, projectID == "")
			st.Available = st.Reason == ""
		} else {
			b := m.backend(name)
			if b == nil {
				continue
			}
			st.Available = b.path != ""
			if !st.Available {
				st.Reason = b.reason
			}
		}
		s.Backends = append(s.Backends, st)
		s.Available = s.Available || st.Available
		if name == m.defaultBackend {
			s.Reason = st.Reason
		}
	}
	if s.Available {
		s.Reason = ""
	}
	return s, nil
}

// nonEmpty returns nil for "" so that "unset" is never reported as a pointer
// to an empty string.
func nonEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// Settings reports the stored values and the config defaults. It works when
// refine is unavailable because it only reads the store and config.
func (m *Manager) Settings(ctx context.Context) (*model.Settings, error) {
	stored, err := m.st.RefineModel(ctx)
	if err != nil {
		return nil, err
	}
	storedCheck, err := m.st.RefineCheckModel(ctx)
	if err != nil {
		return nil, err
	}
	storedCodex, err := m.st.RefineCodexModel(ctx)
	if err != nil {
		return nil, err
	}
	storedCodexCheck, err := m.st.RefineCodexCheckModel(ctx)
	if err != nil {
		return nil, err
	}
	light, err := m.st.RefineLightModel(ctx, model.RefineBackendClaude)
	if err != nil {
		return nil, err
	}
	codexLight, err := m.st.RefineLightModel(ctx, model.RefineBackendCodex)
	if err != nil {
		return nil, err
	}
	lightDefault := model.DefaultLightModel
	if m.cfg.LightModel != nil {
		lightDefault = *m.cfg.LightModel
	}
	codexLightDefault := ""
	if m.cfg.CodexLightModel != nil {
		codexLightDefault = *m.cfg.CodexLightModel
	}
	watch, err := m.st.PRWatchMinutes(ctx)
	if err != nil {
		return nil, err
	}
	eventsRetention, err := m.st.AgentEventsRetentionDays(ctx)
	if err != nil {
		return nil, err
	}
	agent, err := m.st.AgentDefaults(ctx)
	if err != nil {
		return nil, err
	}
	delay, err := m.st.RefineAutoStartDelay(ctx)
	if err != nil {
		return nil, err
	}
	var storedDelay *string
	if delay != 0 {
		v := model.FormatRefineAutoStartDelay(delay)
		storedDelay = &v
	}
	limit, err := m.st.RefineAutoStartLimit(ctx)
	if err != nil {
		return nil, err
	}
	var storedLimit *int
	if limit != 0 {
		storedLimit = &limit
	}
	fallbacks, err := m.st.RefineAutoFallbacks(ctx)
	if err != nil {
		return nil, err
	}
	autoResume, _, err := m.st.AgentAutoResume(ctx)
	if err != nil {
		return nil, err
	}
	mergeMethod, err := m.st.MergeMethod(ctx)
	if err != nil {
		return nil, err
	}
	launchTemplate, err := m.st.LaunchTemplate(ctx)
	if err != nil {
		return nil, err
	}
	cfg := m.cfg.AgentDefaults
	return &model.Settings{
		LaunchTemplate: nonEmpty(launchTemplate), LaunchTemplateDefault: model.DefaultLaunchTemplate,
		MergeMethod: nonEmpty(mergeMethod), MergeMethodDefault: model.MergeMethodMerge,
		AgentAutoResume: autoResume, AgentAutoResumeDefault: m.cfg.AgentAutoResume,
		RefineLightModel: light, RefineLightModelDefault: lightDefault, RefineCodexLightModel: codexLight, RefineCodexLightModelDefault: codexLightDefault,
		RefineModel: nonEmpty(stored), RefineModelDefault: nonEmpty(m.cfg.Model), PRWatchMinutes: watch, AgentEventsRetentionDays: eventsRetention,
		RefineCheckModel: nonEmpty(storedCheck), RefineCheckModelDefault: cmp.Or(m.cfg.CheckModel, model.DefaultCheckModel),
		RefineCodexModel: nonEmpty(storedCodex), RefineCodexModelDefault: nonEmpty(m.cfg.CodexModel),
		RefineCodexCheckModel: nonEmpty(storedCodexCheck), RefineCodexCheckModelDefault: nonEmpty(m.cfg.CodexCheckModel),
		RefineAutoStartDelay:        storedDelay,
		RefineAutoStartDelayDefault: model.FormatRefineAutoStartDelay(cmp.Or(m.cfg.AutoStartDelay, model.DefaultRefineAutoStartDelay)),
		RefineAutoStartLimit:        storedLimit,
		RefineAutoStartLimitDefault: cmp.Or(m.cfg.AutoStartLimit, model.DefaultRefineAutoStartLimit),
		RefineAutoFallbacks:         fallbacks,
		AgentModel:                  nonEmpty(agent.Model), AgentModelDefault: nonEmpty(cfg.Model),
		AgentEffort: nonEmpty(agent.Effort), AgentEffortDefault: nonEmpty(cfg.Effort),
		AgentMode: nonEmpty(agent.Mode), AgentModeDefault: nonEmpty(cfg.Mode),
		AgentBackend: nonEmpty(agent.Backend), AgentBackendDefault: nonEmpty(cfg.Backend),
		AgentCodexModel: nonEmpty(agent.CodexModel), AgentCodexModelDefault: nonEmpty(cfg.CodexModel),
		AgentCodexEffort: nonEmpty(agent.CodexEffort), AgentCodexEffortDefault: nonEmpty(cfg.CodexEffort),
		AgentCodexMode: nonEmpty(agent.CodexMode), AgentCodexModeDefault: nonEmpty(cfg.CodexMode),
	}, nil
}

// UpdateSettings saves the fields that are present. A non-empty refine model,
// and an agent model that differs from the stored one, are probed first so a
// typo or a model the account lacks is refused here. The probe skips the
// concurrency limit: it is a short call the owner is waiting on. Every field
// is validated, and every probe run, before any is written so a refused
// request changes nothing.
func (m *Manager) UpdateSettings(ctx context.Context, actor string, in model.UpdateSettingsInput) (*model.Settings, error) {
	if w := in.PRWatchMinutes; w != nil && (*w < 0 || *w > model.MaxPRWatchMinutes) {
		return nil, fmt.Errorf("%w: pr_watch_minutes must be between 0 and %d", store.ErrInvalid, model.MaxPRWatchMinutes)
	}
	if d := in.AgentEventsRetentionDays; d != nil && (*d < 0 || *d > model.MaxAgentEventsRetentionDays) {
		return nil, fmt.Errorf("%w: agent_events_retention_days must be between 0 and %d", store.ErrInvalid, model.MaxAgentEventsRetentionDays)
	}
	var refineModel string
	if in.RefineModel != nil {
		var err error
		refineModel, err = model.NormalizeRefineModel(*in.RefineModel)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", store.ErrInvalid, err)
		}
	}
	var checkModel string
	if in.RefineCheckModel != nil {
		var err error
		checkModel, err = model.NormalizeRefineModel(*in.RefineCheckModel)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", store.ErrInvalid, err)
		}
	}
	var codexModel, codexCheckModel string
	if in.RefineCodexModel != nil {
		var err error
		codexModel, err = model.NormalizeRefineModel(*in.RefineCodexModel)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", store.ErrInvalid, err)
		}
	}
	if in.RefineCodexCheckModel != nil {
		var err error
		codexCheckModel, err = model.NormalizeRefineModel(*in.RefineCodexCheckModel)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", store.ErrInvalid, err)
		}
	}
	var lightModel, codexLightModel string
	for _, f := range []struct {
		input *string
		out   *string
	}{{in.RefineLightModel, &lightModel}, {in.RefineCodexLightModel, &codexLightModel}} {
		if f.input == nil {
			continue
		}
		v, err := model.NormalizeRefineModel(*f.input)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", store.ErrInvalid, err)
		}
		*f.out = v
	}
	var autoStartDelay time.Duration
	if in.RefineAutoStartDelay != nil && *in.RefineAutoStartDelay != "" {
		var err error
		autoStartDelay, err = model.ParseRefineAutoStartDelay(*in.RefineAutoStartDelay)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", store.ErrInvalid, err)
		}
	}
	if l := in.RefineAutoStartLimit; l != nil && *l != 0 {
		if err := model.ValidateRefineAutoStartLimit(*l); err != nil {
			return nil, fmt.Errorf("%w: %v", store.ErrInvalid, err)
		}
	}
	var autoFallbacks []string
	if in.RefineAutoFallbacks != nil {
		var err error
		autoFallbacks, err = model.NormalizeRefineAutoFallbacks(*in.RefineAutoFallbacks)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", store.ErrInvalid, err)
		}
	}
	agent, err := model.AgentDefaultsPatch{
		Model: in.AgentModel, Effort: in.AgentEffort, Mode: in.AgentMode,
		Backend: in.AgentBackend, CodexModel: in.AgentCodexModel, CodexEffort: in.AgentCodexEffort, CodexMode: in.AgentCodexMode,
	}.Normalize()
	if err != nil {
		return nil, fmt.Errorf("%w: %v", store.ErrInvalid, err)
	}
	// The agent model and the claude models are Claude aliases, so they are
	// probed with claude, and the codex models with codex.
	for _, c := range []struct{ backend, value string }{
		{model.RefineBackendClaude, refineModel}, {model.RefineBackendClaude, checkModel},
		{model.RefineBackendCodex, codexModel}, {model.RefineBackendCodex, codexCheckModel},
		{model.RefineBackendClaude, lightModel}, {model.RefineBackendCodex, codexLightModel},
	} {
		if c.value == "" {
			continue
		}
		if err := m.probe(ctx, c.backend, c.value); err != nil {
			return nil, err
		}
	}
	if agent.Model != nil && *agent.Model != "" {
		stored, err := m.st.AgentDefaults(ctx)
		if err != nil {
			return nil, err
		}
		if *agent.Model != stored.Model {
			if err := m.probe(ctx, model.RefineBackendClaude, *agent.Model); err != nil {
				return nil, err
			}
		}
	}
	if in.RefineLightModel != nil {
		if err := m.st.SetRefineLightModel(ctx, actor, model.RefineBackendClaude, lightModel); err != nil {
			return nil, err
		}
	}
	if in.RefineCodexLightModel != nil {
		if err := m.st.SetRefineLightModel(ctx, actor, model.RefineBackendCodex, codexLightModel); err != nil {
			return nil, err
		}
	}
	if in.RefineModel != nil {
		if err := m.st.SetRefineModel(ctx, actor, refineModel); err != nil {
			return nil, err
		}
	}
	if in.RefineCheckModel != nil {
		if err := m.st.SetRefineCheckModel(ctx, actor, checkModel); err != nil {
			return nil, err
		}
	}
	if in.RefineCodexModel != nil {
		if err := m.st.SetRefineCodexModel(ctx, actor, codexModel); err != nil {
			return nil, err
		}
	}
	if in.RefineCodexCheckModel != nil {
		if err := m.st.SetRefineCodexCheckModel(ctx, actor, codexCheckModel); err != nil {
			return nil, err
		}
	}
	if in.RefineAutoStartDelay != nil {
		if err := m.st.SetRefineAutoStartDelay(ctx, actor, autoStartDelay); err != nil {
			return nil, err
		}
	}
	if in.RefineAutoStartLimit != nil {
		if err := m.st.SetRefineAutoStartLimit(ctx, actor, *in.RefineAutoStartLimit); err != nil {
			return nil, err
		}
	}
	if in.RefineAutoFallbacks != nil {
		if err := m.st.SetRefineAutoFallbacks(ctx, actor, autoFallbacks); err != nil {
			return nil, err
		}
	}
	if in.PRWatchMinutes != nil {
		if err := m.st.SetPRWatchMinutes(ctx, actor, *in.PRWatchMinutes); err != nil {
			return nil, err
		}
	}
	if in.AgentEventsRetentionDays != nil {
		if err := m.st.SetAgentEventsRetentionDays(ctx, actor, *in.AgentEventsRetentionDays); err != nil {
			return nil, err
		}
	}
	if in.MergeMethod != nil {
		if err := m.st.SetMergeMethod(ctx, actor, *in.MergeMethod); err != nil {
			return nil, err
		}
	}
	if in.LaunchTemplate != nil {
		if err := m.st.SetLaunchTemplate(ctx, actor, *in.LaunchTemplate); err != nil {
			return nil, err
		}
	}
	if err := m.st.SetAgentDefaults(ctx, actor, agent); err != nil {
		return nil, err
	}
	if in.AgentAutoResume != nil {
		if err := m.st.SetAgentAutoResume(ctx, actor, *in.AgentAutoResume); err != nil {
			return nil, err
		}
	}
	return m.Settings(ctx)
}

// AutoStartDelay is the wait before automatic refine: the stored value, else
// the config value, else the built-in default. It is read per tick so a change
// in Preferences applies without a restart.
func (m *Manager) AutoStartDelay(ctx context.Context) (time.Duration, error) {
	stored, err := m.st.RefineAutoStartDelay(ctx)
	if err != nil {
		return 0, err
	}
	return cmp.Or(stored, m.cfg.AutoStartDelay, model.DefaultRefineAutoStartDelay), nil
}

// AutoStartLimit is how many runs one automatic tick may start: the stored
// value, else the config value, else the built-in default.
func (m *Manager) AutoStartLimit(ctx context.Context) (int, error) {
	stored, err := m.st.RefineAutoStartLimit(ctx)
	if err != nil {
		return 0, err
	}
	return cmp.Or(stored, m.cfg.AutoStartLimit, model.DefaultRefineAutoStartLimit), nil
}

// probe checks that the backend's CLI can use value, reporting a refusal as
// ErrInvalid with refine's reason. With a default runner list a runner checks
// it, and has to be online: somebody waits for the answer.
func (m *Manager) probe(ctx context.Context, name, value string) error {
	c, err := m.st.ChooseRunner(ctx, "", name, model.RunnerJobAIModel)
	if err != nil {
		return err
	}
	if !c.Queued {
		return m.probeHere(ctx, name, value)
	}
	if _, _, err := m.pickOn(ctx, "", name, model.RunnerJobAIModel, true); err != nil {
		return err
	}
	b, release := m.transient(name, transientModelCheck, "")
	defer release()
	wait, cancel := context.WithTimeout(ctx, shortWait)
	defer cancel()
	err = b.runner.CheckModel(wait, value)
	if wait.Err() != nil && ctx.Err() == nil {
		return noRunnerError("The runner " + c.Name + " did not check the model in time.")
	}
	return refusedModel(err)
}

// probeHere is probe with the CLI of this machine.
func (m *Manager) probeHere(ctx context.Context, name, value string) error {
	b := m.backend(name)
	if b == nil {
		return fmt.Errorf("%w: refine backend %s is not configured", ErrUnavailable, name)
	}
	if b.path == "" {
		return b.unavailableError()
	}
	return refusedModel(b.runner.CheckModel(ctx, value))
}

func refusedModel(err error) error {
	var re *Error
	if errors.As(err, &re) {
		return fmt.Errorf("%w: %s", store.ErrInvalid, re.Reason)
	}
	return err
}

// Recover fails refinements left running by a previous server process. The work
// of the runners goes on instead.
func (m *Manager) Recover(ctx context.Context) error {
	comment := FailureComment(&Error{Kind: model.RefineErrorInterrupted, Reason: "The server restarted while refining."})
	n, err := m.st.InterruptRefinements(ctx, comment)
	if err != nil {
		return err
	}
	if n > 0 {
		slog.Info("interrupted refinements from a previous run", "count", n)
	}
	n, err = m.st.InterruptRefineAnalyses(ctx)
	if err != nil {
		return err
	}
	if n > 0 {
		slog.Info("interrupted refine analyses from a previous run", "count", n)
	}
	n, err = m.st.InterruptRelationScans(ctx)
	if err != nil {
		return err
	}
	if n > 0 {
		slog.Info("interrupted relation scans from a previous run", "count", n)
	}
	n, err = m.st.InterruptAISearches(ctx)
	if err != nil {
		return err
	}
	if n > 0 {
		slog.Info("interrupted AI searches from a previous run", "count", n)
	}
	n, err = m.st.InterruptInboxSorts(ctx)
	if err != nil {
		return err
	}
	if n > 0 {
		slog.Info("interrupted inbox sorts from a previous run", "count", n)
	}
	return m.resume(ctx)
}

// Close cancels running refinements and waits for their goroutines.
func (m *Manager) Close() {
	m.mu.Lock()
	m.closed = true
	m.mu.Unlock()
	m.cancel()
	m.wg.Wait()
}

// Language is the server-wide default language, for text milepost writes without
// a model in a project that sets no refine_language.
func (m *Manager) Language() string { return m.cfg.Language }
