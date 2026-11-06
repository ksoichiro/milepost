package model

import "testing"

func TestNormalizeAgentDefaults(t *testing.T) {
	cases := []struct {
		name string
		fn   func(string) (string, error)
		in   string
		want string
		ok   bool
	}{
		{"model empty", NormalizeAgentModel, "  ", "", true},
		{"model alias trimmed", NormalizeAgentModel, " opus ", "opus", true},
		{"model id refused", NormalizeAgentModel, "claude-opus-5-5", "", false},
		{"model flag refused", NormalizeAgentModel, "--x", "", false},
		{"effort empty", NormalizeAgentEffort, "", "", true},
		{"effort xhigh", NormalizeAgentEffort, "xhigh", "xhigh", true},
		{"effort unknown", NormalizeAgentEffort, "huge", "", false},
		{"mode empty", NormalizeAgentMode, "", "", true},
		{"mode acceptEdits", NormalizeAgentMode, "acceptEdits", "acceptEdits", true},
		{"mode unknown", NormalizeAgentMode, "bypassPermissions", "", false},
		{"backend empty", NormalizeAgentBackend, " ", "", true},
		{"backend codex", NormalizeAgentBackend, " codex ", "codex", true},
		{"backend unknown", NormalizeAgentBackend, "gemini", "", false},
		{"codex model", NormalizeCodexModel, "gpt-5.5", "gpt-5.5", true},
		{"codex model claude alias refused", NormalizeCodexModel, "opus", "", false},
		{"codex effort ultra", NormalizeCodexEffort, "ultra", "ultra", true},
		{"codex effort unknown", NormalizeCodexEffort, "minimal", "", false},
		{"codex mode", NormalizeCodexMode, "read-only", "read-only", true},
		{"codex mode claude mode refused", NormalizeCodexMode, "acceptEdits", "", false},
	}
	for _, c := range cases {
		got, err := c.fn(c.in)
		if (err == nil) != c.ok || got != c.want {
			t.Errorf("%s: got %q, %v; want %q ok=%v", c.name, got, err, c.want, c.ok)
		}
	}
}

func TestAgentDefaultsPatchNormalizeCodex(t *testing.T) {
	v, bad := " codex ", "auto"
	p, err := AgentDefaultsPatch{Backend: &v}.Normalize()
	if err != nil || *p.Backend != "codex" {
		t.Fatalf("backend: %v, %v", p.Backend, err)
	}
	if _, err := (AgentDefaultsPatch{CodexMode: &bad}).Normalize(); err == nil {
		t.Fatal("a Claude mode must be refused as a Codex mode")
	}
}

func TestAgentChoicesFor(t *testing.T) {
	c := AgentChoicesFor(AgentBackendCodex)
	if len(c.Models) == 0 || c.Modes[0] != "workspace-write" {
		t.Fatalf("codex choices: %+v", c)
	}
	if got := AgentChoicesFor(""); got.Modes[0] != "auto" {
		t.Fatalf("empty backend is claude: %+v", got)
	}
}
