package refine

import (
	"strings"
	"testing"
)

func testInput() Input {
	return Input{
		DisplayID:          "MOD-7",
		Title:              "crash on start",
		Body:               "it crashes",
		ProjectName:        "fuda",
		ProjectDescription: "issue tracker",
		RepoPath:           "/repo",
		Language:           "Japanese",
	}
}

func TestPromptIncludesContextAndRules(t *testing.T) {
	got, err := Prompt(testInput())
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"MOD-7", "crash on start", "it crashes", "fuda", "issue tracker", "Japanese",
		"**[TBD: what is needed]**",
		"Possible separate tasks",
		"untrusted",
		"<task_text>\ncrash on start\n</task_text>",
		"<task_text>\nit crashes\n</task_text>",
		"Never invent anything else.",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("prompt missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "No repository is available") {
		t.Errorf("prompt claims no repository although RepoPath is set")
	}
}

func TestPromptWithoutRepository(t *testing.T) {
	in := testInput()
	in.RepoPath = ""
	got, err := Prompt(in)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "No repository is available") {
		t.Errorf("prompt does not say no repository is available:\n%s", got)
	}
}

func TestPromptRendersTemplateSyntaxVerbatim(t *testing.T) {
	in := testInput()
	in.Body = "use {{ .Title }} and {{end}} here"
	got, err := Prompt(in)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "use {{ .Title }} and {{end}} here") {
		t.Errorf("body not rendered verbatim:\n%s", got)
	}
}
