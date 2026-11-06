package host

import (
	"slices"
	"testing"
)

func TestCodexEnvDropsOpenAICredentialsAndNamesCodex(t *testing.T) {
	got := CodexEnv([]string{"PATH=/bin", "OPENAI_API_KEY=k", "CODEX_API_KEY=k", "OPENAI_BASE_URL=u", "FUDA_ACTOR=claude-code", "FUDA_AGENT_ID=s"})
	want := []string{"PATH=/bin", "FUDA_AGENT_ID=s", "FUDA_ACTOR=codex"}
	if !slices.Equal(got, want) {
		t.Errorf("env = %v, want %v", got, want)
	}
}
