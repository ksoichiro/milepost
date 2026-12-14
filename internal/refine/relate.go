package refine

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"os"
	"regexp"
	"strings"
	"text/template"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
)

// relateTimeout is fixed and separate from the refine timeout: one call with no
// tools, but it reads the whole project.
const relateTimeout = 5 * time.Minute

const (
	relateSchema      = `{"type":"object","properties":{"candidates":{"type":"array","items":{"type":"object","properties":{"id":{"type":"string"},"kind":{"type":"string","enum":["related","duplicates","duplicated_by"]},"reason":{"type":"string"}},"required":["id","kind","reason"]}}},"required":["candidates"]}`
	codexRelateSchema = `{"type":"object","properties":{"candidates":{"type":"array","items":{"type":"object","properties":{"id":{"type":"string"},"kind":{"type":"string","enum":["related","duplicates","duplicated_by"]},"reason":{"type":"string"}},"required":["id","kind","reason"],"additionalProperties":false}}},"required":["candidates"],"additionalProperties":false}`
)

//go:embed relate.tmpl
var relateTmpl string

// The task text reaches the template as data, never as template source.
var relatePromptTmpl = template.Must(template.New("relate").Parse(relateTmpl))

// RelateInput is what the relation scan prompt needs.
type RelateInput struct {
	Language, ProjectName, Model string
	Scan                         model.ScanInput
}

// RelatedCandidate is one task the model found. Kind is related, duplicates or
// duplicated_by, seen from the subject task.
type RelatedCandidate struct {
	ID, Kind, Reason string
}

// Relater is implemented by the runners that can compare a task with the rest
// of its project. It is separate from Runner so a backend without it fails a
// scan with a clear message. The returned error is always an *Error.
type Relater interface {
	Relate(ctx context.Context, in RelateInput) ([]RelatedCandidate, error)
}

var (
	_ Relater = ClaudeRunner{}
	_ Relater = CodexRunner{}
)

type relateData struct {
	RelateInput
	Subject       model.ScanTask
	Others        []model.ScanTask
	MaxCandidates int
}

// closingScanRe matches the closing tag in any case or spacing. It is neutralised in the data so task text cannot end the
// untrusted block early.
var closingScanRe = regexp.MustCompile(`(?i)</\s*scan_data\s*>`)

func relatePrompt(in RelateInput) (string, error) {
	clean := func(s string) string { return closingScanRe.ReplaceAllString(s, "<\\/scan_data>") }
	cleanTask := func(t model.ScanTask) model.ScanTask {
		t.Title, t.Body, t.Status = clean(t.Title), clean(t.Body), clean(t.Status)
		cs := make([]string, len(t.Comments))
		for i, c := range t.Comments {
			cs[i] = clean(c)
		}
		t.Comments = cs
		return t
	}
	d := relateData{RelateInput: in, Subject: cleanTask(in.Scan.Subject), MaxCandidates: model.MaxRelationCandidates}
	for _, o := range in.Scan.Others {
		d.Others = append(d.Others, cleanTask(o))
	}
	var buf bytes.Buffer
	if err := relatePromptTmpl.Execute(&buf, d); err != nil {
		return "", err
	}
	return buf.String(), nil
}

// relateArgv grants no tools and keeps refine's confinement; the call only
// reads the text it is given.
func (r ClaudeRunner) relateArgv(name string) []string {
	args := []string{
		"-p", "--output-format", "json",
		"--json-schema", relateSchema,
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

// Relate asks claude, in an empty temporary directory, which tasks of the
// project duplicate or relate to the subject. The returned error is always an
// *Error.
func (r ClaudeRunner) Relate(ctx context.Context, in RelateInput) ([]RelatedCandidate, error) {
	text, err := relatePrompt(in)
	if err != nil {
		return nil, &Error{Kind: model.RefineErrorOther, Reason: reasonOther, Detail: err.Error()}
	}
	dir, err := os.MkdirTemp("", "milepost-relate-")
	if err != nil {
		return nil, &Error{Kind: model.RefineErrorOther, Reason: reasonOther, Detail: err.Error()}
	}
	defer func() { _ = os.RemoveAll(dir) }()
	p, err := r.exec(ctx, r.relateArgv(in.Model), text, dir, relateTimeout, cancelledRelate)
	if err != nil {
		return nil, err
	}
	if e := classify(p.exit, p.stdout, p.stderr, p.timedOut, relateTimeout, refineModelReason(in.Model)); e != nil {
		return nil, e
	}
	var res resultJSON
	if err := json.Unmarshal(p.stdout, &res); err != nil || res.StructuredOutput == nil {
		return nil, &Error{Kind: model.RefineErrorInvalidOutput, Reason: reasonInvalidOutput}
	}
	return parseRelated(*res.StructuredOutput)
}

// Relate asks codex, in an empty temporary directory, which tasks of the
// project duplicate or relate to the subject. The returned error is always an
// *Error.
func (r CodexRunner) Relate(ctx context.Context, in RelateInput) ([]RelatedCandidate, error) {
	text, err := relatePrompt(in)
	if err != nil {
		return nil, &Error{Kind: model.RefineErrorOther, Reason: reasonOther, Detail: err.Error()}
	}
	dir, err := os.MkdirTemp("", "milepost-relate-")
	if err != nil {
		return nil, &Error{Kind: model.RefineErrorOther, Reason: reasonOther, Detail: err.Error()}
	}
	defer func() { _ = os.RemoveAll(dir) }()
	msg, err := r.exec(ctx, in.Model, dir, codexRelateSchema, text, relateTimeout, cancelledRelate, codexModelReason(in.Model))
	if err != nil {
		return nil, err
	}
	return parseRelated(msg)
}

const cancelledRelate = "The relation scan was cancelled."

// parseRelated reads the candidates object the scan schema asks for. Entries
// without an ID are dropped.
func parseRelated(raw json.RawMessage) ([]RelatedCandidate, error) {
	var out struct {
		Candidates []struct {
			ID     string `json:"id"`
			Kind   string `json:"kind"`
			Reason string `json:"reason"`
		} `json:"candidates"`
	}
	if err := json.Unmarshal(raw, &out); err != nil || out.Candidates == nil {
		return nil, &Error{Kind: model.RefineErrorInvalidOutput, Reason: reasonInvalidOutput}
	}
	res := []RelatedCandidate{}
	for _, c := range out.Candidates {
		if id := strings.TrimSpace(c.ID); id != "" {
			res = append(res, RelatedCandidate{ID: id, Kind: strings.TrimSpace(c.Kind), Reason: strings.TrimSpace(c.Reason)})
		}
	}
	return res, nil
}
