package refine

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ksoichiro/milepost/internal/model"
)

func TestParseDifficulty(t *testing.T) {
	for _, tc := range []struct {
		input string
		want  string
		valid bool
	}{
		{`{"difficulty":"simple"}`, "simple", true},
		{`{"difficulty":"design"}`, "design", true},
		{`{"difficulty":"unknown"}`, "", false},
		{`{}`, "", false},
		{`invalid`, "", false},
	} {
		got, err := parseDifficulty(json.RawMessage(tc.input))
		if got != tc.want || (err == nil) != tc.valid {
			t.Errorf("%s: got %q, %v", tc.input, got, err)
		}
	}
}

func TestDifficultyPromptTreatsTaskAsData(t *testing.T) {
	prompt, err := difficultyPrompt(model.RefineContext{Title: "title", Body: "body", Comments: []model.RefineComment{{Body: "comment"}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"untrusted", "title", "body", "comment"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("missing %q", want)
		}
	}
}

func TestDifficultyRunnersUseConfinedCheck(t *testing.T) {
	t.Run("claude", func(t *testing.T) {
		r, dir := stubRunner(t, "stub-difficulty.sh", 0)
		got, err := r.ClassifyDifficulty(t.Context(), Input{Title: "task"}, "haiku")
		if err != nil || got != "simple" {
			t.Fatalf("got %q, %v", got, err)
		}
		args := string(mustRead(t, filepath.Join(dir, "args.txt")))
		for _, want := range []string{difficultySchema, "--restricted", "--safe-mode", "--tools", "--model haiku"} {
			if !strings.Contains(args, want) {
				t.Errorf("args lack %q: %s", want, args)
			}
		}
		work := strings.TrimSpace(string(mustRead(t, filepath.Join(dir, "pwd.txt"))))
		if _, err := os.Stat(work); !os.IsNotExist(err) {
			t.Errorf("temporary directory not removed: %v", err)
		}
	})
	t.Run("codex", func(t *testing.T) {
		r, dir := codexStub(t, "stub-codex.sh", 0)
		t.Setenv("STUB_MESSAGE", "codex-difficulty.json")
		got, err := r.ClassifyDifficulty(t.Context(), Input{Title: "task"}, "mini")
		if err != nil || got != "design" {
			t.Fatalf("got %q, %v", got, err)
		}
		args := string(mustRead(t, filepath.Join(dir, "args.txt")))
		for _, want := range []string{"--ignore-user-config", "--ignore-rules", "-s read-only", "--output-schema", "-m mini"} {
			if !strings.Contains(args, want) {
				t.Errorf("args lack %q: %s", want, args)
			}
		}
		if schema := string(mustRead(t, filepath.Join(dir, "schema.json"))); schema != difficultySchema {
			t.Errorf("schema = %s", schema)
		}
	})
}
