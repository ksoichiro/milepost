package refine

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"text/template"
	"time"

	"github.com/ksoichiro/milepost/internal/agent/stream"
	"github.com/ksoichiro/milepost/internal/model"
)

// sortTimeout bounds each step of a sort. Like the relation scan it is fixed:
// the sort step has no tools, and the read step only opens a few links.
const sortTimeout = 5 * time.Minute

const (
	sortReadSchema      = `{"type":"object","properties":{"opened":{"type":"boolean"},"text":{"type":"string"}},"required":["opened","text"]}`
	codexSortReadSchema = `{"type":"object","properties":{"opened":{"type":"boolean"},"text":{"type":"string"}},"required":["opened","text"],"additionalProperties":false}`
	sortSchema          = `{"type":"object","properties":{"decision":{"type":"string","enum":["move","stay"]},"project":{"type":["string","null"]},"candidates":{"type":"array","items":{"type":"object","properties":{"project":{"type":"string"},"reason":{"type":"string"}},"required":["project","reason"]}},"reason":{"type":"string"},"title":{"type":"string"},"body":{"type":"string"}},"required":["decision","candidates","reason","title","body"]}`
	codexSortSchema     = `{"type":"object","properties":{"decision":{"type":"string","enum":["move","stay"]},"project":{"type":["string","null"]},"candidates":{"type":"array","items":{"type":"object","properties":{"project":{"type":"string"},"reason":{"type":"string"}},"required":["project","reason"],"additionalProperties":false}},"reason":{"type":"string"},"title":{"type":"string"},"body":{"type":"string"}},"required":["decision","project","candidates","reason","title","body"],"additionalProperties":false}`
)

const (
	cancelledSort        = "The sort was cancelled."
	structuredOutputTool = "StructuredOutput"
	// SortGuardCommand is the hidden milepost command the claude read step runs as
	// its PreToolUse hook.
	SortGuardCommand = "sort-guard"
)

var (
	//go:embed sort_read.tmpl
	sortReadTmpl string
	//go:embed sort.tmpl
	sortTmpl string

	sortReadPromptTmpl = template.Must(template.New("sort_read").Parse(sortReadTmpl))
	sortPromptTmpl     = template.Must(template.New("sort").Parse(sortTmpl))
)

// forbiddenReadTools are never granted to the read step, whatever read_tools
// says: they reach the server's files or run commands (inbox design 6.1).
var forbiddenReadTools = []string{"Read", "Grep", "Glob", "Write", "Edit", "MultiEdit", "NotebookEdit", "Bash", "PowerShell"}

// ReadToolName is the tool a read_tools entry names: the part before a rule
// in parentheses, as in WebFetch(domain:example.com).
func ReadToolName(entry string) string {
	name, _, _ := strings.Cut(strings.TrimSpace(entry), "(")
	return strings.TrimSpace(name)
}

// CleanReadTools drops empty and repeated entries and those naming a tool
// the read step must never get. It returns the kept entries and the dropped
// forbidden ones, so the caller can warn about them.
func CleanReadTools(entries []string) (kept, dropped []string) {
	for _, e := range entries {
		e = strings.TrimSpace(e)
		if e == "" || slices.Contains(kept, e) {
			continue
		}
		if slices.Contains(forbiddenReadTools, ReadToolName(e)) {
			dropped = append(dropped, e)
			continue
		}
		kept = append(kept, e)
	}
	return kept, dropped
}

var urlRe = regexp.MustCompile(`https?://[^\s<>()\[\]"']+`)

// HasURL reports whether the task's title, body or comments hold a link.
func HasURL(t model.RefineContext) bool {
	if urlRe.MatchString(t.Title) || urlRe.MatchString(t.Body) {
		return true
	}
	for _, c := range t.Comments {
		if urlRe.MatchString(c.Body) {
			return true
		}
	}
	return false
}

// SortReadInput is what the read step needs.
type SortReadInput struct {
	Language, Model string
	Task            model.RefineContext
	// Tools are the read_tools entries for claude. Codex ignores them.
	Tools []string
}

// SortReadOutput is what the read step found.
type SortReadOutput struct {
	Opened bool
	Text   string
}

// SortStepInput is what the sort step needs.
type SortStepInput struct {
	Language, Model string
	Task            model.RefineContext
	ReadState       string
	ReadText        string
	Projects        []model.SortProject
}

// SortOutput is the sort step's decision and rewrite.
type SortOutput struct {
	Decision, Project string
	Candidates        []model.SortCandidate
	Reason            string
	Title, Body       string
}

// Sorter is implemented by the runners that can sort inbox tasks. The
// returned errors are always an *Error.
type Sorter interface {
	SortRead(ctx context.Context, in SortReadInput) (SortReadOutput, error)
	Sort(ctx context.Context, in SortStepInput) (SortOutput, error)
}

var (
	_ Sorter = ClaudeRunner{}
	_ Sorter = CodexRunner{}
)

// closingSortRe matches the closing tag in any case or spacing, so task or
// page text cannot end the untrusted block early.
var closingSortRe = regexp.MustCompile(`(?i)</\s*sort_data\s*>`)

func cleanSort(s string) string { return closingSortRe.ReplaceAllString(s, "<\\/sort_data>") }

func cleanSortTask(t model.RefineContext) model.RefineContext {
	t.Title, t.Body = cleanSort(t.Title), cleanSort(stripOriginalFold(t.Body))
	cs := make([]model.RefineComment, len(t.Comments))
	for i, c := range t.Comments {
		c.Body = cleanSort(c.Body)
		cs[i] = c
	}
	t.Comments = cs
	return t
}

func sortReadPrompt(in SortReadInput) (string, error) {
	task := cleanSortTask(in.Task)
	comments, _ := newestComments(task)
	var buf bytes.Buffer
	err := sortReadPromptTmpl.Execute(&buf, struct {
		Language string
		Task     model.RefineContext
		Comments []promptComment
	}{in.Language, task, comments})
	return buf.String(), err
}

type sortData struct {
	Language      string
	Task          model.RefineContext
	Comments      []promptComment
	BodyImageNote string
	ReadState     string
	ReadText      string
	HasURL        bool
	Projects      []model.SortProject
	MaxCandidates int
}

// sortPrompt renders the sort step's prompt. With attach, the images the run
// carries are numbered in the text as Refine numbers them, and their ids are
// returned in that order.
func sortPrompt(in SortStepInput, attach bool) (string, []string, error) {
	task := cleanSortTask(in.Task)
	d := sortData{
		Language: in.Language, Task: task, ReadState: in.ReadState, ReadText: cleanSort(in.ReadText),
		HasURL: HasURL(in.Task), MaxCandidates: model.MaxSortCandidates,
	}
	for _, p := range in.Projects {
		p.Name, p.Description, p.Instructions = cleanSort(p.Name), cleanSort(p.Description), cleanSort(p.Instructions)
		titles := make([]string, len(p.Titles))
		for i, t := range p.Titles {
			titles[i] = cleanSort(truncateUTF8(t, model.RefineMaxRelatedTitle))
		}
		p.Titles = titles
		d.Projects = append(d.Projects, p)
	}
	d.Comments, _ = newestComments(task)
	var ids []string
	note := func(subject string, total int, want []string) string {
		var shown []string
		if attach {
			for _, id := range want {
				if _, ok := in.Task.Attached[id]; ok {
					shown = append(shown, id)
				}
			}
		}
		from := len(ids) + 1
		ids = append(ids, shown...)
		return imageNote(subject, len(shown), total-len(shown), from)
	}
	d.BodyImageNote = note("The body", task.Images, task.ImageIDs)
	for i := range d.Comments {
		d.Comments[i].ImageNote = note("This comment", d.Comments[i].Images, d.Comments[i].ids)
	}
	var buf bytes.Buffer
	if err := sortPromptTmpl.Execute(&buf, d); err != nil {
		return "", nil, err
	}
	return buf.String(), ids, nil
}

// shellQuote quotes s for /bin/sh, which runs hook commands.
func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// guardSettings is the --settings value of the claude read step: a
// PreToolUse hook that denies every call read_tools does not grant. Without
// --restricted the owner's user settings load (they enable the MCP servers
// the step needs), and their allow rules would widen what the step may call.
// A hook denial wins over any allow rule.
func guardSettings(guardPath string, tools []string) string {
	cmd := shellQuote(guardPath) + " " + SortGuardCommand
	for _, t := range tools {
		cmd += " --allow " + shellQuote(t)
	}
	b, _ := json.Marshal(map[string]any{"hooks": map[string]any{"PreToolUse": []any{
		map[string]any{"matcher": "*", "hooks": []any{map[string]any{"type": "command", "command": cmd}}},
	}}})
	return string(b)
}

// sortReadArgv is pinned by a test. The step needs the owner's MCP servers,
// which --restricted, --safe-mode and --strict-mcp-config all keep out (see
// the inbox sorting plan), so it runs without them. What it may call is
// bounded instead by --tools for the built-in tools, --allowedTools with
// dontAsk, and the guard hook, all from the read_tools entries.
func (r ClaudeRunner) sortReadArgv(name string, tools []string) []string {
	var names []string
	for _, t := range tools {
		if n := ReadToolName(t); !slices.Contains(names, n) {
			names = append(names, n)
		}
	}
	args := []string{
		"-p", "--output-format", "json",
		"--json-schema", sortReadSchema,
		"--settings", guardSettings(r.GuardPath, tools),
		"--tools", strings.Join(names, ","),
		"--allowedTools", strings.Join(tools, ","),
		"--permission-mode", "dontAsk", "--permission-prompts", "none",
		"--no-session-persistence", "--disable-slash-commands",
	}
	if name != "" {
		args = append(args, "--model", name)
	}
	return args
}

// sortArgv grants no tools and keeps Refine's confinement, like the relation
// scan: the sort step only reads the text it is given.
func (r ClaudeRunner) sortArgv(name string) []string {
	args := []string{
		"-p", "--output-format", "json",
		"--json-schema", sortSchema,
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

// sortArgvImages is sortArgv for a run that sends images, as argvImages is
// for Refine.
func (r ClaudeRunner) sortArgvImages(name string) []string {
	return append([]string{"-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose"}, r.sortArgv(name)[3:]...)
}

func tempDir(prefix string) (string, func(), error) {
	dir, err := os.MkdirTemp("", prefix)
	if err != nil {
		return "", nil, &Error{Kind: model.RefineErrorOther, Reason: reasonOther, Detail: err.Error()}
	}
	return dir, func() { _ = os.RemoveAll(dir) }, nil
}

// SortRead opens the task's links with the read_tools, in an empty temporary
// directory. The returned error is always an *Error.
func (r ClaudeRunner) SortRead(ctx context.Context, in SortReadInput) (SortReadOutput, error) {
	if r.GuardPath == "" {
		return SortReadOutput{}, &Error{Kind: model.RefineErrorOther, Reason: "The read step has no tool guard, so it did not run."}
	}
	tools, _ := CleanReadTools(in.Tools)
	if len(tools) == 0 {
		return SortReadOutput{}, &Error{Kind: model.RefineErrorOther, Reason: "No read tools are set."}
	}
	text, err := sortReadPrompt(in)
	if err != nil {
		return SortReadOutput{}, &Error{Kind: model.RefineErrorOther, Reason: reasonOther, Detail: err.Error()}
	}
	dir, done, err := tempDir("milepost-sort-read-")
	if err != nil {
		return SortReadOutput{}, err
	}
	defer done()
	p, err := r.exec(ctx, r.sortReadArgv(in.Model, tools), text, dir, sortTimeout, cancelledSort)
	if err != nil {
		return SortReadOutput{}, err
	}
	if e := classify(p.exit, p.stdout, p.stderr, p.timedOut, sortTimeout, refineModelReason(in.Model)); e != nil {
		return SortReadOutput{}, e
	}
	var res resultJSON
	if err := json.Unmarshal(p.stdout, &res); err != nil || res.StructuredOutput == nil {
		return SortReadOutput{}, &Error{Kind: model.RefineErrorInvalidOutput, Reason: reasonInvalidOutput}
	}
	return parseSortRead(*res.StructuredOutput)
}

// Sort decides where the task goes, with no tools, in an empty temporary
// directory. The returned error is always an *Error.
func (r ClaudeRunner) Sort(ctx context.Context, in SortStepInput) (SortOutput, error) {
	text, ids, err := sortPrompt(in, true)
	if err != nil {
		return SortOutput{}, &Error{Kind: model.RefineErrorOther, Reason: reasonOther, Detail: err.Error()}
	}
	args, stdin, stdout := r.sortArgv(in.Model), text, outCapture(&capBuffer{})
	if len(ids) > 0 {
		refs := make([]stream.ImageRef, len(ids))
		for i, id := range ids {
			refs[i] = stream.ImageRef{ID: id, MediaType: in.Task.Attached[id].MediaType}
		}
		line, err := stream.InlineImages(stream.UserMessageWithImages(text, refs), func(id string) ([]byte, string, error) {
			im := in.Task.Attached[id]
			return im.Data, im.MediaType, nil
		})
		if err != nil {
			return SortOutput{}, &Error{Kind: model.RefineErrorOther, Reason: reasonOther, Detail: err.Error()}
		}
		args, stdin, stdout = r.sortArgvImages(in.Model), string(line)+"\n", &resultCapture{}
	}
	dir, done, err := tempDir("milepost-sort-")
	if err != nil {
		return SortOutput{}, err
	}
	defer done()
	p, err := execBinary(ctx, r.Path, "claude", args, stdin, dir, sortTimeout, cancelledSort, stdout)
	if err != nil {
		return SortOutput{}, err
	}
	if e := classify(p.exit, p.stdout, p.stderr, p.timedOut, sortTimeout, refineModelReason(in.Model)); e != nil {
		return SortOutput{}, e
	}
	var res resultJSON
	if err := json.Unmarshal(p.stdout, &res); err != nil || res.StructuredOutput == nil {
		return SortOutput{}, &Error{Kind: model.RefineErrorInvalidOutput, Reason: reasonInvalidOutput}
	}
	return parseSort(*res.StructuredOutput)
}

// SortRead opens the task's links with the owner's whole Codex configuration
// (its MCP servers and network access), still in the read-only sandbox. The
// manager calls it only when [sort] codex_read is on. The returned error is
// always an *Error.
func (r CodexRunner) SortRead(ctx context.Context, in SortReadInput) (SortReadOutput, error) {
	text, err := sortReadPrompt(in)
	if err != nil {
		return SortReadOutput{}, &Error{Kind: model.RefineErrorOther, Reason: reasonOther, Detail: err.Error()}
	}
	dir, done, err := tempDir("milepost-sort-read-")
	if err != nil {
		return SortReadOutput{}, err
	}
	defer done()
	msg, err := r.execOpt(ctx, true, in.Model, dir, codexSortReadSchema, text, sortTimeout, cancelledSort, codexModelReason(in.Model))
	if err != nil {
		return SortReadOutput{}, err
	}
	return parseSortRead(msg)
}

// Sort decides where the task goes in an empty temporary directory, with the
// owner's Codex configuration kept out as for Refine. The returned error is
// always an *Error.
func (r CodexRunner) Sort(ctx context.Context, in SortStepInput) (SortOutput, error) {
	text, _, err := sortPrompt(in, false)
	if err != nil {
		return SortOutput{}, &Error{Kind: model.RefineErrorOther, Reason: reasonOther, Detail: err.Error()}
	}
	dir, done, err := tempDir("milepost-sort-")
	if err != nil {
		return SortOutput{}, err
	}
	defer done()
	msg, err := r.exec(ctx, in.Model, dir, codexSortSchema, text, sortTimeout, cancelledSort, codexModelReason(in.Model))
	if err != nil {
		return SortOutput{}, err
	}
	return parseSort(msg)
}

func parseSortRead(raw json.RawMessage) (SortReadOutput, error) {
	var out struct {
		Opened *bool   `json:"opened"`
		Text   *string `json:"text"`
	}
	if err := json.Unmarshal(raw, &out); err != nil || out.Opened == nil || out.Text == nil {
		return SortReadOutput{}, &Error{Kind: model.RefineErrorInvalidOutput, Reason: reasonInvalidOutput}
	}
	return SortReadOutput{Opened: *out.Opened, Text: strings.TrimSpace(*out.Text)}, nil
}

// parseSort reads the decision the sort schema asks for. A rewrite without a
// title or body is unusable, so it fails the run. Anything but a move is a
// stay; the store checks the project names.
func parseSort(raw json.RawMessage) (SortOutput, error) {
	var out struct {
		Decision   string                `json:"decision"`
		Project    *string               `json:"project"`
		Candidates []model.SortCandidate `json:"candidates"`
		Reason     string                `json:"reason"`
		Title      string                `json:"title"`
		Body       string                `json:"body"`
	}
	if err := json.Unmarshal(raw, &out); err != nil || strings.TrimSpace(out.Title) == "" || strings.TrimSpace(out.Body) == "" {
		return SortOutput{}, &Error{Kind: model.RefineErrorInvalidOutput, Reason: reasonInvalidOutput}
	}
	res := SortOutput{Decision: model.SortStay, Candidates: out.Candidates, Reason: strings.TrimSpace(out.Reason),
		Title: strings.TrimSpace(out.Title), Body: strings.TrimSpace(out.Body)}
	if out.Decision == model.SortMove && out.Project != nil {
		res.Decision, res.Project = model.SortMove, strings.TrimSpace(*out.Project)
	}
	return res, nil
}

// GuardDecision is the sort-guard hook's verdict on one tool call: "" allows
// it to go on to the normal permission check, anything else is the reason it
// is denied. A call is allowed only when an entry names its tool. For
// WebFetch, entries with domain: rules also bound the host, so the owner's
// own broader allow rules cannot send the step elsewhere.
func GuardDecision(allowed []string, toolName string, input json.RawMessage) string {
	// claude returns the --json-schema result through this tool. It only
	// carries the answer back and has no effect, so it is never denied.
	if toolName == structuredOutputTool {
		return ""
	}
	var rules []string
	for _, e := range allowed {
		if ReadToolName(e) != toolName {
			continue
		}
		_, rule, ok := strings.Cut(strings.TrimSpace(e), "(")
		if !ok {
			return ""
		}
		rules = append(rules, strings.TrimSuffix(rule, ")"))
	}
	if rules == nil {
		return fmt.Sprintf("%s is not in [sort] read_tools", toolName)
	}
	if toolName != "WebFetch" {
		return ""
	}
	var in struct {
		URL string `json:"url"`
	}
	_ = json.Unmarshal(input, &in)
	host := urlHost(in.URL)
	for _, r := range rules {
		d, ok := strings.CutPrefix(r, "domain:")
		if !ok || (host != "" && strings.EqualFold(host, strings.TrimSpace(d))) {
			return ""
		}
	}
	return fmt.Sprintf("WebFetch of %q is outside the domains in [sort] read_tools", in.URL)
}

func urlHost(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return ""
	}
	return u.Hostname()
}
