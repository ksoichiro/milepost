package refine

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/ksoichiro/milepost/internal/model"
)

func TestCheckArgv(t *testing.T) {
	want := []string{
		"-p", "--output-format", "json",
		"--json-schema", checkSchema,
		"--restricted", "--safe-mode",
		"--tools", "",
		"--strict-mcp-config", "--mcp-config", `{"mcpServers":{}}`,
		"--permission-mode", "dontAsk", "--permission-prompts", "none",
		"--no-session-persistence", "--disable-slash-commands",
		"--model", "haiku",
	}
	if got := (ClaudeRunner{}).checkArgv("haiku"); !reflect.DeepEqual(got, want) {
		t.Errorf("argv = %q\nwant   %q", got, want)
	}
}

func TestCheckPrompt(t *testing.T) {
	got, err := checkPrompt(CheckInput{Language: "Japanese", Title: "t", Body: "b", Labels: []string{"どちらにするか", "版"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Japanese", "<task_text>\nb\n</task_text>", "1. どちらにするか", "2. 版", "one line of a list", "untrusted", "implementer can decide", "what the user sees changes", "leaves an option name out", "which option is recommended", "single fact"} {
		if !strings.Contains(got, want) {
			t.Errorf("prompt lacks %q:\n%s", want, got)
		}
	}
}

func TestParseCheckResult(t *testing.T) {
	got, err := parseCheckResult([]byte(`{"structured_output":{"rewrites":[{"index":1,"label":"x"}]}}`))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, map[int]string{1: "x"}) {
		t.Errorf("got %v", got)
	}
	// A repeated index is ambiguous, so every entry for it is dropped.
	got, err = parseCheckResult([]byte(`{"structured_output":{"rewrites":[{"index":1,"label":"x"},{"index":2,"label":"y"},{"index":1,"label":"z"}]}}`))
	if err != nil || !reflect.DeepEqual(got, map[int]string{2: "y"}) {
		t.Errorf("repeated index: got %v, %v", got, err)
	}
	got, err = parseCheckResult([]byte(`{"structured_output":{"rewrites":[]}}`))
	if err != nil || len(got) != 0 {
		t.Errorf("got %v, %v", got, err)
	}
}

func TestParseCheckResultInvalid(t *testing.T) {
	for _, in := range []string{
		`not json`,
		`{"result":"x"}`,
		`{"structured_output":{"rewrites":"x"}}`,
		`{"structured_output":{"rewrites":[{"label":"x"}]}}`,
	} {
		_, err := parseCheckResult([]byte(in))
		var e *Error
		if !errors.As(err, &e) || e.Kind != model.RefineErrorInvalidOutput {
			t.Errorf("%s: got %v", in, err)
		}
	}
}

func TestCheckBlanksWithStub(t *testing.T) {
	r, stubDir := stubRunner(t, "stub-check.sh", 0)
	in := CheckInput{Language: "Japanese", Title: "t", Body: "b", Labels: []string{"どちらにするか"}, Model: "haiku"}
	got, err := r.CheckBlanks(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	if want := map[int]string{1: "保存先は SQLite と JSON ファイルのどちらにするか"}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %v", got)
	}
	args, _ := os.ReadFile(filepath.Join(stubDir, "args.txt"))
	if want := strings.Join(r.checkArgv("haiku"), " "); strings.TrimSpace(string(args)) != want {
		t.Errorf("args = %q want %q", args, want)
	}
	stdin, _ := os.ReadFile(filepath.Join(stubDir, "stdin.txt"))
	wantPrompt, _ := checkPrompt(in)
	if string(stdin) != wantPrompt {
		t.Errorf("stdin = %q", stdin)
	}
	pwd := strings.TrimSpace(string(mustRead(t, filepath.Join(stubDir, "pwd.txt"))))
	here, _ := os.Getwd()
	if pwd == "" || pwd == here {
		t.Errorf("cwd = %q, test cwd %q", pwd, here)
	}
	if _, err := os.Stat(pwd); !os.IsNotExist(err) {
		t.Errorf("work dir %q still exists (%v)", pwd, err)
	}
}

func mustRead(t *testing.T, p string) []byte {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
