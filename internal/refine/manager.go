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

	"github.com/ksoichiro/fuda/internal/model"
	"github.com/ksoichiro/fuda/internal/store"
)

// ErrUnavailable means refine cannot start, for example because no claude
// binary was found. The wrapped message says why.
var ErrUnavailable = errors.New("refine unavailable")

// Config is the refine configuration after defaults and lookup are applied.
type Config struct {
	// ClaudePath is the already resolved path of the CLI the runner uses, claude
	// or codex (the name is historical). Empty means refine is unavailable.
	ClaudePath string
	// Backend is model.RefineBackendClaude or RefineBackendCodex, empty for
	// claude. It only decides the built-in blank-check model.
	Backend       string
	Timeout       time.Duration
	MaxConcurrent int
	// Language is used when a project has no refine language of its own.
	Language string
	// Model is the config or environment value, used when no model is stored.
	Model string
	// CheckModel is the config or environment model of the blank-label check,
	// used when none is stored. Empty falls back to model.DefaultCheckModel.
	CheckModel string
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
	// AgentAutoResume is the config value reported as the default of the
	// agent_auto_resume setting. The server persists the same value in the
	// store at startup, where task reads apply it.
	AgentAutoResume bool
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

// Manager queues refine runs and records their outcome through the store.
type Manager struct {
	st          *store.Store
	runner      Runner
	cfg         Config
	unavailable string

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

	// images loads the task images a run shows to claude. Nil means none.
	images ImageLoader

	// Store writes that end a run, replaceable so tests can force failures.
	// snapshot takes the tree a run reads (refine origin design 2.1).
	snapshot    func(ctx context.Context, repo string) Snapshot
	markStarted func(ctx context.Context, rid string) error
	succeed     func(ctx context.Context, rid, title, body string, obj *model.Objection, comment string) error
}

// NewManager returns a manager. unavailableReason is shown by Status and in
// ErrUnavailable when cfg.ClaudePath is empty.
func NewManager(st *store.Store, r Runner, cfg Config, unavailableReason string) *Manager {
	ctx, cancel := context.WithCancel(context.Background())
	return &Manager{
		st: st, runner: r, cfg: cfg, unavailable: unavailableReason,
		ctx: ctx, cancel: cancel, writeCtx: context.WithoutCancel(ctx),
		sem:         make(chan struct{}, max(cfg.MaxConcurrent, 1)),
		snapshot:    (&snapshotter{}).Take,
		markStarted: st.MarkRefinementProcessStarted,
		succeed:     st.SucceedRefinement,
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
func (m *Manager) attachImages(rc *model.RefineContext) string {
	// codex has no image input; the prompt says it cannot see them.
	if m.images == nil || m.cfg.Backend == model.RefineBackendCodex {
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

func (m *Manager) unavailableError() error {
	if m.unavailable == "" {
		return ErrUnavailable
	}
	return fmt.Errorf("%w: %s", ErrUnavailable, m.unavailable)
}

// checkRepo reports a repo_path that is set but is not a directory.
func checkRepo(path string) error {
	if path == "" {
		return nil
	}
	fi, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !fi.IsDir() {
		return errors.New("not a directory")
	}
	return nil
}

// Start records a running refinement and runs it in the background.
func (m *Manager) Start(ctx context.Context, actor string, id model.DisplayID) (*model.Refinement, error) {
	if m.cfg.ClaudePath == "" {
		return nil, m.unavailableError()
	}
	// Looked up before StartRefinement so a bad path leaves no row behind.
	p, err := m.st.GetProject(ctx, id.Prefix)
	if err != nil {
		return nil, err
	}
	if p.RepoPath != nil {
		if err := checkRepo(*p.RepoPath); err != nil {
			return nil, fmt.Errorf("%w: repo_path %s: %v", store.ErrInvalid, *p.RepoPath, err)
		}
	}
	// Held across StartRefinement so no row is created once Close has begun.
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil, fmt.Errorf("%w: refine is shutting down", ErrUnavailable)
	}
	r, rc, err := m.st.StartRefinement(ctx, actor, id)
	if err != nil {
		return nil, err
	}
	m.wg.Add(1)
	go m.run(*rc)
	return r, nil
}

func (m *Manager) run(rc model.RefineContext) {
	defer m.wg.Done()
	select {
	case m.sem <- struct{}{}:
		defer func() { <-m.sem }()
	case <-m.ctx.Done():
		m.fail(rc.RefinementID, &Error{Kind: model.RefineErrorInterrupted, Reason: "The server stopped while refining."})
		return
	}

	if err := checkRepo(rc.RepoPath); err != nil {
		m.fail(rc.RefinementID, &Error{
			Kind: model.RefineErrorRepoMissing, Reason: "Repository path " + rc.RepoPath + " does not exist.",
			Detail: err.Error(),
		})
		return
	}
	if err := m.markStarted(m.writeCtx, rc.RefinementID); err != nil {
		m.finishFailed(rc.RefinementID, err)
		return
	}

	workDir := rc.RepoPath
	var snap Snapshot
	if workDir != "" {
		snap = m.snapshot(m.ctx, rc.RepoPath)
		defer snap.Close()
		workDir = snap.Dir
	} else {
		d, err := os.MkdirTemp("", "fuda-refine-")
		if err != nil {
			m.fail(rc.RefinementID, &Error{Kind: model.RefineErrorOther, Reason: "Refine failed.", Detail: err.Error()})
			return
		}
		defer func() { _ = os.RemoveAll(d) }()
		workDir = d
	}
	if rc.Language == "" {
		rc.Language = m.cfg.Language
	}

	// Read per run so a change applies to the next run without a restart.
	// Runs already started keep the value they read.
	stored, err := m.st.RefineModel(m.writeCtx)
	if err != nil {
		m.finishFailed(rc.RefinementID, err)
		return
	}
	rc.Model = cmp.Or(stored, m.cfg.Model)
	imageWarning := m.attachImages(&rc)

	out, err := m.runner.Run(m.ctx, rc, workDir)
	if err != nil {
		if m.ctx.Err() != nil {
			// Close cancelled the run, whatever the runner called it.
			m.fail(rc.RefinementID, &Error{Kind: model.RefineErrorInterrupted, Reason: "The server stopped while refining."})
			return
		}
		var re *Error
		if !errors.As(err, &re) {
			re = &Error{Kind: model.RefineErrorOther, Reason: "Refine failed.", Detail: err.Error()}
		}
		m.fail(rc.RefinementID, re)
		return
	}
	if rc.RepoPath == "" {
		// Without a repository there is no evidence to cite (the prompt does
		// not ask), so an objection here is unfounded.
		out.Objection = nil
	}
	if rc.RepoPath != "" {
		out.Note = snap.Warning
		if o := out.Objection; o != nil && snap.Checked() != "" {
			o.Reason = strings.TrimSpace(o.Reason + " " + snap.Checked())
		}
	}
	out.Note = strings.TrimSpace(out.Note + " " + imageWarning)
	out.Body = m.checkBlanks(rc, out)
	if err := m.succeed(m.writeCtx, rc.RefinementID, out.Title, out.Body, out.Objection, ProposalComment(out)); err != nil {
		m.finishFailed(rc.RefinementID, err)
	}
}

// checkModel resolves the model of the blank-label check at call time, like
// the refine model, so a change applies to the next run.
func (m *Manager) checkModel(ctx context.Context) (string, error) {
	stored, err := m.st.RefineCheckModel(ctx)
	if err != nil {
		return "", err
	}
	return cmp.Or(stored, m.cfg.CheckModel, m.builtinCheckModel()), nil
}

// builtinCheckModel is the blank-check model when neither Preferences nor config
// names one. The built-in default is a Claude alias, so codex gets an empty
// model, which leaves the choice to Codex.
func (m *Manager) builtinCheckModel() string {
	if m.cfg.Backend == model.RefineBackendCodex {
		return ""
	}
	return model.DefaultCheckModel
}

// checkBlanks returns out.Body with the blank labels that cannot stand alone
// rewritten. Any failure, including Close cancelling the call, returns the body
// unchanged: the proposal is already good and must not be lost over a polish step.
func (m *Manager) checkBlanks(rc model.RefineContext, out Output) string {
	blanks := FindBlanks(out.Body)
	if len(blanks) == 0 || m.ctx.Err() != nil {
		return out.Body
	}
	mdl, err := m.checkModel(m.writeCtx)
	if err != nil {
		slog.Warn("refine blank check failed", "refinement", rc.RefinementID, "err", err)
		return out.Body
	}
	labels := make([]string, len(blanks))
	for i, b := range blanks {
		labels[i] = b.Label
	}
	rewrites, err := m.runner.CheckBlanks(m.ctx, CheckInput{
		Language: rc.Language, Title: out.Title, Body: out.Body, Model: mdl, Labels: labels,
	})
	if err != nil {
		slog.Warn("refine blank check failed", "refinement", rc.RefinementID, "model", mdl, "err", err)
		return out.Body
	}
	return ReplaceLabels(out.Body, blanks, rewrites)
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

// Status reports availability and the running refinements.
func (m *Manager) Status(ctx context.Context) (*model.RefineStatus, error) {
	running, err := m.st.ListRunningRefinements(ctx)
	if err != nil {
		return nil, err
	}
	if running == nil {
		running = []model.RunningRefinement{}
	}
	stored, err := m.st.RefineModel(ctx)
	if err != nil {
		return nil, err
	}
	s := &model.RefineStatus{
		Available: m.cfg.ClaudePath != "", DefaultLanguage: m.cfg.Language, Running: running,
		Model: nonEmpty(cmp.Or(stored, m.cfg.Model)),
	}
	if !s.Available {
		s.Reason = m.unavailable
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
	watch, err := m.st.PRWatchMinutes(ctx)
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
	autoResume, _, err := m.st.AgentAutoResume(ctx)
	if err != nil {
		return nil, err
	}
	cfg := m.cfg.AgentDefaults
	return &model.Settings{
		AgentAutoResume: autoResume, AgentAutoResumeDefault: m.cfg.AgentAutoResume,
		RefineModel: nonEmpty(stored), RefineModelDefault: nonEmpty(m.cfg.Model), PRWatchMinutes: watch,
		RefineCheckModel: nonEmpty(storedCheck), RefineCheckModelDefault: cmp.Or(m.cfg.CheckModel, m.builtinCheckModel()),
		RefineAutoStartDelay:        storedDelay,
		RefineAutoStartDelayDefault: model.FormatRefineAutoStartDelay(cmp.Or(m.cfg.AutoStartDelay, model.DefaultRefineAutoStartDelay)),
		RefineAutoStartLimit:        storedLimit,
		RefineAutoStartLimitDefault: cmp.Or(m.cfg.AutoStartLimit, model.DefaultRefineAutoStartLimit),
		AgentModel:                  nonEmpty(agent.Model), AgentModelDefault: nonEmpty(cfg.Model),
		AgentEffort: nonEmpty(agent.Effort), AgentEffortDefault: nonEmpty(cfg.Effort),
		AgentMode: nonEmpty(agent.Mode), AgentModeDefault: nonEmpty(cfg.Mode),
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
	agent, err := model.AgentDefaultsPatch{Model: in.AgentModel, Effort: in.AgentEffort, Mode: in.AgentMode}.Normalize()
	if err != nil {
		return nil, fmt.Errorf("%w: %v", store.ErrInvalid, err)
	}
	if refineModel != "" {
		if err := m.probe(ctx, refineModel); err != nil {
			return nil, err
		}
	}
	if checkModel != "" {
		if err := m.probe(ctx, checkModel); err != nil {
			return nil, err
		}
	}
	if agent.Model != nil && *agent.Model != "" {
		stored, err := m.st.AgentDefaults(ctx)
		if err != nil {
			return nil, err
		}
		if *agent.Model != stored.Model {
			if err := m.probe(ctx, *agent.Model); err != nil {
				return nil, err
			}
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
	if in.PRWatchMinutes != nil {
		if err := m.st.SetPRWatchMinutes(ctx, actor, *in.PRWatchMinutes); err != nil {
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

// probe checks that claude can use value, reporting a refusal as ErrInvalid
// with refine's reason.
func (m *Manager) probe(ctx context.Context, value string) error {
	if m.cfg.ClaudePath == "" {
		return m.unavailableError()
	}
	if err := m.runner.CheckModel(ctx, value); err != nil {
		var re *Error
		if errors.As(err, &re) {
			return fmt.Errorf("%w: %s", store.ErrInvalid, re.Reason)
		}
		return err
	}
	return nil
}

// Recover fails refinements left running by a previous server process.
func (m *Manager) Recover(ctx context.Context) error {
	comment := FailureComment(&Error{Kind: model.RefineErrorInterrupted, Reason: "The server restarted while refining."})
	n, err := m.st.InterruptRefinements(ctx, comment)
	if err != nil {
		return err
	}
	if n > 0 {
		slog.Info("interrupted refinements from a previous run", "count", n)
	}
	return nil
}

// Close cancels running refinements and waits for their goroutines.
func (m *Manager) Close() {
	m.mu.Lock()
	m.closed = true
	m.mu.Unlock()
	m.cancel()
	m.wg.Wait()
}
