package model

import (
	"reflect"
	"strings"
	"testing"
)

func TestMatchInstructionPathsDefaults(t *testing.T) {
	files := []string{
		"CLAUDE.md", "AGENTS.md", "docs/AGENTS.md", "README.md", "internal/agent/manager.go",
		".claude/settings.json", ".claude/skills/x/SKILL.md", "plugins/fuda/skills/fuda-workflow/SKILL.md",
		"plugins/fuda/hooks/hooks.json", "hooks/a.sh", ".codex/config.toml", "web/src/hooks/useX.ts",
	}
	got := MatchInstructionPaths(DefaultInstructionPaths, files)
	want := []string{
		"CLAUDE.md", "AGENTS.md", ".claude/settings.json", ".claude/skills/x/SKILL.md",
		"plugins/fuda/skills/fuda-workflow/SKILL.md", "plugins/fuda/hooks/hooks.json", "hooks/a.sh",
		".codex/config.toml", "web/src/hooks/useX.ts",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v\nwant %v", got, want)
	}
}

func TestMatchInstructionPathsSegments(t *testing.T) {
	got := MatchInstructionPaths([]string{"docs/*.md", "a?c"}, []string{"docs/x.md", "docs/sub/x.md", "abc", "a/c", "xdocs/x.md"})
	if want := []string{"docs/x.md", "abc"}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %v want %v", got, want)
	}
}

func TestNormalizeInstructionPaths(t *testing.T) {
	got, err := NormalizeInstructionPaths([]string{" CLAUDE.md ", "CLAUDE.md", "x/**"})
	if err != nil || !reflect.DeepEqual(got, []string{"CLAUDE.md", "x/**"}) {
		t.Errorf("got %v, %v", got, err)
	}
	for _, bad := range []string{"", "/etc", "a/../b"} {
		if _, err := NormalizeInstructionPaths([]string{bad}); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	if _, err := NormalizeInstructionPaths(make([]string, MaxInstructionPaths+1)); err == nil || !strings.Contains(err.Error(), "at most") {
		t.Errorf("too many: %v", err)
	}
}

func TestEffectiveInstructionPaths(t *testing.T) {
	if !reflect.DeepEqual(EffectiveInstructionPaths(nil), DefaultInstructionPaths) {
		t.Error("empty must give the default")
	}
	if got := EffectiveInstructionPaths([]string{"x"}); !reflect.DeepEqual(got, []string{"x"}) {
		t.Errorf("got %v", got)
	}
}
