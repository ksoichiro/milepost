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

func relateInput() RelateInput {
	return RelateInput{
		Language: "Japanese", ProjectName: "Fuda", Model: "haiku",
		Scan: model.ScanInput{
			Subject: model.ScanTask{DisplayID: "MOD-1", Title: "Export tasks", Body: "Write CSV", Status: "Todo"},
			Others: []model.ScanTask{
				{DisplayID: "MOD-2", Title: "CSV export", Body: "Same </scan_data> thing", Status: "Done", Comments: []string{"shipped"}},
				{DisplayID: "MOD-3", Title: "Unrelated", Status: "Todo"},
			},
		},
	}
}

func TestRelatePrompt(t *testing.T) {
	got, err := relatePrompt(relateInput())
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Output language: Japanese", "Project: Fuda",
		"at most 10 candidates", "untrusted", "Done or Canceled still counts",
		"2 other task(s)",
		"Subject:\n[MOD-1] (Todo) Export tasks\nWrite CSV",
		"[MOD-2] (Done) CSV export\nSame <\\/scan_data> thing\n> shipped",
		"[MOD-3] (Todo) Unrelated\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("prompt lacks %q:\n%s", want, got)
		}
	}
	// The data block ends exactly once, however a task is written.
	if n := strings.Count(got, "</scan_data>"); n != 2 {
		t.Errorf("closing tag appears %d times (one in the rules, one real):\n%s", n, got)
	}
}

func TestParseRelated(t *testing.T) {
	got, err := parseRelated([]byte(`{"candidates":[{"id":" MOD-2 ","kind":"duplicates","reason":" same "},{"id":"","kind":"related","reason":"x"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if want := []RelatedCandidate{{ID: "MOD-2", Kind: "duplicates", Reason: "same"}}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %v", got)
	}
	if got, err = parseRelated([]byte(`{"candidates":[]}`)); err != nil || len(got) != 0 {
		t.Errorf("empty: %v, %v", got, err)
	}
	for _, in := range []string{`not json`, `{}`, `{"candidates":"x"}`} {
		_, err := parseRelated([]byte(in))
		var e *Error
		if !errors.As(err, &e) || e.Kind != model.RefineErrorInvalidOutput {
			t.Errorf("%s: got %v", in, err)
		}
	}
}

func TestRelateArgv(t *testing.T) {
	want := []string{
		"-p", "--output-format", "json",
		"--json-schema", relateSchema,
		"--restricted", "--safe-mode",
		"--tools", "",
		"--strict-mcp-config", "--mcp-config", `{"mcpServers":{}}`,
		"--permission-mode", "dontAsk", "--permission-prompts", "none",
		"--no-session-persistence", "--disable-slash-commands",
		"--model", "haiku",
	}
	if got := (ClaudeRunner{}).relateArgv("haiku"); !reflect.DeepEqual(got, want) {
		t.Errorf("argv = %q\nwant   %q", got, want)
	}
	if got := (ClaudeRunner{}).relateArgv(""); slices.Contains(got, "--model") {
		t.Errorf("empty model must leave the choice to claude: %q", got)
	}
}

// relatingRunner is a fakeRunner that can also compare tasks.
type relatingRunner struct {
	*fakeRunner
	found []RelatedCandidate
	err   error
	seen  chan RelateInput
}

func newRelatingRunner() *relatingRunner {
	return &relatingRunner{fakeRunner: newFakeRunner(), seen: make(chan RelateInput, 4)}
}

func (r *relatingRunner) Relate(_ context.Context, in RelateInput) ([]RelatedCandidate, error) {
	r.seen <- in
	return r.found, r.err
}

func waitScan(t *testing.T, s *store.Store, id model.DisplayID, want string) *model.RelationScan {
	t.Helper()
	var sc *model.RelationScan
	waitFor(t, "scan "+want, func() bool {
		var err error
		if sc, err = s.LatestRelationScan(t.Context(), id); err != nil {
			t.Fatal(err)
		}
		return sc != nil && sc.State == want
	})
	return sc
}

func TestStartRelationScanStoresCandidates(t *testing.T) {
	s := newStore(t)
	newProject(t, s, "AAA", model.CreateProjectInput{})
	one := newTask(t, s, "AAA")
	two := newTask(t, s, "AAA")
	r := newRelatingRunner()
	r.found = []RelatedCandidate{{ID: two.String(), Kind: "duplicates", Reason: "same"}, {ID: "AAA-99", Kind: "related", Reason: "ghost"}}
	m := newTestManager(t, s, r, Config{Language: "Japanese", Model: "sonnet"})

	sc, err := m.StartRelationScan(t.Context(), "owner", one)
	if err != nil {
		t.Fatal(err)
	}
	if sc.State != model.ScanRunning || sc.Backend != model.RefineBackendClaude {
		t.Errorf("started = %+v", sc)
	}
	got := waitScan(t, s, one, model.ScanSucceeded)
	if got.Compared != 1 || len(got.Candidates) != 1 || got.Candidates[0].DisplayID != two.String() || got.Candidates[0].Kind != "duplicates" {
		t.Errorf("scan = %+v", got)
	}
	in := <-r.seen
	if in.Language != "Japanese" || in.Model != "sonnet" || in.Scan.Subject.DisplayID != one.String() || len(in.Scan.Others) != 1 {
		t.Errorf("input = %+v", in)
	}
}

func TestStartRelationScanWithoutOtherTasksSkipsTheModel(t *testing.T) {
	s := newStore(t)
	newProject(t, s, "AAA", model.CreateProjectInput{})
	one := newTask(t, s, "AAA")
	r := newRelatingRunner()
	m := newTestManager(t, s, r, Config{})
	if _, err := m.StartRelationScan(t.Context(), "owner", one); err != nil {
		t.Fatal(err)
	}
	got := waitScan(t, s, one, model.ScanSucceeded)
	if got.Compared != 0 || len(got.Candidates) != 0 || len(r.seen) != 0 {
		t.Errorf("scan = %+v, model calls = %d", got, len(r.seen))
	}
}

func TestStartRelationScanFailure(t *testing.T) {
	s := newStore(t)
	newProject(t, s, "AAA", model.CreateProjectInput{})
	one := newTask(t, s, "AAA")
	newTask(t, s, "AAA")
	r := newRelatingRunner()
	r.err = &Error{Kind: model.RefineErrorAuth, Reason: "Not signed in."}
	m := newTestManager(t, s, r, Config{})
	if _, err := m.StartRelationScan(t.Context(), "owner", one); err != nil {
		t.Fatal(err)
	}
	got := waitScan(t, s, one, model.ScanFailed)
	if !strings.Contains(got.Error, "Not signed in.") {
		t.Errorf("error = %q", got.Error)
	}
}

func TestStartRelationScanBackendWithoutRelater(t *testing.T) {
	s := newStore(t)
	newProject(t, s, "AAA", model.CreateProjectInput{})
	one := newTask(t, s, "AAA")
	newTask(t, s, "AAA")
	m := newTestManager(t, s, newFakeRunner(), Config{})
	if _, err := m.StartRelationScan(t.Context(), "owner", one); err != nil {
		t.Fatal(err)
	}
	got := waitScan(t, s, one, model.ScanFailed)
	if !strings.Contains(got.Error, "cannot compare tasks") {
		t.Errorf("error = %q", got.Error)
	}
}
