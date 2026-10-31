package host

import (
	"slices"
	"strings"
	"testing"
)

func TestAgentEnvSetsIDAndDrops(t *testing.T) {
	base := []string{
		"PATH=/usr/bin",
		"HOME=/Users/me",
		"PASEO_AGENT_ID=p1",
		"PASEO_AGENT_CWD=/tmp/x",
		"CLAUDECODE=1",
		"CLAUDE_CODE_ENTRYPOINT=cli",
		"CLAUDE_CODE_SSE_PORT=1234",
		"FUDA_TOKEN=secret",
		"FUDA_AGENT_ID=old",
		"CLAUDE_CONFIG_DIR=/keep",
		"ANTHROPIC_API_KEY=sk-x",
		"ANTHROPIC_AUTH_TOKEN=tok",
		"ANTHROPIC_BASE_URL=https://proxy.example",
	}
	got := AgentEnv(base, "S1")
	for _, gone := range []string{"PASEO_AGENT_ID", "PASEO_AGENT_CWD", "CLAUDECODE", "CLAUDE_CODE_ENTRYPOINT",
		"CLAUDE_CODE_SSE_PORT", "FUDA_TOKEN", "ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_BASE_URL"} {
		for _, kv := range got {
			if strings.HasPrefix(kv, gone+"=") {
				t.Errorf("%s still set: %q", gone, kv)
			}
		}
	}
	for _, keep := range []string{"PATH=/usr/bin", "HOME=/Users/me", "CLAUDE_CONFIG_DIR=/keep", "FUDA_AGENT_ID=S1",
		"CLAUDE_CODE_EMIT_SESSION_STATE_EVENTS=1"} {
		if !slices.Contains(got, keep) {
			t.Errorf("missing %q in %v", keep, got)
		}
	}
	n := 0
	for _, kv := range got {
		if strings.HasPrefix(kv, "FUDA_AGENT_ID=") {
			n++
		}
	}
	if n != 1 {
		t.Errorf("FUDA_AGENT_ID set %d times", n)
	}
}

func TestLoginEnvReadsShell(t *testing.T) {
	env, err := LoginEnv("/bin/sh")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(env, func(kv string) bool { return strings.HasPrefix(kv, "PATH=") }) {
		t.Errorf("no PATH in %v", env)
	}
}

func TestLoginEnvMissingShell(t *testing.T) {
	if _, err := LoginEnv("/nonexistent/shell"); err == nil {
		t.Fatal("want an error")
	}
}
