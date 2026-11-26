package model

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestValidModes(t *testing.T) {
	cases := []struct {
		name string
		fn   func(string) bool
		ok   []string
		bad  []string
	}{
		{"ValidIntegration", ValidIntegration, []string{"pr", "local-merge"}, []string{"", "PR", "merge", " pr"}},
		{"ValidAutoMerge", ValidAutoMerge, []string{"off", "docs_tests", "code"}, []string{"", "on", "Off", "docs-tests"}},
		{"ValidCheckSource", ValidCheckSource, []string{"command", "github_ci"}, []string{"", "github", "Command"}},
		{"ValidMergeMethod", ValidMergeMethod, []string{"merge", "squash", "rebase"}, []string{"", "fast-forward", "Squash"}},
		{"ValidRefineBackend", ValidRefineBackend, []string{"claude", "codex"}, []string{"", "gpt", "Claude"}},
	}
	for _, c := range cases {
		for _, s := range c.ok {
			if !c.fn(s) {
				t.Errorf("%s(%q) = false, want true", c.name, s)
			}
		}
		for _, s := range c.bad {
			if c.fn(s) {
				t.Errorf("%s(%q) = true, want false", c.name, s)
			}
		}
	}
}

func TestNormalizeWorkKind(t *testing.T) {
	long := func(n int) string { return strings.Repeat("a", n) }
	cases := []struct {
		name    string
		in      CreateWorkKindInput
		wantErr string
	}{
		{"valid", CreateWorkKindInput{Name: "review", Color: "#aabbcc"}, ""},
		{"empty color is fine", CreateWorkKindInput{Name: "review"}, ""},
		{"name at the limit", CreateWorkKindInput{Name: long(MaxWorkKindName)}, ""},
		{"empty name", CreateWorkKindInput{Name: "  "}, "name is required"},
		{"name too long", CreateWorkKindInput{Name: long(MaxWorkKindName + 1)}, "the limit is"},
		{"comma in name", CreateWorkKindInput{Name: "a,b"}, "commas"},
		{"newline in name", CreateWorkKindInput{Name: "a\nb"}, "line breaks"},
		{"short color", CreateWorkKindInput{Name: "x", Color: "#abc"}, "#rrggbb"},
		{"color without hash", CreateWorkKindInput{Name: "x", Color: "aabbcc"}, "#rrggbb"},
		{"description at the limit", CreateWorkKindInput{Name: "x", Description: long(MaxWorkKindDescription)}, ""},
		{"description too long", CreateWorkKindInput{Name: "x", Description: long(MaxWorkKindDescription + 1)}, "description"},
		{"refine instructions too long", CreateWorkKindInput{Name: "x", RefineInstructions: long(MaxRefineInstructions + 1)}, "refine instructions"},
		{"agent instructions too long", CreateWorkKindInput{Name: "x", AgentInstructions: long(MaxRefineInstructions + 1)}, "agent instructions"},
		{"built-in label", CreateWorkKindInput{Name: "Bug"}, "built-in"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := NormalizeWorkKind(c.in)
			if c.wantErr == "" {
				if err != nil {
					t.Fatalf("err = %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), c.wantErr) {
				t.Fatalf("err = %v, want it to contain %q", err, c.wantErr)
			}
		})
	}
}

func TestNormalizeWorkKindTrimsFields(t *testing.T) {
	got, err := NormalizeWorkKind(CreateWorkKindInput{
		Name: " review ", Color: " #aabbcc ", Description: " d ", RefineInstructions: " r\n", AgentInstructions: "\na ",
	})
	if err != nil {
		t.Fatal(err)
	}
	want := CreateWorkKindInput{Name: "review", Color: "#aabbcc", Description: "d", RefineInstructions: "r", AgentInstructions: "a"}
	if got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestAgentWorkKindInstructions(t *testing.T) {
	kinds := []WorkKind{
		{Name: "review", AgentInstructions: "REVIEW"},
		{Name: "docs", AgentInstructions: ""},
		{Name: "fix", AgentInstructions: "FIX"},
	}
	cases := []struct {
		name          string
		project, task []string
		want          string
	}{
		{"none on the task", []string{"review", "fix"}, nil, ""},
		{"follows the project order", []string{"fix", "review"}, []string{"review", "fix"}, "FIX\n\nREVIEW"},
		{"case-insensitive", []string{"review"}, []string{"REVIEW"}, "REVIEW"},
		{"kind the project did not opt into", []string{"fix"}, []string{"review"}, ""},
		{"empty instructions are skipped", []string{"docs", "fix"}, []string{"docs", "fix"}, "FIX"},
		{"unknown kind", []string{"ghost"}, []string{"ghost"}, ""},
	}
	for _, c := range cases {
		if got := AgentWorkKindInstructions(kinds, c.project, c.task); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

func TestAppendWorkKindInstructions(t *testing.T) {
	cases := []struct{ prompt, instr, want string }{
		{"p", "", "p"},
		{"p\n", "", "p\n"},
		{"p", "i", "p\n\ni"},
		{"p\n\n\n", "i", "p\n\ni"},
	}
	for _, c := range cases {
		if got := AppendWorkKindInstructions(c.prompt, c.instr); got != c.want {
			t.Errorf("(%q, %q) = %q, want %q", c.prompt, c.instr, got, c.want)
		}
	}
}

func TestParseRefineAutoStartDelay(t *testing.T) {
	cases := []struct {
		in      string
		want    time.Duration
		wantErr bool
	}{
		{"5m", 5 * time.Minute, false},
		{" 1m ", time.Minute, false},
		{"1h30m", 90 * time.Minute, false},
		{"59s", 0, true},
		{"0", 0, true},
		{"-5m", 0, true},
		{"", 0, true},
		{"soon", 0, true},
		{"5", 0, true},
	}
	for _, c := range cases {
		got, err := ParseRefineAutoStartDelay(c.in)
		if (err != nil) != c.wantErr || got != c.want {
			t.Errorf("Parse(%q) = %v, %v; want %v, err=%v", c.in, got, err, c.want, c.wantErr)
		}
	}
}

func TestFormatRefineAutoStartDelay(t *testing.T) {
	cases := map[time.Duration]string{
		5 * time.Minute:                    "5m",
		time.Hour:                          "1h",
		90 * time.Minute:                   "1h30m",
		10 * time.Minute:                   "10m",
		time.Hour + 5*time.Second:          "1h0m5s",
		90 * time.Second:                   "1m30s",
		30 * time.Second:                   "30s",
		2*time.Hour + 10*time.Minute:       "2h10m",
		25*time.Hour + 30*time.Minute:      "25h30m",
		time.Duration(0):                   "0s",
		time.Minute + 500*time.Millisecond: "1m0.5s",
	}
	for d, want := range cases {
		if got := FormatRefineAutoStartDelay(d); got != want {
			t.Errorf("Format(%v) = %q, want %q", d, got, want)
		}
	}
}

func TestValidateRefineAutoStartLimit(t *testing.T) {
	for _, n := range []int{1, 2, MaxRefineAutoStartLimit} {
		if err := ValidateRefineAutoStartLimit(n); err != nil {
			t.Errorf("limit %d: %v", n, err)
		}
	}
	for _, n := range []int{-1, 0, MaxRefineAutoStartLimit + 1} {
		if err := ValidateRefineAutoStartLimit(n); err == nil {
			t.Errorf("limit %d: want an error", n)
		}
	}
}

func TestNormalizeRefineAutoFallbacks(t *testing.T) {
	cases := []struct {
		name    string
		in      []string
		want    []string
		wantErr string
	}{
		{"nil", nil, []string{}, ""},
		{"empty", []string{}, []string{}, ""},
		{"order kept", []string{"codex", "claude"}, []string{"codex", "claude"}, ""},
		{"unknown", []string{"claude", "gpt"}, nil, "must be"},
		{"empty name", []string{""}, nil, "must be"},
		{"duplicate", []string{"codex", "codex"}, nil, "twice"},
	}
	for _, c := range cases {
		got, err := NormalizeRefineAutoFallbacks(c.in)
		if c.wantErr != "" {
			if err == nil || !strings.Contains(err.Error(), c.wantErr) {
				t.Errorf("%s: err = %v, want %q", c.name, err, c.wantErr)
			}
			continue
		}
		if err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %v, %v; want %v", c.name, got, err, c.want)
		}
	}
}

func TestRefineActorFor(t *testing.T) {
	cases := map[string]string{
		"":        RefineActor,
		"claude":  RefineActor,
		"codex":   RefineCodexActor,
		"unknown": RefineActor,
	}
	for backend, want := range cases {
		if got := RefineActorFor(backend); got != want {
			t.Errorf("RefineActorFor(%q) = %q, want %q", backend, got, want)
		}
	}
}

func TestStripSnippetMarkers(t *testing.T) {
	cases := map[string]string{
		"":                                "",
		"plain":                           "plain",
		SnippetStart + "hit" + SnippetEnd: "hit",
		"a " + SnippetStart + "b" + SnippetEnd + " [WIP] " + SnippetStart + "c" + SnippetEnd: "a b [WIP] c",
		SnippetStart + SnippetStart: "",
	}
	for in, want := range cases {
		if got := StripSnippetMarkers(in); got != want {
			t.Errorf("Strip(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPlainSearchHits(t *testing.T) {
	if got := PlainSearchHits(nil); len(got) != 0 {
		t.Fatalf("nil: %v", got)
	}
	in := []SearchHit{
		{Task: Task{DisplayID: "A-1"}, Snippet: SnippetStart + "x" + SnippetEnd + " y"},
		{Task: Task{DisplayID: "A-2"}, Snippet: "none"},
	}
	got := PlainSearchHits(in)
	if len(got) != 2 || got[0].Snippet != "x y" || got[1].Snippet != "none" || got[0].Task.DisplayID != "A-1" {
		t.Fatalf("got %+v", got)
	}
	if in[0].Snippet != SnippetStart+"x"+SnippetEnd+" y" {
		t.Errorf("input was modified: %q", in[0].Snippet)
	}
}
