package refine

import (
	"bytes"
	"cmp"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"text/template"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/query"
	"github.com/ksoichiro/milepost/internal/store"
)

// The translate call reads only the condition and the project's names; the
// judge call reads up to the relation scan's budget of task text.
const (
	translateTimeout = 2 * time.Minute
	judgeTimeout     = 5 * time.Minute
)

const (
	translateSchema      = `{"type":"object","properties":{"query":{"type":"string"},"complete":{"type":"boolean"},"remainder":{"type":"string"}},"required":["query","complete","remainder"]}`
	codexTranslateSchema = `{"type":"object","properties":{"query":{"type":"string"},"complete":{"type":"boolean"},"remainder":{"type":"string"}},"required":["query","complete","remainder"],"additionalProperties":false}`
	judgeSchema          = `{"type":"object","properties":{"matches":{"type":"array","items":{"type":"object","properties":{"id":{"type":"string"},"reason":{"type":"string"}},"required":["id","reason"]}}},"required":["matches"]}`
	codexJudgeSchema     = `{"type":"object","properties":{"matches":{"type":"array","items":{"type":"object","properties":{"id":{"type":"string"},"reason":{"type":"string"}},"required":["id","reason"],"additionalProperties":false}}},"required":["matches"],"additionalProperties":false}`
)

var (
	//go:embed aisearch_translate.tmpl
	translateTmpl string
	//go:embed aisearch_judge.tmpl
	judgeTmpl string
)

var searchFuncs = template.FuncMap{"join": func(s []string) string {
	if len(s) == 0 {
		return "(none)"
	}
	return strings.Join(s, ", ")
}}

// The condition and the task text reach the templates as data, never as
// template source.
var (
	translatePromptTmpl = template.Must(template.New("translate").Funcs(searchFuncs).Parse(translateTmpl))
	judgePromptTmpl     = template.Must(template.New("judge").Funcs(searchFuncs).Parse(judgeTmpl))
)

// TranslateInput is what the translate step of an AI search needs.
type TranslateInput struct {
	Language, ProjectName, Model, Text string
	Vocabulary                         model.AISearchVocabulary
}

// Translation is the filter the model wrote for a condition.
type Translation struct {
	Query     string
	Complete  bool
	Remainder string
}

// JudgeInput is what the judge step of an AI search needs.
type JudgeInput struct {
	Language, ProjectName, Model, Text, Remainder string
	Candidates                                    []model.ScanTask
}

// JudgeMatch is one candidate the model picked.
type JudgeMatch struct {
	ID, Reason string
}

// Searcher is implemented by the runners that can run an AI search. It is
// separate from Runner so a backend without it fails a search with a clear
// message. The returned errors are always *Error.
type Searcher interface {
	Translate(ctx context.Context, in TranslateInput) (*Translation, error)
	Judge(ctx context.Context, in JudgeInput) ([]JudgeMatch, error)
}

var (
	_ Searcher = ClaudeRunner{}
	_ Searcher = CodexRunner{}
)

func cleanScan(s string) string { return closingScanRe.ReplaceAllString(s, "<\\/scan_data>") }

func translatePrompt(in TranslateInput) (string, error) {
	in.Text = cleanScan(in.Text)
	v := in.Vocabulary
	cleanAll := func(l []string) []string {
		out := make([]string, len(l))
		for i, s := range l {
			out[i] = cleanScan(s)
		}
		return out
	}
	in.Vocabulary = model.AISearchVocabulary{
		Statuses: cleanAll(v.Statuses), Types: cleanAll(v.Types),
		Labels: cleanAll(v.Labels), Milestones: cleanAll(v.Milestones),
	}
	var buf bytes.Buffer
	if err := translatePromptTmpl.Execute(&buf, in); err != nil {
		return "", err
	}
	return buf.String(), nil
}

type judgeData struct {
	JudgeInput
	MaxMatches int
}

func judgePrompt(in JudgeInput) (string, error) {
	in.Text, in.Remainder = cleanScan(in.Text), cleanScan(in.Remainder)
	cs := make([]model.ScanTask, len(in.Candidates))
	for i, t := range in.Candidates {
		t.Title, t.Body, t.Status = cleanScan(t.Title), cleanScan(t.Body), cleanScan(t.Status)
		labels := make([]string, len(t.Labels))
		for j, l := range t.Labels {
			labels[j] = cleanScan(l)
		}
		comments := make([]string, len(t.Comments))
		for j, c := range t.Comments {
			comments[j] = cleanScan(c)
		}
		t.Labels, t.Comments = labels, comments
		cs[i] = t
	}
	in.Candidates = cs
	var buf bytes.Buffer
	if err := judgePromptTmpl.Execute(&buf, judgeData{JudgeInput: in, MaxMatches: model.MaxAISearchMatches}); err != nil {
		return "", err
	}
	return buf.String(), nil
}

// searchArgv grants no tools and keeps refine's confinement, like the relation
// scan: the call only reads the text it is given.
func (r ClaudeRunner) searchArgv(schema, name string) []string {
	args := []string{
		"-p", "--output-format", "json",
		"--json-schema", schema,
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

const cancelledSearch = "The AI search was cancelled."

// claudeStructured runs one confined claude call in an empty temporary
// directory and returns its structured output.
func (r ClaudeRunner) claudeStructured(ctx context.Context, schema, modelName, text string, timeout time.Duration) (json.RawMessage, error) {
	dir, err := os.MkdirTemp("", "milepost-search-")
	if err != nil {
		return nil, &Error{Kind: model.RefineErrorOther, Reason: reasonOther, Detail: err.Error()}
	}
	defer func() { _ = os.RemoveAll(dir) }()
	p, err := r.exec(ctx, r.searchArgv(schema, modelName), text, dir, timeout, cancelledSearch)
	if err != nil {
		return nil, err
	}
	if e := classify(p.exit, p.stdout, p.stderr, p.timedOut, timeout, refineModelReason(modelName)); e != nil {
		return nil, e
	}
	var res resultJSON
	if err := json.Unmarshal(p.stdout, &res); err != nil || res.StructuredOutput == nil {
		return nil, &Error{Kind: model.RefineErrorInvalidOutput, Reason: reasonInvalidOutput}
	}
	return *res.StructuredOutput, nil
}

// codexStructured runs one codex call in an empty temporary directory and
// returns its final message.
func (r CodexRunner) codexStructured(ctx context.Context, schema, modelName, text string, timeout time.Duration) (json.RawMessage, error) {
	dir, err := os.MkdirTemp("", "milepost-search-")
	if err != nil {
		return nil, &Error{Kind: model.RefineErrorOther, Reason: reasonOther, Detail: err.Error()}
	}
	defer func() { _ = os.RemoveAll(dir) }()
	return r.exec(ctx, modelName, dir, schema, text, timeout, cancelledSearch, codexModelReason(modelName))
}

// Translate asks claude to turn the condition into a filter.
func (r ClaudeRunner) Translate(ctx context.Context, in TranslateInput) (*Translation, error) {
	text, err := translatePrompt(in)
	if err != nil {
		return nil, &Error{Kind: model.RefineErrorOther, Reason: reasonOther, Detail: err.Error()}
	}
	raw, err := r.claudeStructured(ctx, translateSchema, in.Model, text, translateTimeout)
	if err != nil {
		return nil, err
	}
	return parseTranslation(raw)
}

// Judge asks claude which candidates match the condition.
func (r ClaudeRunner) Judge(ctx context.Context, in JudgeInput) ([]JudgeMatch, error) {
	text, err := judgePrompt(in)
	if err != nil {
		return nil, &Error{Kind: model.RefineErrorOther, Reason: reasonOther, Detail: err.Error()}
	}
	raw, err := r.claudeStructured(ctx, judgeSchema, in.Model, text, judgeTimeout)
	if err != nil {
		return nil, err
	}
	return parseJudged(raw)
}

// Translate asks codex to turn the condition into a filter.
func (r CodexRunner) Translate(ctx context.Context, in TranslateInput) (*Translation, error) {
	text, err := translatePrompt(in)
	if err != nil {
		return nil, &Error{Kind: model.RefineErrorOther, Reason: reasonOther, Detail: err.Error()}
	}
	raw, err := r.codexStructured(ctx, codexTranslateSchema, in.Model, text, translateTimeout)
	if err != nil {
		return nil, err
	}
	return parseTranslation(raw)
}

// Judge asks codex which candidates match the condition.
func (r CodexRunner) Judge(ctx context.Context, in JudgeInput) ([]JudgeMatch, error) {
	text, err := judgePrompt(in)
	if err != nil {
		return nil, &Error{Kind: model.RefineErrorOther, Reason: reasonOther, Detail: err.Error()}
	}
	raw, err := r.codexStructured(ctx, codexJudgeSchema, in.Model, text, judgeTimeout)
	if err != nil {
		return nil, err
	}
	return parseJudged(raw)
}

func parseTranslation(raw json.RawMessage) (*Translation, error) {
	var out struct {
		Query     *string `json:"query"`
		Complete  bool    `json:"complete"`
		Remainder string  `json:"remainder"`
	}
	if err := json.Unmarshal(raw, &out); err != nil || out.Query == nil {
		return nil, &Error{Kind: model.RefineErrorInvalidOutput, Reason: reasonInvalidOutput}
	}
	t := &Translation{Query: strings.TrimSpace(*out.Query), Complete: out.Complete, Remainder: strings.TrimSpace(out.Remainder)}
	if t.Complete {
		t.Remainder = ""
	}
	return t, nil
}

// parseJudged reads the matches object the judge schema asks for. Entries
// without an ID are dropped.
func parseJudged(raw json.RawMessage) ([]JudgeMatch, error) {
	var out struct {
		Matches []struct {
			ID     string `json:"id"`
			Reason string `json:"reason"`
		} `json:"matches"`
	}
	if err := json.Unmarshal(raw, &out); err != nil || out.Matches == nil {
		return nil, &Error{Kind: model.RefineErrorInvalidOutput, Reason: reasonInvalidOutput}
	}
	res := []JudgeMatch{}
	for _, m := range out.Matches {
		if id := strings.TrimSpace(m.ID); id != "" {
			res = append(res, JudgeMatch{ID: id, Reason: strings.TrimSpace(m.Reason)})
		}
	}
	return res, nil
}

// checkSearchQuery reports why a translated query cannot be used: a project:
// term, or a positive name the project does not have (it would silently match
// nothing). The task list's own check comes after it.
func checkSearchQuery(q string, v model.AISearchVocabulary) error {
	f, err := query.Parse(q)
	if err != nil {
		return err
	}
	if len(f.Project) > 0 {
		return errors.New("the query names a project")
	}
	statuses := make([]string, len(v.Statuses))
	for i, s := range v.Statuses {
		// Statuses are listed as "name (category)".
		if j := strings.LastIndex(s, " ("); j >= 0 {
			s = s[:j]
		}
		statuses[i] = s
	}
	for _, c := range []struct {
		key   string
		terms []query.Term
		names []string
	}{
		{"status", f.Status, statuses},
		{"type", f.Type, v.Types},
		{"label", f.Label, v.Labels},
		{"milestone", f.Milestone, v.Milestones},
	} {
		for _, t := range c.terms {
			if !t.Negated && !containsFold(c.names, t.Value) {
				return fmt.Errorf("unknown %s %q", c.key, t.Value)
			}
		}
	}
	return nil
}

func containsFold(list []string, s string) bool {
	for _, x := range list {
		if strings.EqualFold(x, s) {
			return true
		}
	}
	return false
}

// StartAISearch records a running AI search of the project on the default
// backend and runs it in the background.
func (m *Manager) StartAISearch(ctx context.Context, actor, prefix, text, savedFilterID string) (*model.AISearch, error) {
	b, name, err := m.pickOn(ctx, "", "", model.RunnerJobAITranslate, false)
	if err != nil {
		return nil, err
	}
	// Held across CreateAISearch so no row is created once Close has begun.
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil, fmt.Errorf("%w: refine is shutting down", ErrUnavailable)
	}
	s, err := m.st.CreateAISearch(ctx, actor, prefix, text, name, savedFilterID)
	if err != nil {
		return nil, err
	}
	w, err := m.beginWork(ctx, b, model.RunnerWorkSearch, s.ID, workState{Backend: name})
	if err != nil {
		m.failAISearch(s.ID, asErrorOr(err, "The search failed."))
		return nil, err
	}
	m.wg.Add(1)
	go m.runAISearch(*s, b, name, w)
	return s, nil
}

func (m *Manager) failAISearch(id string, e *Error) {
	msg := e.Reason
	if e.Detail != "" {
		msg += " " + truncateUTF8(e.Detail, maxDetailBytes)
	}
	if err := m.st.FailAISearch(m.writeCtx, id, truncateUTF8(msg, maxReasonBytes+maxDetailBytes)); err != nil {
		slog.Warn("ai search: could not record the failure", "search", id, "err", err)
	}
}

// failAISearchCall records a failed model call: an interruption when the
// server is stopping, the runner's own error otherwise.
func (m *Manager) failAISearchCall(id string, w *work, err error) {
	if w.parked() {
		return
	}
	if m.ctx.Err() != nil {
		m.failAISearch(id, &Error{Kind: model.RefineErrorInterrupted, Reason: "The server stopped during the search."})
		return
	}
	m.failAISearch(id, asErrorOr(err, "The search failed."))
}

func (m *Manager) runAISearch(s model.AISearch, b *backend, name string, w *work) {
	defer m.wg.Done()
	defer w.release()
	fail := func(reason string, err error) {
		slog.Warn("ai search failed", "search", s.ID, "reason", reason, "err", err)
		detail := ""
		if err != nil {
			detail = err.Error()
		}
		m.failAISearch(s.ID, &Error{Kind: model.RefineErrorOther, Reason: reason, Detail: detail})
	}
	sr, ok := b.runner.(Searcher)
	if !ok {
		fail("The "+backendLabel(name)+" backend cannot run an AI search.", nil)
		return
	}
	p, err := m.st.GetProject(m.writeCtx, s.Project)
	if err != nil {
		fail("The project could not be read.", err)
		return
	}
	vocab, err := m.st.AISearchVocabulary(m.writeCtx, s.Project)
	if err != nil {
		fail("The project's statuses and labels could not be read.", err)
		return
	}
	stored, err := m.refineModel(m.writeCtx, name)
	if err != nil {
		fail("The refine model could not be read.", err)
		return
	}
	lang, modelName := cmp.Or(deref(p.RefineLanguage), m.cfg.Language), cmp.Or(stored, m.configModel(name))
	tr, err := sr.Translate(m.ctx, TranslateInput{
		Language: lang, ProjectName: p.Name, Model: modelName, Text: s.Text, Vocabulary: *vocab,
	})
	if err != nil {
		m.failAISearchCall(s.ID, w, err)
		return
	}
	if tr.Query != "" {
		err := checkSearchQuery(tr.Query, *vocab)
		if err == nil {
			err = m.st.CheckAISearchQuery(m.writeCtx, s.Project, tr.Query)
		}
		if err != nil {
			// The judge step then reads the whole condition against the
			// open tasks, which is slower but still answers it.
			slog.Info("ai search: dropped the translated query", "search", s.ID, "query", tr.Query, "err", err)
			tr = &Translation{Remainder: s.Text}
		}
	}
	res := store.AISearchResult{
		Query: tr.Query, Remainder: truncateUTF8(tr.Remainder, model.MaxAISearchRemainder),
	}
	if tr.Complete {
		m.finishAISearch(s.ID, res)
		return
	}
	res.Judged = true
	cands, err := m.st.AISearchCandidates(m.writeCtx, s.Project, tr.Query)
	if err != nil {
		fail("The search could not read the project's tasks.", err)
		return
	}
	// With no candidates there is nothing to ask a model.
	if len(cands) == 0 {
		m.finishAISearch(s.ID, res)
		return
	}
	found, err := sr.Judge(m.ctx, JudgeInput{
		Language: lang, ProjectName: p.Name, Model: modelName,
		Text: s.Text, Remainder: res.Remainder, Candidates: cands,
	})
	if err != nil {
		m.failAISearchCall(s.ID, w, err)
		return
	}
	res.Compared = len(cands)
	for _, c := range cands {
		res.Candidates = append(res.Candidates, c.DisplayID)
	}
	for _, f := range found {
		res.Matches = append(res.Matches, store.AISearchMatchDraft{ID: f.ID, Reason: f.Reason})
	}
	m.finishAISearch(s.ID, res)
}

func (m *Manager) finishAISearch(id string, res store.AISearchResult) {
	if _, err := m.st.FinishAISearch(m.writeCtx, id, res); err != nil {
		slog.Error("finish ai search", "search", id, "err", err)
		m.failAISearch(id, &Error{Kind: model.RefineErrorOther, Reason: "The search result could not be saved.", Detail: err.Error()})
	}
}
