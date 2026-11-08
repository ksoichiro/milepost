package host

import (
	"slices"
	"testing"
)

func TestCodexGuardArgs(t *testing.T) {
	got := CodexGuardArgs(`/a "b"/fuda`)
	want := []string{"-c", `hooks.PreToolUse=[{matcher="Bash",hooks=[{type="command",command="'/a \"b\"/fuda' agent guard",timeout=10}]}]`}
	if !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestCodexMCPArgsTask(t *testing.T) {
	got := CodexMCPArgs("/spool/plugin/s1/scripts/fuda", false)
	want := []string{
		"-c", `mcp_servers.fuda.command="/spool/plugin/s1/scripts/fuda"`,
		"-c", `mcp_servers.fuda.args=["mcp","stdio","--actor","codex"]`,
	}
	if !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestCodexMCPArgsReadOnlyListsReadTools(t *testing.T) {
	got := CodexMCPArgs("/w/fuda", true)
	if len(got) != 6 || got[4] != "-c" {
		t.Fatalf("got %q", got)
	}
	const want = `mcp_servers.fuda.enabled_tools=["list_projects","list_tasks","search_tasks","get_task","list_milestones","list_statuses","list_task_types"]`
	if got[5] != want {
		t.Fatalf("got %q, want %q", got[5], want)
	}
}

func TestCodexMCPArgsQuotesPath(t *testing.T) {
	got := CodexMCPArgs(`/a "b"/fuda`, false)
	if got[1] != `mcp_servers.fuda.command="/a \"b\"/fuda"` {
		t.Fatalf("got %q", got[1])
	}
}
