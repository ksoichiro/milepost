package refine

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"os"
	"text/template"

	"github.com/ksoichiro/milepost/internal/model"
)

const difficultySchema = `{"type":"object","properties":{"difficulty":{"type":"string","enum":["simple","design"]}},"required":["difficulty"],"additionalProperties":false}`

//go:embed difficulty.tmpl
var difficultyTemplate string

var difficultyTmpl = template.Must(template.New("difficulty").Parse(difficultyTemplate))

func difficultyPrompt(in model.RefineContext) (string, error) {
	data, err := json.Marshal(struct {
		Title    string                `json:"title"`
		Body     string                `json:"body"`
		Comments []model.RefineComment `json:"comments"`
	}{in.Title, in.Body, in.Comments})
	if err != nil {
		return "", err
	}
	var buf bytes.Buffer
	if err := difficultyTmpl.Execute(&buf, string(data)); err != nil {
		return "", err
	}
	return buf.String(), nil
}

func parseDifficulty(raw json.RawMessage) (string, error) {
	var out struct {
		Difficulty string `json:"difficulty"`
	}
	if json.Unmarshal(raw, &out) != nil || (out.Difficulty != "simple" && out.Difficulty != "design") {
		return "", &Error{Kind: model.RefineErrorInvalidOutput, Reason: reasonInvalidOutput}
	}
	return out.Difficulty, nil
}

func (r ClaudeRunner) ClassifyDifficulty(ctx context.Context, in Input, checkModel string) (string, error) {
	prompt, err := difficultyPrompt(in)
	if err != nil {
		return "", err
	}
	dir, err := os.MkdirTemp("", "milepost-difficulty-")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	args := r.checkArgvWithSchema(checkModel, difficultySchema)
	p, err := r.exec(ctx, args, prompt, dir, checkTimeout, cancelledRefine)
	if err != nil {
		return "", err
	}
	if e := classify(p.exit, p.stdout, p.stderr, p.timedOut, checkTimeout, refineModelReason(checkModel)); e != nil {
		return "", e
	}
	var result resultJSON
	if json.Unmarshal(p.stdout, &result) != nil || result.StructuredOutput == nil {
		return "", &Error{Kind: model.RefineErrorInvalidOutput, Reason: reasonInvalidOutput}
	}
	return parseDifficulty(*result.StructuredOutput)
}

func (r CodexRunner) ClassifyDifficulty(ctx context.Context, in Input, checkModel string) (string, error) {
	prompt, err := difficultyPrompt(in)
	if err != nil {
		return "", err
	}
	dir, err := os.MkdirTemp("", "milepost-difficulty-")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	result, err := r.exec(ctx, checkModel, dir, difficultySchema, prompt, checkTimeout, cancelledRefine, codexModelReason(checkModel))
	if err != nil {
		return "", err
	}
	return parseDifficulty(result)
}
