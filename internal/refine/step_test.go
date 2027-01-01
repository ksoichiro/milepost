package refine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
)

// stepRunner answers every kind at once and keeps what it was asked.
type stepRunner struct {
	Runner
	err  error
	in   any
	dir  string
	wait bool
}

func (r *stepRunner) saw(ctx context.Context, in any) error {
	r.in = in
	if r.wait {
		<-ctx.Done()
		return &Error{Kind: model.RefineErrorOther, Reason: "killed"}
	}
	return r.err
}

func (r *stepRunner) Run(ctx context.Context, in Input, dir string) (Output, error) {
	r.dir = dir
	if w := openRunLog(ctx); w != nil {
		_, _ = io.WriteString(w, "line\n")
	}
	return Output{Title: "T", Body: "B", Label: "bug", Objection: &model.Objection{Reason: "no"}, ModelInfo: "m"}, r.saw(ctx, in)
}

func (r *stepRunner) CheckBlanks(ctx context.Context, in CheckInput) (map[int]string, error) {
	return map[int]string{2: "two"}, r.saw(ctx, in)
}
func (r *stepRunner) CheckModel(ctx context.Context, mdl string) error { return r.saw(ctx, mdl) }
func (r *stepRunner) ClassifyDifficulty(ctx context.Context, in Input, _ string) (string, error) {
	return "simple", r.saw(ctx, in)
}
func (r *stepRunner) Analyze(ctx context.Context, in AnalyzeInput) ([]Suggestion, error) {
	return []Suggestion{{Text: "t", Rationale: "r"}}, r.saw(ctx, in)
}
func (r *stepRunner) Relate(ctx context.Context, in RelateInput) ([]RelatedCandidate, error) {
	return []RelatedCandidate{{ID: "A-1", Kind: "related", Reason: "r"}}, r.saw(ctx, in)
}
func (r *stepRunner) Translate(ctx context.Context, in TranslateInput) (*Translation, error) {
	return &Translation{Query: "q", Remainder: "rest"}, r.saw(ctx, in)
}
func (r *stepRunner) Judge(ctx context.Context, in JudgeInput) ([]JudgeMatch, error) {
	return []JudgeMatch{{ID: "A-1", Reason: "r"}}, r.saw(ctx, in)
}
func (r *stepRunner) SortRead(ctx context.Context, in SortReadInput) (SortReadOutput, error) {
	return SortReadOutput{Opened: true, Text: "page"}, r.saw(ctx, in)
}
func (r *stepRunner) Sort(ctx context.Context, in SortStepInput) (SortOutput, error) {
	return SortOutput{Decision: model.SortStay, Reason: "r"}, r.saw(ctx, in)
}

func stepExecutor(r Runner, tools ...string) *Executor {
	return &Executor{
		Backend:   func(string, time.Duration) (Runner, error) { return r, nil },
		Workspace: &fakeWorkspace{dir: "/snap", calls: make(chan string, 9)}, ReadTools: tools,
	}
}

func stepJob(t *testing.T, kind string, p model.RunnerAIPayload, input any) model.RunnerClaimedJob {
	t.Helper()
	if input != nil {
		b, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		p.Input = b
	}
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	return model.RunnerClaimedJob{ID: "j", Kind: kind, RepoPath: "/repo", Payload: b}
}

func stepDo(t *testing.T, e *Executor, job model.RunnerClaimedJob, images ImageSource) stepReply {
	t.Helper()
	b, err := e.Do(t.Context(), job, io.Discard, images)
	if err != nil {
		t.Fatal(err)
	}
	var out stepReply
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// Every input must arrive as the server wrote it: a field that JSON leaves out
// would change the prompt without an error.
func TestExecutorInputsSurvive(t *testing.T) {
	scan := model.ScanTask{DisplayID: "A-1", Title: "t"}
	for kind, in := range map[string]any{
		model.RunnerJobAIBlanks:    CheckInput{Language: "Japanese", Title: "t", Body: "b", Model: "m", Labels: []string{"x"}},
		model.RunnerJobAIAnalyze:   AnalyzeInput{Language: "Japanese", ProjectName: "p", Model: "m", OwnerInstructions: "o", Approved: []string{"a"}, Rejected: []model.RejectedSuggestion{{Text: "no"}}, Refinements: []model.AnalysisRefinement{{}}},
		model.RunnerJobAIRelate:    RelateInput{Language: "Japanese", ProjectName: "p", Model: "m", Scan: model.ScanInput{Subject: scan, Others: []model.ScanTask{scan}}},
		model.RunnerJobAITranslate: TranslateInput{Language: "Japanese", ProjectName: "p", Model: "m", Text: "x"},
		model.RunnerJobAIJudge:     JudgeInput{Language: "Japanese", ProjectName: "p", Model: "m", Text: "x", Remainder: "y", Candidates: []model.ScanTask{scan}},
	} {
		r := &stepRunner{}
		out := stepDo(t, stepExecutor(r), stepJob(t, kind, model.RunnerAIPayload{Backend: "claude"}, in), nil)
		if out.Error != nil || len(out.Output) == 0 {
			t.Errorf("%s: %+v", kind, out)
		}
		if !reflect.DeepEqual(r.in, in) {
			t.Errorf("%s: input = %+v, want %+v", kind, r.in, in)
		}
	}
}

// JobTypes is written by hand, so what step really reads and returns is
// compared with it: internal/compat would otherwise guard the wrong types.
func TestJobTypesAreWhatStepUses(t *testing.T) {
	c := model.PackRefineContext(model.RefineContext{})
	e := stepExecutor(&stepRunner{})
	for kind, types := range JobTypes() {
		p := model.RunnerAIPayload{Backend: "claude", Context: &c, Input: json.RawMessage(`{}`)}
		out, err := e.step(t.Context(), &stepRunner{}, model.RunnerClaimedJob{Kind: kind, RepoPath: "/repo"}, p, io.Discard, nil)
		if err != nil || reflect.TypeOf(out) != types.Output {
			t.Errorf("%s: output is %T, %v, JobTypes says %v", kind, out, err, types.Output)
		}
		// JSON of the wrong type makes the decoder name the type it wanted.
		p.Input = json.RawMessage(`"x"`)
		_, err = e.step(t.Context(), &stepRunner{}, model.RunnerClaimedJob{Kind: kind, RepoPath: "/repo"}, p, io.Discard, nil)
		var input reflect.Type
		if te := (*json.UnmarshalTypeError)(nil); errors.As(err, &te) {
			input = te.Type
		}
		if input != types.Input {
			t.Errorf("%s: input is %v, JobTypes says %v", kind, input, types.Input)
		}
	}
}

func TestExecutorRefine(t *testing.T) {
	r := &stepRunner{}
	rc := model.RefineContext{TaskID: "tid", DisplayID: "A-1", Title: "t", RepoPath: "/server", Attached: map[string]model.RefineImage{"i1": {}, "i2": {}}}
	c := model.PackRefineContext(rc)
	job := stepJob(t, model.RunnerJobAIRefine, model.RunnerAIPayload{Backend: "claude", Model: "opus", Context: &c}, nil)
	var log bytes.Buffer
	b, err := stepExecutor(r).Do(t.Context(), job, &log, func(_ context.Context, id string) (model.RefineImage, error) {
		if id == "i2" {
			return model.RefineImage{}, errors.New("gone")
		}
		return model.RefineImage{MediaType: "image/png", Data: []byte("x")}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var out struct{ Output refineStep }
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	if o := out.Output; o.Images != 1 || o.Output.Title != "T" || o.Output.Label != "bug" || o.Output.Objection == nil || o.Output.ModelInfo != "m" {
		t.Errorf("output = %+v", o)
	}
	in := r.in.(Input)
	if in.TaskID != "tid" || in.Model != "opus" || in.RepoPath != "/repo" || r.dir != "/snap" || len(in.Attached) != 1 || string(in.Attached["i1"].Data) != "x" {
		t.Errorf("input = %+v in %q", in, r.dir)
	}
	if log.String() != "line\n" {
		t.Errorf("log = %q", log.String())
	}
}

func TestExecutorRepoProblems(t *testing.T) {
	c := model.PackRefineContext(model.RefineContext{})
	job := stepJob(t, model.RunnerJobAIRefine, model.RunnerAIPayload{Backend: "claude", Context: &c}, nil)
	e := stepExecutor(&stepRunner{})
	e.Workspace.(*fakeWorkspace).checkErr = errors.New("stat")
	if out := stepDo(t, e, job, nil); out.Error == nil || out.Error.Kind != model.RefineErrorRepoMissing {
		t.Errorf("a missing repository: %+v", out.Error)
	}
	job.RepoPath = ""
	if _, err := e.Do(t.Context(), job, io.Discard, nil); err == nil || !strings.Contains(err.Error(), "no path") {
		t.Errorf("no path: %v", err)
	}
}

func TestExecutorErrors(t *testing.T) {
	job := stepJob(t, model.RunnerJobAIModel, model.RunnerAIPayload{Backend: "claude", Model: "m"}, nil)
	// A classified failure is a result, so the server sees its kind.
	r := &stepRunner{err: &Error{Kind: model.RefineErrorAuth, Reason: "Not signed in.", Detail: "d"}}
	if out := stepDo(t, stepExecutor(r), job, nil); out.Error == nil || *out.Error != (stepError{Kind: model.RefineErrorAuth, Reason: "Not signed in.", Detail: "d"}) {
		t.Errorf("reply = %+v", out.Error)
	}
	// A run that was cut off is not a failed one.
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := stepExecutor(&stepRunner{wait: true}).Do(ctx, job, io.Discard, nil); !errors.Is(err, context.Canceled) {
		t.Errorf("cut off: %v", err)
	}
	job.Kind = "ai.later"
	if _, err := stepExecutor(&stepRunner{}).Do(t.Context(), job, io.Discard, nil); err == nil || !strings.Contains(err.Error(), "update milepost") {
		t.Errorf("unknown kind: %v", err)
	}
	job.Kind = model.RunnerJobAIDifficulty
	if _, err := stepExecutor(&stepRunner{}).Do(t.Context(), job, io.Discard, nil); err == nil {
		t.Error("a job without its task was run")
	}
	e := stepExecutor(nil)
	e.Backend = func(string, time.Duration) (Runner, error) { return nil, errors.New("codex was not found") }
	if _, err := e.Do(t.Context(), job, io.Discard, nil); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Errorf("no CLI: %v", err)
	}
	// A backend without a step says so instead of failing the job.
	c := model.PackRefineContext(model.RefineContext{})
	for _, kind := range []string{model.RunnerJobAIDifficulty, model.RunnerJobAIAnalyze, model.RunnerJobAIRelate, model.RunnerJobAITranslate, model.RunnerJobAISort} {
		job := stepJob(t, kind, model.RunnerAIPayload{Backend: "claude", Context: &c}, struct{}{})
		if out := stepDo(t, stepExecutor(newFakeRunner()), job, nil); out.Error == nil || !strings.Contains(out.Error.Reason, "cannot") {
			t.Errorf("%s: %+v", kind, out.Error)
		}
	}
}

// The machine's own settings decide what the read step may open.
func TestExecutorSortRead(t *testing.T) {
	c := model.PackRefineContext(model.RefineContext{Title: "https://example.com"})
	job := stepJob(t, model.RunnerJobAISortRead, model.RunnerAIPayload{Backend: "claude", Context: &c}, sortStep{Language: "Japanese"})
	r := &stepRunner{}
	var got sortReadStep
	if err := json.Unmarshal(stepDo(t, stepExecutor(r), job, nil).Output, &got); err != nil || !got.Unavailable || r.in != nil {
		t.Errorf("without tools: %+v, %v, asked %v", got, err, r.in)
	}
	got = sortReadStep{}
	tool := "WebFetch(domain:example.com)"
	if err := json.Unmarshal(stepDo(t, stepExecutor(r, tool), job, nil).Output, &got); err != nil || got.Unavailable || !got.Opened || got.Text != "page" {
		t.Errorf("with tools: %+v, %v", got, err)
	}
	if in := r.in.(SortReadInput); in.Language != "Japanese" || in.Task.Title != "https://example.com" || !reflect.DeepEqual(in.Tools, []string{tool}) {
		t.Errorf("input = %+v", in)
	}
	job = stepJob(t, model.RunnerJobAISort, model.RunnerAIPayload{Backend: "claude", Model: "m", Context: &c},
		sortStep{Language: "Japanese", ReadState: "done", ReadText: "page", Projects: []model.SortProject{{}}})
	stepDo(t, stepExecutor(r), job, nil)
	if in := r.in.(SortStepInput); in.Model != "m" || in.ReadState != "done" || in.ReadText != "page" || len(in.Projects) != 1 {
		t.Errorf("sort input = %+v", in)
	}
}
