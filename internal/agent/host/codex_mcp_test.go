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
	got := CodexMCPArgs("/spool/plugin/s1/scripts/milepost", false)
	want := []string{
		"-c", `mcp_servers.milepost.command="/spool/plugin/s1/scripts/milepost"`,
		"-c", `mcp_servers.milepost.args=["mcp","stdio","--actor","codex"]`,
	}
	if !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestCodexMCPArgsReadOnlyListsChatTools(t *testing.T) {
	got := CodexMCPArgs("/w/fuda", true)
	if len(got) != 6 || got[4] != "-c" {
		t.Fatalf("got %q", got)
	}
	const want = `mcp_servers.milepost.enabled_tools=["list_projects","list_tasks","search_tasks","get_task","list_milestones","list_labels","list_statuses","list_task_types","create_task","update_task","move_task","move_task_to_project","add_comment","update_comment","link_tasks","unlink_tasks","link_pull_request","record_branch","create_milestone","update_milestone"]`
	if got[5] != want {
		t.Fatalf("got %q, want %q", got[5], want)
	}
}

// Deletes and restart_agent_session keep their approval card in Claude and are
// simply unavailable in Codex, which never asks.
func TestChatFudaToolsExcludesDestructive(t *testing.T) {
	for _, n := range []string{"delete_task", "delete_comment", "delete_milestone", "restart_agent_session"} {
		if slices.Contains(ChatFudaTools, n) {
			t.Errorf("ChatFudaTools contains %s", n)
		}
	}
}

func TestCodexMCPArgsQuotesPath(t *testing.T) {
	got := CodexMCPArgs(`/a "b"/fuda`, false)
	if got[1] != `mcp_servers.milepost.command="/a \"b\"/fuda"` {
		t.Fatalf("got %q", got[1])
	}
}

func TestTaskFudaToolsExcludesRestart(t *testing.T) {
	t.Parallel()
	tools := TaskFudaTools()
	if slices.Contains(tools, "restart_agent_session") {
		t.Errorf("TaskFudaTools lists restart_agent_session: %v", tools)
	}
	if len(tools) != len(AllFudaTools)-1 {
		t.Errorf("TaskFudaTools dropped more than one tool: %d of %d", len(tools), len(AllFudaTools))
	}
}
