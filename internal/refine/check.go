package refine

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"os"
	"text/template"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
)

// checkTimeout is fixed and separate from the refine timeout: the check is one
// short call with no tools.
const checkTimeout = 2 * time.Minute

// checkSchema asks for rewrites by 1-based index, so a label is never matched
// back by its text.
const checkSchema = `{"type":"object","properties":{"rewrites":{"type":"array","items":{"type":"object","properties":{"index":{"type":"integer"},"label":{"type":"string"}},"required":["index","label"]}}},"required":["rewrites"]}`

//go:embed check.tmpl
var checkTmpl string

// The task text reaches the template as data, never as template source.
var checkPromptTmpl = template.Must(template.New("check").
	Funcs(template.FuncMap{"inc": func(i int) int { return i + 1 }}).
	Parse(checkTmpl))

// CheckInput is what the blank-label check needs.
type CheckInput struct {
	Language, Title, Body, Model string
	Labels                       []string
}

func checkPrompt(in CheckInput) (string, error) {
	var buf bytes.Buffer
	if err := checkPromptTmpl.Execute(&buf, in); err != nil {
		return "", err
	}
	return buf.String(), nil
}

// checkArgv grants no tools and keeps refine's confinement; the call only
// rewrites text it is given.
func (r ClaudeRunner) checkArgv(model string) []string {
	return r.checkArgvWithSchema(model, checkSchema)
}

func (r ClaudeRunner) checkArgvWithSchema(model, schema string) []string {
	return []string{
		"-p", "--output-format", "json",
		"--json-schema", schema,
		"--restricted", "--safe-mode",
		"--tools", "",
		"--strict-mcp-config", "--mcp-config", `{"mcpServers":{}}`,
		"--permission-mode", "dontAsk", "--permission-prompts", "none",
		"--no-session-persistence", "--disable-slash-commands",
		"--model", model,
	}
}

// CheckBlanks asks claude, in an empty temporary directory, to rewrite the
// labels that cannot stand alone. The result maps a 1-based label number to
// its rewrite. The returned error is always an *Error.
func (r ClaudeRunner) CheckBlanks(ctx context.Context, in CheckInput) (map[int]string, error) {
	text, err := checkPrompt(in)
	if err != nil {
		return nil, &Error{Kind: model.RefineErrorOther, Reason: reasonOther, Detail: err.Error()}
	}
	dir, err := os.MkdirTemp("", "milepost-check-")
	if err != nil {
		return nil, &Error{Kind: model.RefineErrorOther, Reason: reasonOther, Detail: err.Error()}
	}
	defer func() { _ = os.RemoveAll(dir) }()
	p, err := r.exec(ctx, r.checkArgv(in.Model), text, dir, checkTimeout, cancelledRefine)
	if err != nil {
		return nil, err
	}
	if e := classify(p.exit, p.stdout, p.stderr, p.timedOut, checkTimeout, refineModelReason(in.Model)); e != nil {
		return nil, e
	}
	return parseCheckResult(p.stdout)
}

func parseCheckResult(stdout []byte) (map[int]string, error) {
	invalid := &Error{Kind: model.RefineErrorInvalidOutput, Reason: reasonInvalidOutput}
	var res resultJSON
	if err := json.Unmarshal(stdout, &res); err != nil || res.StructuredOutput == nil {
		return nil, invalid
	}
	return parseRewrites(*res.StructuredOutput)
}

// parseRewrites reads the rewrites object the check schema asks for.
func parseRewrites(raw json.RawMessage) (map[int]string, error) {
	invalid := &Error{Kind: model.RefineErrorInvalidOutput, Reason: reasonInvalidOutput}
	var out struct {
		Rewrites []struct {
			Index *int   `json:"index"`
			Label string `json:"label"`
		} `json:"rewrites"`
	}
	if err := json.Unmarshal(raw, &out); err != nil || out.Rewrites == nil {
		return nil, invalid
	}
	m := make(map[int]string, len(out.Rewrites))
	repeated := map[int]bool{}
	for _, rw := range out.Rewrites {
		if rw.Index == nil {
			return nil, invalid
		}
		if _, dup := m[*rw.Index]; dup {
			repeated[*rw.Index] = true
		}
		m[*rw.Index] = rw.Label
	}
	// Which of two answers for one label is meant is unknowable, so none is used.
	for i := range repeated {
		delete(m, i)
	}
	return m, nil
}
