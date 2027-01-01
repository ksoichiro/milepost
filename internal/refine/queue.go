package refine

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/oklog/ulid/v2"

	"github.com/ksoichiro/milepost/internal/model"
)

// This file is the server's side of the ai.* jobs. A project with a runner
// list, and the work of no project when a default list is set, go through the
// job queue. The orchestration stays the same: queueRunner is a Runner whose
// calls are jobs, and work is what the orchestration keeps about them. A nil
// *work is the direct path, where the CLI runs in this process.

// ErrNoRunner is the ErrUnavailable of work whose runner list has no machine
// for it now. Work of another project may still run.
var ErrNoRunner = errors.New("no runner")

type noRunnerError string

func (e noRunnerError) Error() string { return ErrUnavailable.Error() + ": " + string(e) }

func (e noRunnerError) Is(target error) bool {
	return target == ErrNoRunner || target == ErrUnavailable
}

// noCLIError is ErrNoRunner for work of the direct path: this server lacks the
// CLI, but projects with a runner list do not need it.
type noCLIError struct{ error }

func (e noCLIError) Unwrap() error { return e.error }

func (noCLIError) Is(target error) bool { return target == ErrNoRunner }

// errReadUnavailable means that the runner's machine may not open links.
var errReadUnavailable = errors.New("the runner is not set up to open links")

// shortWait bounds the wait for jobs somebody is waiting for in a request.
const shortWait = 2 * time.Minute

// workState is what a restarted server needs to go on with a piece of work.
type workState struct {
	ProjectID string `json:"project_id,omitempty"`
	// Round tells the runs of the same record apart (a sort that is retried).
	Round string `json:"round,omitempty"`
	// Attempt counts the backends tried. It is part of the keys of the jobs.
	Attempt int    `json:"attempt"`
	Backend string `json:"backend"`
	// Rest is null for work the owner started, which does not switch backends.
	Rest  []string `json:"rest"`
	Retry bool     `json:"retry,omitempty"`
	// Why is the failure that made the work move to Backend.
	Why model.RefineErrorKind `json:"why,omitempty"`
	// Task is the display ID of the task of a relation scan, Project the prefix
	// of the project of an analysis.
	Task    string `json:"task,omitempty"`
	Project string `json:"project,omitempty"`
	// Context is the task as it was when a refinement started.
	Context *model.RunnerTaskContext `json:"context,omitempty"`
}

// work is one refinement, analysis, scan, search or sort that runs through the
// queue. Its methods accept a nil receiver.
type work struct {
	m     *Manager
	key   string
	state workState
	// onRun is called when a runner first claims a job of the work.
	onRun func()

	mu       sync.Mutex
	claimed  bool
	canceled bool
	last     model.RunnerJob
	// refined is what the last ai.refine said besides its output.
	refined refineStep
}

// parked reports whether the server is stopping. The work then ends without a
// record and the next server goes on with it.
func (w *work) parked() bool { return w != nil && w.m.ctx.Err() != nil }

// isCanceled reports whether the owner canceled a job of the work.
func (w *work) isCanceled() bool {
	if w == nil {
		return false
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.canceled
}

// runner returns the ID of the runner that took the last job.
func (w *work) runner() string {
	if w == nil {
		return model.LocalRunnerID
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return cmp.Or(w.last.RunnerID, model.LocalRunnerID)
}

// lastRun returns how long the last job ran on its runner and where its log is.
func (w *work) lastRun() (elapsed time.Duration, logPath string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.last.ClaimedAt != nil && w.last.FinishedAt != nil {
		elapsed = w.last.FinishedAt.Sub(*w.last.ClaimedAt)
	}
	if w.m.cfg.LogDir != "" && w.last.Claims > 0 {
		logPath = filepath.Join(w.m.cfg.LogDir, "job-"+w.last.ID+"-"+strconv.Itoa(w.last.Claims)+".jsonl")
	}
	return elapsed, logPath
}

func (w *work) save(ctx context.Context) error {
	b, err := json.Marshal(w.state)
	if err != nil {
		return err
	}
	return w.m.st.SaveRunnerWork(ctx, model.RunnerWork{Key: w.key, State: b})
}

// switchTo records that the work goes on with another backend.
func (w *work) switchTo(ctx context.Context, name string, rest []string, why model.RefineErrorKind) error {
	if w == nil {
		return nil
	}
	w.state.Attempt++
	w.state.Why = why
	// Not nil even when nothing is left: that would mark a manual run.
	w.state.Backend, w.state.Rest = name, append([]string{}, rest...)
	return w.save(ctx)
}

// release forgets the work once its end is recorded. What still waits or runs
// is canceled.
func (w *work) release() {
	if w == nil || w.parked() {
		return
	}
	if err := w.m.st.FinishRunnerWork(w.m.writeCtx, w.key); err != nil {
		slog.Warn("could not release the runner jobs", "work", w.key, "err", err)
	}
}

func (w *work) backend(name string) *backend {
	return &backend{runner: &queueRunner{w: w, name: name}, path: "queue", queued: true}
}

func queueWorkKey(kind, id string) string { return kind + "/" + id }

// beginWork makes b, which pickOn returned, run its calls as jobs of a new
// piece of work and stores that work. It returns nil for the direct path.
func (m *Manager) beginWork(ctx context.Context, b *backend, kind, id string, state workState) (*work, error) {
	if !b.queued {
		return nil, nil
	}
	state.Attempt = 1
	w := &work{m: m, key: queueWorkKey(kind, id), state: state}
	b.runner = &queueRunner{w: w, name: state.Backend}
	if err := w.save(ctx); err != nil {
		return nil, fmt.Errorf("save the work for the runners: %w", err)
	}
	return w, nil
}

// pickOn is pick for work of a project, or of none when projectID is empty.
// With a runner list the work goes to the queue. Automatic work needs a runner
// that is online now, what the owner starts may wait for one.
func (m *Manager) pickOn(ctx context.Context, projectID, name, kind string, online bool) (*backend, string, error) {
	name = cmp.Or(name, m.defaultBackend)
	if !model.ValidRefineBackend(name) {
		return m.pick(name)
	}
	c, err := m.st.ChooseRunner(ctx, projectID, name, kind)
	if err != nil {
		return nil, "", err
	}
	if !c.Queued {
		b, name, err := m.pick(name)
		if errors.Is(err, ErrUnavailable) {
			err = noCLIError{err}
		}
		return b, name, err
	}
	if reason := refusal(c, online); reason != "" {
		return nil, "", noRunnerError(reason)
	}
	return &backend{path: "queue", queued: true, runnerID: c.RunnerID}, name, nil
}

// refusal says why work cannot go where the runner list sends it, or "".
func refusal(c model.RunnerChoice, online bool) string {
	switch {
	case c.RunnerID == "":
		return c.Reason + "."
	case online && !c.Online:
		return "The runner " + c.Name + " is offline."
	}
	return ""
}

// pickNext is pickOn for a run that switches to another backend. The run stays
// on the path it began on, even when the owner has set or cleared the list.
func (m *Manager) pickNext(ctx context.Context, w *work, kind, name string) (*backend, error) {
	if w == nil {
		b, _, err := m.pick(name)
		return b, err
	}
	b, _, err := m.pickOn(ctx, w.state.ProjectID, name, kind, true)
	if err != nil {
		return nil, err
	}
	next := w.backend(name)
	next.runnerID = b.runnerID
	return next, nil
}

// transientKind starts the job keys of calls that are not stored.
type transientKind string

const (
	transientBlanks     transientKind = "blanks"
	transientModelCheck transientKind = "modelcheck"
)

// transient returns a backend for a call that is not stored: what waits for it
// ends with the server. release cancels and forgets its jobs.
func (m *Manager) transient(name string, kind transientKind, projectID string) (b *backend, release func()) {
	w := &work{m: m, key: queueWorkKey(string(kind), ulid.Make().String()), state: workState{ProjectID: projectID, Attempt: 1, Backend: name}}
	return w.backend(name), func() {
		if err := m.st.ReleaseRunnerJobs(m.writeCtx, w.key+"/"); err != nil {
			slog.Warn("could not release the runner jobs", "work", w.key, "err", err)
		}
	}
}

// queueRunner is a Runner whose calls are jobs of the queue.
type queueRunner struct {
	w    *work
	name string
}

var (
	_ Runner               = (*queueRunner)(nil)
	_ difficultyClassifier = (*queueRunner)(nil)
	_ Searcher             = (*queueRunner)(nil)
	_ Analyzer             = (*queueRunner)(nil)
	_ Relater              = (*queueRunner)(nil)
	_ Sorter               = (*queueRunner)(nil)
)

// call runs one step as a job and reads its output into out. A step that has
// ended already, before a restart, answers from its job.
func (q *queueRunner) call(ctx context.Context, step, kind string, p model.RunnerAIPayload, input, out any) error {
	w := q.w
	p.Backend, p.TimeoutMS = q.name, w.m.cfg.Timeout.Milliseconds()
	if input != nil {
		b, err := json.Marshal(input)
		if err != nil {
			return err
		}
		p.Input = b
	}
	parts := []string{w.key, step, strconv.Itoa(w.state.Attempt)}
	if w.state.Round != "" {
		parts = slices.Insert(parts, 1, w.state.Round)
	}
	j, _, err := w.m.st.EnqueueRunnerJob(ctx, model.RunnerJobSpec{
		Key: strings.Join(parts, "/"), Kind: kind, Tool: q.name, ProjectID: w.state.ProjectID, Payload: p,
	})
	if err != nil {
		return err
	}
	if j, err = w.m.st.AwaitRunnerJob(ctx, j.ID, w.saw); err != nil {
		return err
	}
	switch j.State {
	case model.RunnerJobSucceeded:
	case model.RunnerJobCanceled:
		w.mu.Lock()
		w.canceled = true
		w.mu.Unlock()
		return &Error{Kind: model.RefineErrorCancelled, Reason: stoppedReason}
	default:
		return &Error{Kind: model.RefineErrorOther, Reason: strings.TrimSuffix(cmp.Or(j.Error, "The runner could not do the work"), ".") + "."}
	}
	var reply stepReply
	if err := json.Unmarshal(j.Result, &reply); err != nil {
		return &Error{Kind: model.RefineErrorOther, Reason: "The runner's answer could not be read.", Detail: err.Error()}
	}
	if e := reply.Error; e != nil {
		return &Error{Kind: e.Kind, Reason: onRunner(e.Kind, e.Reason, j), Detail: e.Detail}
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(reply.Output, out); err != nil {
		return &Error{Kind: model.RefineErrorOther, Reason: "The runner's answer could not be read.", Detail: err.Error()}
	}
	return nil
}

// onRunner names the machine a failure is about, when it is not the server.
func onRunner(kind model.RefineErrorKind, reason string, j *model.RunnerJob) string {
	if j.RunnerID == model.LocalRunnerID || j.Runner == "" {
		return reason
	}
	if kind == model.RefineErrorRepoMissing {
		return strings.TrimSuffix(reason, ".") + " on the runner " + j.Runner + "."
	}
	return strings.Replace(reason, "on the server machine", "on the runner "+j.Runner, 1)
}

// saw keeps what the queue says about the job the work waits for.
func (w *work) saw(j *model.RunnerJob) {
	w.mu.Lock()
	w.last = *j
	w.last.Result = nil
	first := j.Claims > 0 && !w.claimed
	w.claimed = w.claimed || first
	w.mu.Unlock()
	if first && w.onRun != nil {
		w.onRun()
	}
}

func taskPayload(rc model.RefineContext, mdl string) model.RunnerAIPayload {
	c := model.PackRefineContext(rc)
	return model.RunnerAIPayload{Model: mdl, Context: &c}
}

// Run ignores workDir: the runner takes its own snapshot. What the runner says
// about it is in w.refined.
func (q *queueRunner) Run(ctx context.Context, in Input, _ string) (Output, error) {
	var out refineStep
	err := q.call(ctx, "run", model.RunnerJobAIRefine, taskPayload(in, in.Model), nil, &out)
	q.w.refined = out
	return out.Output, err
}

func (q *queueRunner) ClassifyDifficulty(ctx context.Context, in Input, mdl string) (string, error) {
	var out string
	err := q.call(ctx, "difficulty", model.RunnerJobAIDifficulty, taskPayload(in, mdl), nil, &out)
	return out, err
}

func (q *queueRunner) CheckBlanks(ctx context.Context, in CheckInput) (map[int]string, error) {
	var out map[int]string
	err := q.call(ctx, "blanks", model.RunnerJobAIBlanks, model.RunnerAIPayload{Model: in.Model}, in, &out)
	return out, err
}

func (q *queueRunner) CheckModel(ctx context.Context, mdl string) error {
	return q.call(ctx, "model", model.RunnerJobAIModel, model.RunnerAIPayload{Model: mdl}, nil, nil)
}

func (q *queueRunner) Analyze(ctx context.Context, in AnalyzeInput) ([]Suggestion, error) {
	var out []Suggestion
	err := q.call(ctx, "analyze", model.RunnerJobAIAnalyze, model.RunnerAIPayload{Model: in.Model}, in, &out)
	return out, err
}

func (q *queueRunner) Relate(ctx context.Context, in RelateInput) ([]RelatedCandidate, error) {
	var out []RelatedCandidate
	err := q.call(ctx, "relate", model.RunnerJobAIRelate, model.RunnerAIPayload{Model: in.Model}, in, &out)
	return out, err
}

func (q *queueRunner) Translate(ctx context.Context, in TranslateInput) (*Translation, error) {
	out := &Translation{}
	if err := q.call(ctx, "translate", model.RunnerJobAITranslate, model.RunnerAIPayload{Model: in.Model}, in, out); err != nil {
		return nil, err
	}
	return out, nil
}

func (q *queueRunner) Judge(ctx context.Context, in JudgeInput) ([]JudgeMatch, error) {
	var out []JudgeMatch
	err := q.call(ctx, "judge", model.RunnerJobAIJudge, model.RunnerAIPayload{Model: in.Model}, in, &out)
	return out, err
}

func (q *queueRunner) SortRead(ctx context.Context, in SortReadInput) (SortReadOutput, error) {
	var out sortReadStep
	err := q.call(ctx, "read", model.RunnerJobAISortRead, taskPayload(in.Task, in.Model), sortStep{Language: in.Language}, &out)
	if err == nil && out.Unavailable {
		err = errReadUnavailable
	}
	return SortReadOutput{Opened: out.Opened, Text: out.Text}, err
}

func (q *queueRunner) Sort(ctx context.Context, in SortStepInput) (SortOutput, error) {
	var out SortOutput
	err := q.call(ctx, "sort", model.RunnerJobAISort, taskPayload(in.Task, in.Model),
		sortStep{Language: in.Language, ReadState: in.ReadState, ReadText: in.ReadText, Projects: in.Projects}, &out)
	return out, err
}

// resume goes on with the queued work of the previous server process. Steps
// that have ended answer from their jobs. Work whose record has ended is
// forgotten.
func (m *Manager) resume(ctx context.Context) error {
	// A server that was killed could not release these, and nobody waits for
	// their answers now.
	for _, k := range []transientKind{transientBlanks, transientModelCheck} {
		if err := m.st.ReleaseRunnerJobs(ctx, queueWorkKey(string(k), "")); err != nil {
			return err
		}
	}
	works, err := m.st.RunnerWorks(ctx)
	if err != nil {
		return err
	}
	for _, rw := range works {
		if rw.Running {
			err := m.resumeWork(ctx, rw)
			if err == nil {
				slog.Info("went on with work of the runners", "work", rw.Key)
				continue
			}
			slog.Warn("could not go on with work of the runners", "work", rw.Key, "err", err)
			m.failWork(rw, &Error{Kind: model.RefineErrorInterrupted, Reason: "The server restarted and could not go on.", Detail: err.Error()})
		}
		if err := m.st.FinishRunnerWork(ctx, rw.Key); err != nil {
			return err
		}
	}
	return nil
}

func (m *Manager) failWork(rw model.RunnerWork, e *Error) {
	kind, id, _ := strings.Cut(rw.Key, "/")
	switch kind {
	case model.RunnerWorkRefinement:
		m.fail(id, e)
	case model.RunnerWorkAnalysis:
		m.failAnalysis(id, e)
	case model.RunnerWorkScan:
		m.failRelationScan(id, e)
	case model.RunnerWorkSearch:
		m.failAISearch(id, e)
	case model.RunnerWorkSort:
		m.failSort(id, e)
	}
}

func (m *Manager) resumeWork(ctx context.Context, rw model.RunnerWork) error {
	w := &work{m: m, key: rw.Key}
	if err := json.Unmarshal(rw.State, &w.state); err != nil {
		return err
	}
	kind, id, _ := strings.Cut(rw.Key, "/")
	st := w.state
	b := w.backend(st.Backend)
	// start runs one record, under the lock every start takes.
	start := func(run func()) error {
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.closed {
			return fmt.Errorf("%w: refine is shutting down", ErrUnavailable)
		}
		m.wg.Add(1)
		run()
		return nil
	}
	// The state is saved before the record moves to the next backend, so a
	// server that stopped in between left the record behind.
	moved := rw.Backend != st.Backend
	switch kind {
	case model.RunnerWorkRefinement:
		if st.Context == nil {
			return errors.New("the work has no task")
		}
		rc := st.Context.Unpack()
		if moved {
			if err := m.st.SwitchRefinementBackend(ctx, id, st.Backend); err != nil {
				return err
			}
			m.noteSwitch(rc, rw.Backend, st.Backend, st.Why)
		}
		return start(func() { go m.run(m.track(id), rc, b, st.Backend, st.Rest, st.Retry, w) })
	case model.RunnerWorkAnalysis:
		a, err := m.st.GetRefineAnalysis(ctx, id)
		if err != nil {
			return err
		}
		p, err := m.st.GetProject(ctx, st.Project)
		if err != nil {
			return err
		}
		return start(func() { go m.runAnalysis(*a, *p, b, st.Backend, w) })
	case model.RunnerWorkScan:
		task, err := model.ParseDisplayID(st.Task)
		if err != nil {
			return err
		}
		return start(func() { go m.runRelationScan(model.RelationScan{ID: id}, task, b, st.Backend, w) })
	case model.RunnerWorkSearch:
		s, err := m.st.AISearch(ctx, id)
		if err != nil {
			return err
		}
		return start(func() { go m.runAISearch(*s, b, st.Backend, w) })
	case model.RunnerWorkSort:
		if moved {
			if err := m.st.SwitchInboxSortBackend(ctx, id, st.Backend); err != nil {
				return err
			}
			if in, err := m.st.InboxSortInput(ctx, id); err == nil {
				m.noteSwitch(in.Task, rw.Backend, st.Backend, st.Why)
			}
		}
		return start(func() { go m.runSort(model.InboxSort{ID: id}, b, st.Backend, st.Rest, w) })
	}
	return fmt.Errorf("unknown work %q", rw.Key)
}
