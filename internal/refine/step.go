package refine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"reflect"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/runner"
)

// This file is the runner's side of the ai.* jobs: each job is one call of a
// Runner, with typed input the server sent. The prompt and the command line
// are made here, on the machine that runs the CLI.

// stepError is an *Error on its way back to the server.
type stepError struct {
	Kind   model.RefineErrorKind `json:"kind"`
	Reason string                `json:"reason"`
	Detail string                `json:"detail,omitempty"`
}

// stepReply is the result of an ai.* job. A failure of the CLI is a result
// too, so its kind reaches the server.
type stepReply struct {
	Error  *stepError      `json:"error,omitempty"`
	Output json.RawMessage `json:"output,omitempty"`
}

// refineStep is the output of ai.refine.
type refineStep struct {
	Output Output `json:"output"`
	// Warning says that the repository could not be read as it should be.
	Warning string `json:"warning,omitempty"`
	// Checked says which commit was read.
	Checked string `json:"checked,omitempty"`
	// Images is how many of the attached images could not be shown.
	Images int `json:"images,omitempty"`
}

// sortStep is the input of ai.sort_read and ai.sort besides the task.
type sortStep struct {
	Language  string              `json:"language"`
	ReadState string              `json:"read_state,omitempty"`
	ReadText  string              `json:"read_text,omitempty"`
	Projects  []model.SortProject `json:"projects,omitempty"`
}

// sortReadStep is the output of ai.sort_read.
type sortReadStep struct {
	// Unavailable means that the machine is not set up to open links.
	Unavailable bool   `json:"unavailable,omitempty"`
	Opened      bool   `json:"opened,omitempty"`
	Text        string `json:"text,omitempty"`
}

// JobTypes returns the types of every ai.* job. Input and Output are what step
// reads and returns for the kind.
func JobTypes() map[string]runner.JobTypes {
	out := map[string]runner.JobTypes{}
	add := func(kind string, input, output reflect.Type) {
		out[kind] = runner.JobTypes{
			Payload: reflect.TypeFor[model.RunnerAIPayload](), Input: input,
			Result: reflect.TypeFor[stepReply](), Output: output,
		}
	}
	add(model.RunnerJobAIRefine, nil, reflect.TypeFor[refineStep]())
	add(model.RunnerJobAIDifficulty, nil, reflect.TypeFor[string]())
	add(model.RunnerJobAIBlanks, reflect.TypeFor[CheckInput](), reflect.TypeFor[map[int]string]())
	add(model.RunnerJobAIModel, nil, reflect.TypeFor[struct{}]())
	add(model.RunnerJobAIAnalyze, reflect.TypeFor[AnalyzeInput](), reflect.TypeFor[[]Suggestion]())
	add(model.RunnerJobAIRelate, reflect.TypeFor[RelateInput](), reflect.TypeFor[[]RelatedCandidate]())
	add(model.RunnerJobAITranslate, reflect.TypeFor[TranslateInput](), reflect.TypeFor[*Translation]())
	add(model.RunnerJobAIJudge, reflect.TypeFor[JudgeInput](), reflect.TypeFor[[]JudgeMatch]())
	add(model.RunnerJobAISortRead, reflect.TypeFor[sortStep](), reflect.TypeFor[sortReadStep]())
	add(model.RunnerJobAISort, reflect.TypeFor[sortStep](), reflect.TypeFor[SortOutput]())
	return out
}

// ImageSource reads an attached image of the job.
type ImageSource func(ctx context.Context, id string) (model.RefineImage, error)

// Executor runs the ai.* jobs on the machine it is on.
type Executor struct {
	// Backend returns the runner of claude or codex, with the time a run may
	// take, or an error when the CLI is not on this machine.
	Backend func(name string, timeout time.Duration) (Runner, error)
	// Workspace takes the snapshots; nil means this machine.
	Workspace Workspace
	// ReadTools and CodexRead are this machine's own settings of the read step
	// of an inbox sort. The server does not choose what a machine may open.
	ReadTools []string
	CodexRead bool
}

// NewExecutor returns an Executor that takes snapshots on this machine.
func NewExecutor(backend func(string, time.Duration) (Runner, error), readTools []string, codexRead bool) *Executor {
	return &Executor{Backend: backend, Workspace: &localWorkspace{}, ReadTools: readTools, CodexRead: codexRead}
}

// canReadLinks reports whether a backend may open links: claude with read
// tools set, codex when the owner trusts its configuration (inbox design 6.1).
func canReadLinks(name string, tools []string, codexRead bool) bool {
	if name == model.RefineBackendCodex {
		return codexRead
	}
	kept, _ := CleanReadTools(tools)
	return len(kept) > 0
}

// Do runs an ai.* job. A failure of the CLI is part of the result; an error
// means that the job was cut off or could not be understood.
func (e *Executor) Do(ctx context.Context, job model.RunnerClaimedJob, log io.Writer, images ImageSource) (json.RawMessage, error) {
	var p model.RunnerAIPayload
	if err := json.Unmarshal(job.Payload, &p); err != nil {
		return nil, fmt.Errorf("read the job's payload: %w", err)
	}
	r, err := e.Backend(p.Backend, time.Duration(p.TimeoutMS)*time.Millisecond)
	if err != nil {
		return nil, err
	}
	out, err := e.step(ctx, r, job, p, log, images)
	if ctx.Err() != nil {
		// A CLI that was cut off looks like a failed one.
		return nil, ctx.Err()
	}
	var reply stepReply
	if err != nil {
		var re *Error
		if !errors.As(err, &re) {
			return nil, err
		}
		reply.Error = &stepError{Kind: re.Kind, Reason: re.Reason, Detail: re.Detail}
	} else if reply.Output, err = json.Marshal(out); err != nil {
		return nil, err
	}
	return json.Marshal(reply)
}

func (e *Executor) step(ctx context.Context, r Runner, job model.RunnerClaimedJob, p model.RunnerAIPayload, log io.Writer, images ImageSource) (any, error) {
	var rc model.RefineContext
	switch job.Kind {
	case model.RunnerJobAIRefine, model.RunnerJobAIDifficulty, model.RunnerJobAISortRead, model.RunnerJobAISort:
		if p.Context == nil {
			return nil, errors.New("the job has no task")
		}
		rc = p.Context.Unpack()
		rc.Model = p.Model
		if job.RepoPath != "" {
			rc.RepoPath = job.RepoPath
		}
	}
	switch job.Kind {
	case model.RunnerJobAIRefine:
		return e.refine(ctx, r, job.RepoPath, rc, p.Context.AttachedIDs, log, images)
	case model.RunnerJobAIDifficulty:
		c, ok := r.(difficultyClassifier)
		if !ok {
			return nil, unsupported(p.Backend, "judge the difficulty of a task")
		}
		return c.ClassifyDifficulty(ctx, rc, p.Model)
	case model.RunnerJobAIBlanks:
		return withInput(p, func(in CheckInput) (map[int]string, error) { return r.CheckBlanks(ctx, in) })
	case model.RunnerJobAIModel:
		return struct{}{}, r.CheckModel(ctx, p.Model)
	case model.RunnerJobAIAnalyze:
		a, ok := r.(Analyzer)
		if !ok {
			return nil, unsupported(p.Backend, "analyse questions")
		}
		return withInput(p, func(in AnalyzeInput) ([]Suggestion, error) { return a.Analyze(ctx, in) })
	case model.RunnerJobAIRelate:
		a, ok := r.(Relater)
		if !ok {
			return nil, unsupported(p.Backend, "scan relations")
		}
		return withInput(p, func(in RelateInput) ([]RelatedCandidate, error) { return a.Relate(ctx, in) })
	case model.RunnerJobAITranslate, model.RunnerJobAIJudge:
		s, ok := r.(Searcher)
		if !ok {
			return nil, unsupported(p.Backend, "run an AI search")
		}
		if job.Kind == model.RunnerJobAITranslate {
			return withInput(p, func(in TranslateInput) (*Translation, error) { return s.Translate(ctx, in) })
		}
		return withInput(p, func(in JudgeInput) ([]JudgeMatch, error) { return s.Judge(ctx, in) })
	case model.RunnerJobAISortRead, model.RunnerJobAISort:
		s, ok := r.(Sorter)
		if !ok {
			return nil, unsupported(p.Backend, "sort tasks")
		}
		return withInput(p, func(in sortStep) (any, error) {
			if job.Kind == model.RunnerJobAISort {
				rc.Attached, _ = loadImages(ctx, p.Context.AttachedIDs, images)
				return s.Sort(ctx, SortStepInput{Language: in.Language, Model: p.Model, Task: rc, ReadState: in.ReadState, ReadText: in.ReadText, Projects: in.Projects})
			}
			if !canReadLinks(p.Backend, e.ReadTools, e.CodexRead) {
				return sortReadStep{Unavailable: true}, nil
			}
			out, err := s.SortRead(ctx, SortReadInput{Language: in.Language, Model: p.Model, Task: rc, Tools: e.ReadTools})
			return sortReadStep{Opened: out.Opened, Text: out.Text}, err
		})
	}
	return nil, fmt.Errorf("this runner does not know the operation %q, update milepost on it", job.Kind)
}

func unsupported(backend, what string) *Error {
	return &Error{Kind: model.RefineErrorOther, Reason: "The " + backendLabel(backend) + " backend cannot " + what + "."}
}

func withInput[In, Out any](p model.RunnerAIPayload, call func(In) (Out, error)) (any, error) {
	var in In
	if err := json.Unmarshal(p.Input, &in); err != nil {
		return nil, fmt.Errorf("read the job's input: %w", err)
	}
	return call(in)
}

// refine reads the project's default branch in a temporary directory, as the
// server does for its own runs.
func (e *Executor) refine(ctx context.Context, r Runner, repo string, rc model.RefineContext, ids []string, log io.Writer, images ImageSource) (any, error) {
	if repo == "" {
		return nil, errors.New("this runner has no path to the repository")
	}
	if err := e.Workspace.CheckRepo(ctx, repo); err != nil {
		return nil, &Error{Kind: model.RefineErrorRepoMissing, Reason: "Repository path " + repo + " does not exist.", Detail: err.Error()}
	}
	snap := e.Workspace.Snapshot(ctx, repo)
	defer snap.Close()
	var failed int
	rc.Attached, failed = loadImages(ctx, ids, images)
	out, err := r.Run(withRunLogWriter(ctx, log), rc, snap.Dir)
	return refineStep{Output: out, Warning: snap.Warning, Checked: snap.Checked(), Images: failed}, err
}

// loadImages reads the images a run shows. A missing one must not cost the
// owner the run.
func loadImages(ctx context.Context, ids []string, images ImageSource) (out map[string]model.RefineImage, failed int) {
	out = map[string]model.RefineImage{}
	for _, id := range ids {
		if images == nil {
			failed++
			continue
		}
		im, err := images(ctx, id)
		if err != nil {
			slog.Warn("refine image not loaded", "image", id, "err", err)
			failed++
			continue
		}
		out[id] = im
	}
	return out, failed
}
