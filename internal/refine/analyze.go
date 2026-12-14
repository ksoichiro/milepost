package refine

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"os"
	"strings"
	"text/template"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
)

// analysisTimeout is fixed and separate from the refine timeout: the analysis
// is one call with no tools, but it reads a long list.
const analysisTimeout = 5 * time.Minute

const (
	analyzeSchema      = `{"type":"object","properties":{"suggestions":{"type":"array","items":{"type":"object","properties":{"text":{"type":"string"},"rationale":{"type":"string"}},"required":["text","rationale"]}}},"required":["suggestions"]}`
	codexAnalyzeSchema = `{"type":"object","properties":{"suggestions":{"type":"array","items":{"type":"object","properties":{"text":{"type":"string"},"rationale":{"type":"string"}},"required":["text","rationale"],"additionalProperties":false}}},"required":["suggestions"],"additionalProperties":false}`
)

//go:embed analyze.tmpl
var analyzeTmpl string

// The refinements reach the template as data, never as template source.
var analyzePromptTmpl = template.Must(template.New("analyze").Parse(analyzeTmpl))

// AnalyzeInput is what the analysis prompt needs.
type AnalyzeInput struct {
	Language, ProjectName, Model string
	// OwnerInstructions is the project's refine_instructions and Approved the
	// suggestions already approved, both shown so they are not proposed again.
	OwnerInstructions string
	Approved          []string
	// Rejected are suggestions the owner turned down, with the reason if given.
	Rejected    []model.RejectedSuggestion
	Refinements []model.AnalysisRefinement
}

// Suggestion is one proposed instruction.
type Suggestion struct {
	Text, Rationale string
}

// Analyzer is implemented by the runners that can analyse past blanks. It is
// separate from Runner so a backend without it fails an analysis with a clear
// message and the other runners stay as they are. The returned error is always
// an *Error.
type Analyzer interface {
	Analyze(ctx context.Context, in AnalyzeInput) ([]Suggestion, error)
}

var (
	_ Analyzer = ClaudeRunner{}
	_ Analyzer = CodexRunner{}
)

type analyzeData struct {
	AnalyzeInput
	MaxSuggestions int
	Blanks         int
	// Policy is askPolicy, the built-in rules the refine step always follows.
	Policy string
}

// closingTag is neutralised in the data so a label cannot end the untrusted
// block early.
const closingTag = "</analysis_data>"

func analyzePrompt(in AnalyzeInput) (string, error) {
	d := analyzeData{AnalyzeInput: in, MaxSuggestions: model.MaxAnalysisSuggestions, Policy: askPolicy}
	d.Refinements = make([]model.AnalysisRefinement, len(in.Refinements))
	clean := func(s string) string { return strings.ReplaceAll(s, closingTag, "<\\/analysis_data>") }
	for i, r := range in.Refinements {
		r.Title = clean(r.Title)
		r.Blanks = make([]model.AnalysisBlank, len(in.Refinements[i].Blanks))
		for j, b := range in.Refinements[i].Blanks {
			b.Label, b.Answer = clean(b.Label), clean(b.Answer)
			r.Blanks[j] = b
		}
		d.Blanks += len(r.Blanks)
		d.Refinements[i] = r
	}
	d.Rejected = make([]model.RejectedSuggestion, len(in.Rejected))
	for i, r := range in.Rejected {
		d.Rejected[i] = model.RejectedSuggestion{
			Text:   strings.ReplaceAll(r.Text, "</rejected_rules>", "<\\/rejected_rules>"),
			Reason: strings.ReplaceAll(r.Reason, "</rejected_rules>", "<\\/rejected_rules>"),
		}
	}
	var buf bytes.Buffer
	if err := analyzePromptTmpl.Execute(&buf, d); err != nil {
		return "", err
	}
	return buf.String(), nil
}

// analyzeArgv grants no tools and keeps refine's confinement; the call only
// reads the text it is given.
func (r ClaudeRunner) analyzeArgv(name string) []string {
	args := []string{
		"-p", "--output-format", "json",
		"--json-schema", analyzeSchema,
		"--restricted", "--safe-mode",
		"--tools", "",
		"--strict-mcp-config", "--mcp-config", `{"mcpServers":{}}`,
		"--permission-mode", "dontAsk", "--permission-prompts", "none",
		"--no-session-persistence", "--disable-slash-commands",
	}
	if name != "" {
		args = append(args, "--model", name)
	}
	return args
}

// Analyze asks claude, in an empty temporary directory, for instructions that
// would stop the questions in.Refinements repeat. The returned error is always
// an *Error.
func (r ClaudeRunner) Analyze(ctx context.Context, in AnalyzeInput) ([]Suggestion, error) {
	text, err := analyzePrompt(in)
	if err != nil {
		return nil, &Error{Kind: model.RefineErrorOther, Reason: reasonOther, Detail: err.Error()}
	}
	dir, err := os.MkdirTemp("", "milepost-analyze-")
	if err != nil {
		return nil, &Error{Kind: model.RefineErrorOther, Reason: reasonOther, Detail: err.Error()}
	}
	defer func() { _ = os.RemoveAll(dir) }()
	p, err := r.exec(ctx, r.analyzeArgv(in.Model), text, dir, analysisTimeout, cancelledAnalysis)
	if err != nil {
		return nil, err
	}
	if e := classify(p.exit, p.stdout, p.stderr, p.timedOut, analysisTimeout, refineModelReason(in.Model)); e != nil {
		return nil, e
	}
	var res resultJSON
	if err := json.Unmarshal(p.stdout, &res); err != nil || res.StructuredOutput == nil {
		return nil, &Error{Kind: model.RefineErrorInvalidOutput, Reason: reasonInvalidOutput}
	}
	return parseSuggestions(*res.StructuredOutput)
}

// Analyze asks codex, in an empty temporary directory, for instructions that
// would stop the questions in.Refinements repeat. The returned error is always
// an *Error.
func (r CodexRunner) Analyze(ctx context.Context, in AnalyzeInput) ([]Suggestion, error) {
	text, err := analyzePrompt(in)
	if err != nil {
		return nil, &Error{Kind: model.RefineErrorOther, Reason: reasonOther, Detail: err.Error()}
	}
	dir, err := os.MkdirTemp("", "milepost-analyze-")
	if err != nil {
		return nil, &Error{Kind: model.RefineErrorOther, Reason: reasonOther, Detail: err.Error()}
	}
	defer func() { _ = os.RemoveAll(dir) }()
	msg, err := r.exec(ctx, in.Model, dir, codexAnalyzeSchema, text, analysisTimeout, cancelledAnalysis, codexModelReason(in.Model))
	if err != nil {
		return nil, err
	}
	return parseSuggestions(msg)
}

const cancelledAnalysis = "Analysis was cancelled."

// parseSuggestions reads the suggestions object the analysis schema asks for.
// Entries without text are dropped.
func parseSuggestions(raw json.RawMessage) ([]Suggestion, error) {
	var out struct {
		Suggestions []struct {
			Text      string `json:"text"`
			Rationale string `json:"rationale"`
		} `json:"suggestions"`
	}
	if err := json.Unmarshal(raw, &out); err != nil || out.Suggestions == nil {
		return nil, &Error{Kind: model.RefineErrorInvalidOutput, Reason: reasonInvalidOutput}
	}
	res := []Suggestion{}
	for _, s := range out.Suggestions {
		if text := strings.TrimSpace(s.Text); text != "" {
			res = append(res, Suggestion{Text: text, Rationale: strings.TrimSpace(s.Rationale)})
		}
	}
	return res, nil
}
