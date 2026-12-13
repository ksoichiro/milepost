package refine

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
)

func codexStub(t *testing.T, name string, timeout time.Duration) (CodexRunner, string) {
	t.Helper()
	r, dir := stubRunner(t, name, timeout)
	return CodexRunner{Path: r.Path, Timeout: timeout}, dir
}

// The argv is pinned: --ignore-user-config and --ignore-rules keep the owner's
// config.toml (MCP servers, profiles) out while auth still comes from
// CODEX_HOME, and the read-only sandbox keeps the run from writing. The prompt
// goes through stdin ("-"), never through argv.
func TestCodexArgvPinned(t *testing.T) {
	want := []string{
		"exec", "--ephemeral", "--skip-git-repo-check",
		"--ignore-user-config", "--ignore-rules",
		"-s", "read-only", "--json",
		"-C", "/work",
		"--output-schema", "/tmp/s.json", "-o", "/tmp/o.txt",
		"-",
	}
	if got := (CodexRunner{}).argv("", "/work", "/tmp/s.json", "/tmp/o.txt"); !reflect.DeepEqual(got, want) {
		t.Errorf("argv =\n%q\nwant\n%q", got, want)
	}
	withModel := (CodexRunner{}).argv("gpt-5.5", "/work", "/tmp/s.json", "/tmp/o.txt")
	if n := len(withModel); withModel[n-3] != "-m" || withModel[n-2] != "gpt-5.5" || withModel[n-1] != "-" {
		t.Errorf("model must come before the stdin marker: %q", withModel)
	}
	noSchema := (CodexRunner{}).argv("", "/work", "", "/tmp/o.txt")
	for _, a := range noSchema {
		if a == "--output-schema" {
			t.Errorf("empty schema path must drop the flag: %q", noSchema)
		}
	}
}

// OpenAI structured outputs reject an object that does not list every property
// as required or that allows extra ones, so the codex schemas must be strict.
func TestCodexSchemasAreStrict(t *testing.T) {
	for name, schema := range map[string]string{"proposal": codexOutputJSON, "check": codexCheckJSON} {
		if !strings.Contains(schema, `"additionalProperties":false`) {
			t.Errorf("%s schema lacks additionalProperties:false", name)
		}
	}
	if !strings.Contains(codexOutputJSON, `"required":["title","body","objection","label"]`) {
		t.Errorf("proposal schema must require every property: %s", codexOutputJSON)
	}
}

func TestCodexRunnerWithStub(t *testing.T) {
	r, stubDir := codexStub(t, "stub-codex.sh", time.Minute)
	work := t.TempDir()
	in := testInput()
	in.Model = "gpt-5.5"
	out, err := r.Run(context.Background(), in, work)
	if err != nil {
		t.Fatal(err)
	}
	if out.Title != "INSIDE-OK-4711" || out.Body != "done" || out.Objection != nil {
		t.Errorf("got %+v", out)
	}
	stdin, _ := os.ReadFile(filepath.Join(stubDir, "stdin.txt"))
	if !strings.Contains(string(stdin), "crash on start") {
		t.Errorf("stub stdin = %q", stdin)
	}
	args, _ := os.ReadFile(filepath.Join(stubDir, "args.txt"))
	if !strings.Contains(string(args), "-m gpt-5.5 -") {
		t.Errorf("stub args = %q", args)
	}
	schema, _ := os.ReadFile(filepath.Join(stubDir, "schema.json"))
	if string(schema) != codexOutputJSON {
		t.Errorf("schema = %q", schema)
	}
}

func TestCodexRunnerNullObjection(t *testing.T) {
	// A strict schema forces the key, so "no objection" arrives as null.
	out, err := parseProposal([]byte(`{"title":"t","body":"b","objection":null}`))
	if err != nil || out.Objection != nil {
		t.Errorf("got %+v, %v", out, err)
	}
	out, err = parseProposal([]byte(`{"title":"t","body":"b","objection":{"kind":"gone","reason":"gone"}}`))
	if err != nil || out.Objection == nil || out.Objection.Reason != "gone" {
		t.Errorf("got %+v, %v", out, err)
	}
}

func TestCodexRunnerClassifies(t *testing.T) {
	cases := []struct {
		fixture string
		kind    model.RefineErrorKind
		reason  string
	}{
		{"codex-unknown-model.jsonl", model.RefineErrorAPI, "Codex cannot use its default model. Set Refine model in Preferences, or refine.model in config.toml."},
		{"codex-not-signed-in.jsonl", model.RefineErrorAuth, reasonCodexAuth},
		{"codex-usage-limit.jsonl", model.RefineErrorUsageLimit, "Codex usage limit reached. (You have hit your usage limit. Try again in 3 hours.)"},
		{"codex-api-error.jsonl", model.RefineErrorAPI, "stream disconnected before completion"},
	}
	for _, c := range cases {
		t.Run(c.fixture, func(t *testing.T) {
			r, _ := codexStub(t, "stub-codex.sh", time.Minute)
			t.Setenv("STUB_FIXTURE", c.fixture)
			_, err := r.Run(context.Background(), testInput(), t.TempDir())
			e, ok := err.(*Error)
			if !ok || e.Kind != c.kind || e.Reason != c.reason {
				t.Errorf("got %#v, want kind %s reason %q", err, c.kind, c.reason)
			}
		})
	}
}

func TestCodexRunnerNamedUnknownModel(t *testing.T) {
	r, _ := codexStub(t, "stub-codex.sh", time.Minute)
	t.Setenv("STUB_FIXTURE", "codex-unknown-model.jsonl")
	in := testInput()
	in.Model = "no-such-model-xyz"
	_, err := r.Run(context.Background(), in, t.TempDir())
	e, ok := err.(*Error)
	want := `Codex cannot use model "no-such-model-xyz". Change Refine model in Preferences, or refine.model in config.toml.`
	if !ok || e.Kind != model.RefineErrorAPI || e.Reason != want {
		t.Errorf("got %#v, want reason %q", err, want)
	}
}

func TestCodexRunnerTimeout(t *testing.T) {
	r, _ := codexStub(t, "stub-hang.sh", 200*time.Millisecond)
	_, err := r.Run(context.Background(), testInput(), t.TempDir())
	e, ok := err.(*Error)
	if !ok || e.Kind != model.RefineErrorTimeout {
		t.Errorf("got %#v", err)
	}
}

func TestCodexRunnerMissingBinary(t *testing.T) {
	r := CodexRunner{Path: filepath.Join(t.TempDir(), "nope"), Timeout: time.Minute}
	_, err := r.Run(context.Background(), testInput(), t.TempDir())
	e, ok := err.(*Error)
	if !ok || e.Kind != model.RefineErrorNotFound || !strings.HasPrefix(e.Reason, "codex not found at ") {
		t.Errorf("got %#v", err)
	}
}

func TestCodexRunnerInvalidOutput(t *testing.T) {
	r, _ := codexStub(t, "stub-codex.sh", time.Minute)
	t.Setenv("STUB_MESSAGE", "codex-check-message.json")
	_, err := r.Run(context.Background(), testInput(), t.TempDir())
	e, ok := err.(*Error)
	if !ok || e.Kind != model.RefineErrorInvalidOutput {
		t.Errorf("got %#v", err)
	}
}

func TestCodexCheckModel(t *testing.T) {
	r, stubDir := codexStub(t, "stub-codex.sh", time.Minute)
	t.Setenv("STUB_MESSAGE", "codex-check-message.json")
	if err := r.CheckModel(context.Background(), "gpt-5.5"); err != nil {
		t.Fatal(err)
	}
	args, _ := os.ReadFile(filepath.Join(stubDir, "args.txt"))
	if !strings.Contains(string(args), "-m gpt-5.5 -") || strings.Contains(string(args), "--output-schema") {
		t.Errorf("stub args = %q", args)
	}
	stdin, _ := os.ReadFile(filepath.Join(stubDir, "stdin.txt"))
	if string(stdin) != "Reply with OK." {
		t.Errorf("stub stdin = %q", stdin)
	}
}

func TestCodexCheckModelRejects(t *testing.T) {
	r, _ := codexStub(t, "stub-codex.sh", time.Minute)
	t.Setenv("STUB_FIXTURE", "codex-unknown-model.jsonl")
	err := r.CheckModel(context.Background(), "no-such-model-xyz")
	e, ok := err.(*Error)
	want := `Codex cannot use model "no-such-model-xyz". Check the name against the models your ChatGPT plan offers.`
	if !ok || e.Kind != model.RefineErrorAPI || e.Reason != want {
		t.Errorf("got %#v, want reason %q", err, want)
	}
}

func TestCodexCheckBlanks(t *testing.T) {
	r, stubDir := codexStub(t, "stub-codex.sh", time.Minute)
	t.Setenv("STUB_MESSAGE", "codex-check-message.json")
	got, err := r.CheckBlanks(context.Background(), CheckInput{Language: "Japanese", Title: "t", Body: "b", Labels: []string{"どちらか"}})
	if err != nil {
		t.Fatal(err)
	}
	if got[1] != "保存先は SQLite と JSON ファイルのどちらにするか" || len(got) != 1 {
		t.Errorf("got %v", got)
	}
	schema, _ := os.ReadFile(filepath.Join(stubDir, "schema.json"))
	if string(schema) != codexCheckJSON {
		t.Errorf("schema = %q", schema)
	}
	args, _ := os.ReadFile(filepath.Join(stubDir, "args.txt"))
	if strings.Contains(string(args), " -m ") {
		t.Errorf("an empty model must leave the choice to codex: %q", args)
	}
}

func TestClassifyCodexLimitWordNeedsUsageContext(t *testing.T) {
	// A message that merely contains "limit" is not a usage limit: it would
	// put the backend into the automatic switch cooldown for no reason.
	stdout := []byte(`{"type":"turn.failed","error":{"message":"request size limit exceeded"}}` + "\n")
	e := classifyCodex(1, stdout, nil, false, time.Minute, "")
	if e == nil || e.Kind != model.RefineErrorAPI {
		t.Fatalf("got %+v, want api_error", e)
	}
}
