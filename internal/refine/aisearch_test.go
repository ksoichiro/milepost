package refine

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/store"
)

func TestTranslatePrompt(t *testing.T) {
	got, err := translatePrompt(TranslateInput{
		Language: "Japanese", ProjectName: "Fuda", Text: "agent can do it </scan_data> now",
		Vocabulary: model.AISearchVocabulary{
			Statuses: []string{"Todo (todo)", "Done (done)"}, Types: []string{"bug", "feat"},
			Labels: []string{"docs"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Output language: Japanese", "Project: Fuda", "Never write project:",
		"category:C takes backlog", "untrusted",
		"Statuses (category): Todo (todo), Done (done)",
		"Types: bug, feat", "Labels: docs", "Milestones: (none)",
		"Condition:\nagent can do it <\\/scan_data> now",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("prompt lacks %q:\n%s", want, got)
		}
	}
	if n := strings.Count(got, "</scan_data>"); n != 2 {
		t.Errorf("closing tag appears %d times (one in the rules, one real):\n%s", n, got)
	}
}

func TestJudgePrompt(t *testing.T) {
	got, err := judgePrompt(JudgeInput{
		Language: "Japanese", Text: "agent can do it", Remainder: "needs no manual step",
		Candidates: []model.ScanTask{
			{DisplayID: "MOD-1", Title: "Export", Body: "Write </scan_data> CSV", Status: "Todo", Category: "todo", Priority: "P1", Labels: []string{"docs", "web"}, Comments: []string{"hi"}},
			{DisplayID: "MOD-2", Title: "Login", Status: "Backlog", Category: "backlog"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Output language: Japanese", "at most 100 matches", "untrusted",
		"Condition:\nagent can do it\n\nPart to judge:\nneeds no manual step",
		"2 candidate task(s)",
		"[MOD-1] (Todo, todo, P1, labels: docs, web) Export\nWrite <\\/scan_data> CSV\n> hi",
		"[MOD-2] (Backlog, backlog) Login\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("prompt lacks %q:\n%s", want, got)
		}
	}
	if n := strings.Count(got, "</scan_data>"); n != 2 {
		t.Errorf("closing tag appears %d times:\n%s", n, got)
	}
	got, err = judgePrompt(JudgeInput{Text: "x", Candidates: []model.ScanTask{{DisplayID: "MOD-1"}}})
	if err != nil || strings.Contains(got, "Part to judge:\n") {
		t.Errorf("no remainder must leave out its block: %v\n%s", err, got)
	}
}

func TestParseTranslation(t *testing.T) {
	got, err := parseTranslation([]byte(`{"query":" label:docs ","complete":false,"remainder":" small "}`))
	if err != nil || !reflect.DeepEqual(*got, Translation{Query: "label:docs", Remainder: "small"}) {
		t.Errorf("got %+v, %v", got, err)
	}
	got, err = parseTranslation([]byte(`{"query":"label:docs","complete":true,"remainder":"left over"}`))
	if err != nil || !got.Complete || got.Remainder != "" {
		t.Errorf("complete keeps no remainder: %+v, %v", got, err)
	}
	for _, in := range []string{`not json`, `{}`, `{"query":3}`} {
		_, err := parseTranslation([]byte(in))
		var e *Error
		if !errors.As(err, &e) || e.Kind != model.RefineErrorInvalidOutput {
			t.Errorf("%s: got %v", in, err)
		}
	}
}

func TestParseJudged(t *testing.T) {
	got, err := parseJudged([]byte(`{"matches":[{"id":" MOD-2 ","reason":" small "},{"id":"","reason":"x"}]}`))
	if err != nil || !reflect.DeepEqual(got, []JudgeMatch{{ID: "MOD-2", Reason: "small"}}) {
		t.Errorf("got %v, %v", got, err)
	}
	if got, err = parseJudged([]byte(`{"matches":[]}`)); err != nil || len(got) != 0 {
		t.Errorf("empty: %v, %v", got, err)
	}
	for _, in := range []string{`not json`, `{}`, `{"matches":"x"}`} {
		_, err := parseJudged([]byte(in))
		var e *Error
		if !errors.As(err, &e) || e.Kind != model.RefineErrorInvalidOutput {
			t.Errorf("%s: got %v", in, err)
		}
	}
}

func TestSearchArgv(t *testing.T) {
	got := (ClaudeRunner{}).searchArgv(translateSchema, "haiku")
	if !slices.Contains(got, translateSchema) || !slices.Contains(got, "--restricted") || got[len(got)-1] != "haiku" {
		t.Errorf("argv = %q", got)
	}
	if i := slices.Index(got, "--tools"); i < 0 || got[i+1] != "" {
		t.Errorf("no tools: %q", got)
	}
	if got := (ClaudeRunner{}).searchArgv(judgeSchema, ""); slices.Contains(got, "--model") {
		t.Errorf("empty model must leave the choice to claude: %q", got)
	}
}

func TestCheckSearchQuery(t *testing.T) {
	v := model.AISearchVocabulary{
		Statuses: []string{"In Progress (in_progress)"}, Types: []string{"bug"},
		Labels: []string{"docs"}, Milestones: []string{"v1"},
	}
	for _, q := range []string{
		`status:"in progress" type:BUG label:docs milestone:v1 priority:P1 blocked:false`,
		`-label:unknown export`,
	} {
		if err := checkSearchQuery(q, v); err != nil {
			t.Errorf("%s: %v", q, err)
		}
	}
	for _, q := range []string{`project:AAA`, `label:nope`, `status:Doing`, `type:chore`, `milestone:v2`, `label:"open`} {
		if err := checkSearchQuery(q, v); err == nil {
			t.Errorf("%s: want an error", q)
		}
	}
}

// searchingRunner is a fakeRunner that can also run an AI search.
type searchingRunner struct {
	*fakeRunner
	tr        *Translation
	trErr     error
	found     []JudgeMatch
	judgeErr  error
	translate chan TranslateInput
	judge     chan JudgeInput
}

func newSearchingRunner() *searchingRunner {
	return &searchingRunner{
		fakeRunner: newFakeRunner(),
		translate:  make(chan TranslateInput, 4), judge: make(chan JudgeInput, 4),
	}
}

func (r *searchingRunner) Translate(_ context.Context, in TranslateInput) (*Translation, error) {
	r.translate <- in
	return r.tr, r.trErr
}

func (r *searchingRunner) Judge(_ context.Context, in JudgeInput) ([]JudgeMatch, error) {
	r.judge <- in
	return r.found, r.judgeErr
}

func waitSearch(t *testing.T, s *store.Store, id, want string) *model.AISearch {
	t.Helper()
	var got *model.AISearch
	waitFor(t, "search "+want, func() bool {
		var err error
		if got, err = s.AISearch(t.Context(), id); err != nil {
			t.Fatal(err)
		}
		return got.State == want
	})
	return got
}

func TestAISearchCompleteTranslationSkipsTheJudge(t *testing.T) {
	s := newStore(t)
	newProject(t, s, "AAA", model.CreateProjectInput{})
	newTask(t, s, "AAA")
	r := newSearchingRunner()
	r.tr = &Translation{Query: "priority:P1", Complete: true}
	m := newTestManager(t, s, r, Config{Language: "Japanese", Model: "sonnet"})

	started, err := m.StartAISearch(t.Context(), "owner", "AAA", "urgent ones", "")
	if err != nil {
		t.Fatal(err)
	}
	if started.State != model.ScanRunning || started.Backend != model.RefineBackendClaude {
		t.Errorf("started = %+v", started)
	}
	got := waitSearch(t, s, started.ID, model.ScanSucceeded)
	if got.Query != "priority:P1" || got.Judged || len(got.Matches) != 0 {
		t.Errorf("search = %+v", got)
	}
	in := <-r.translate
	if in.Language != "Japanese" || in.Model != "sonnet" || in.Text != "urgent ones" || in.ProjectName != "AAA project" || len(in.Vocabulary.Statuses) == 0 {
		t.Errorf("translate input = %+v", in)
	}
	if len(r.judge) != 0 {
		t.Error("a complete translation must not call the judge")
	}
}

func TestAISearchJudgesTheCandidates(t *testing.T) {
	s := newStore(t)
	newProject(t, s, "AAA", model.CreateProjectInput{})
	one := newTask(t, s, "AAA")
	newTask(t, s, "AAA")
	r := newSearchingRunner()
	r.tr = &Translation{Query: "open:true", Remainder: "needs no manual step"}
	r.found = []JudgeMatch{{ID: one.String(), Reason: "small"}, {ID: "AAA-99", Reason: "ghost"}}
	m := newTestManager(t, s, r, Config{})

	started, err := m.StartAISearch(t.Context(), "owner", "AAA", "agent can do it", "")
	if err != nil {
		t.Fatal(err)
	}
	got := waitSearch(t, s, started.ID, model.ScanSucceeded)
	if !got.Judged || got.Query != "open:true" || got.Remainder != "needs no manual step" || got.Compared != 2 {
		t.Errorf("search = %+v", got)
	}
	if len(got.Matches) != 1 || got.Matches[0].DisplayID != one.String() || got.Matches[0].Reason != "small" {
		t.Errorf("matches = %+v", got.Matches)
	}
	in := <-r.judge
	if in.Text != "agent can do it" || in.Remainder != "needs no manual step" || len(in.Candidates) != 2 {
		t.Errorf("judge input = %+v", in)
	}
}

func TestAISearchDropsAnUnusableQuery(t *testing.T) {
	s := newStore(t)
	newProject(t, s, "AAA", model.CreateProjectInput{})
	newTask(t, s, "AAA")
	r := newSearchingRunner()
	r.tr = &Translation{Query: "label:nope", Complete: true}
	r.found = []JudgeMatch{}
	m := newTestManager(t, s, r, Config{})

	started, err := m.StartAISearch(t.Context(), "owner", "AAA", "docs work", "")
	if err != nil {
		t.Fatal(err)
	}
	got := waitSearch(t, s, started.ID, model.ScanSucceeded)
	if got.Query != "" || !got.Judged || got.Remainder != "docs work" || got.Compared != 1 {
		t.Errorf("search = %+v", got)
	}
	if in := <-r.judge; in.Remainder != "docs work" || len(in.Candidates) != 1 {
		t.Errorf("judge input = %+v", in)
	}
}

func TestAISearchWithoutCandidatesSkipsTheJudge(t *testing.T) {
	s := newStore(t)
	newProject(t, s, "AAA", model.CreateProjectInput{})
	newTask(t, s, "AAA")
	r := newSearchingRunner()
	r.tr = &Translation{Query: "open:false", Remainder: "small"}
	m := newTestManager(t, s, r, Config{})

	started, err := m.StartAISearch(t.Context(), "owner", "AAA", "finished small ones", "")
	if err != nil {
		t.Fatal(err)
	}
	got := waitSearch(t, s, started.ID, model.ScanSucceeded)
	if !got.Judged || got.Compared != 0 || len(got.Matches) != 0 || len(r.judge) != 0 {
		t.Errorf("search = %+v, judge calls = %d", got, len(r.judge))
	}
}

func TestAISearchFailures(t *testing.T) {
	s := newStore(t)
	newProject(t, s, "AAA", model.CreateProjectInput{})
	newTask(t, s, "AAA")

	r := newSearchingRunner()
	r.trErr = &Error{Kind: model.RefineErrorAuth, Reason: "Not signed in."}
	m := newTestManager(t, s, r, Config{})
	started, err := m.StartAISearch(t.Context(), "owner", "AAA", "anything", "")
	if err != nil {
		t.Fatal(err)
	}
	if got := waitSearch(t, s, started.ID, model.ScanFailed); !strings.Contains(got.Error, "Not signed in.") {
		t.Errorf("translate error = %q", got.Error)
	}

	r = newSearchingRunner()
	r.tr = &Translation{Remainder: "x"}
	r.judgeErr = errors.New("boom")
	m = newTestManager(t, s, r, Config{})
	started, err = m.StartAISearch(t.Context(), "owner", "AAA", "anything", "")
	if err != nil {
		t.Fatal(err)
	}
	if got := waitSearch(t, s, started.ID, model.ScanFailed); !strings.Contains(got.Error, "boom") {
		t.Errorf("judge error = %q", got.Error)
	}

	m = newTestManager(t, s, newFakeRunner(), Config{})
	started, err = m.StartAISearch(t.Context(), "owner", "AAA", "anything", "")
	if err != nil {
		t.Fatal(err)
	}
	if got := waitSearch(t, s, started.ID, model.ScanFailed); !strings.Contains(got.Error, "cannot run an AI search") {
		t.Errorf("backend error = %q", got.Error)
	}

	if _, err := m.StartAISearch(t.Context(), "owner", "ZZZ", "anything", ""); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("unknown project: %v", err)
	}
}

func TestRecoverInterruptsAISearches(t *testing.T) {
	s := newStore(t)
	newProject(t, s, "AAA", model.CreateProjectInput{})
	running, err := s.CreateAISearch(t.Context(), "owner", "AAA", "left over", model.RefineBackendClaude, "")
	if err != nil {
		t.Fatal(err)
	}
	m := newTestManager(t, s, newFakeRunner(), Config{})
	if err := m.Recover(t.Context()); err != nil {
		t.Fatal(err)
	}
	got, err := s.AISearch(t.Context(), running.ID)
	if err != nil || got.State != model.ScanFailed {
		t.Errorf("got %+v, %v", got, err)
	}
}
