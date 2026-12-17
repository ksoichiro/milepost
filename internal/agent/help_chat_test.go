package agent_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/agent"
	"github.com/ksoichiro/milepost/internal/agent/host"
	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/store"
)

func newHelpEnv(t *testing.T) (*startEnv, string) {
	t.Helper()
	help := filepath.Join(t.TempDir(), "help-chat")
	e := newStartEnv(t, 10*time.Second, func(c *agent.ManagerConfig) {
		c.DefaultLanguage = "Japanese"
		c.HelpDir = help
	}, hostSpawner(t))
	return e, help
}

func TestStartHelpChat(t *testing.T) {
	e, help := newHelpEnv(t)
	ctx := t.Context()
	a, err := e.m.StartHelpChat(ctx, "tester", agent.ChatInput{Prompt: "How do I set the port?"})
	if err != nil {
		t.Fatal(err)
	}
	if a.Kind != model.AgentKindChat || !a.Help || a.ProjectID != "" || a.TaskID != nil || a.PermissionMode != "manual" {
		t.Errorf("session = %+v", a)
	}
	waitFor(t, "idle", func() bool { return e.state(t, a.ID) == model.AgentIdle })
	if !e.hasEvent(t, a.ID, "How do I set the port?") {
		t.Error("the first message was not sent")
	}
	info, err := e.m.HostInfo(ctx, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	// Bash is denied in a help chat, so it has no reason to run in auto.
	if info.Worktree != help || !info.ReadOnly || !info.InjectPlugin || info.PermissionMode != "manual" {
		t.Errorf("host info = %+v", info)
	}
	if fi, err := os.Stat(help); err != nil || !fi.IsDir() {
		t.Errorf("help directory: %v", err)
	}
	if entries, _ := os.ReadDir(help); len(entries) != 0 {
		t.Errorf("help directory is not empty: %v", entries)
	}
	if !strings.Contains(info.AppendSystemPrompt, "get_usage_docs") || !strings.Contains(info.AppendSystemPrompt, "Japanese") ||
		!strings.HasSuffix(info.AppendSystemPrompt, "\n\n"+agent.AskInstruction) {
		t.Errorf("append_system_prompt = %q", info.AppendSystemPrompt)
	}
	for _, n := range []string{"Edit", "Write", "NotebookEdit", "Bash"} {
		if !slices.Contains(info.DisallowedTools, n) {
			t.Errorf("DisallowedTools lacks %s", n)
		}
	}
	for _, prefix := range []string{"mcp__plugin_milepost_milepost__", "mcp__milepost__"} {
		if !slices.Contains(info.AllowedTools, prefix+"get_usage_docs") || len(info.AllowedTools) != 2 {
			t.Errorf("AllowedTools = %v", info.AllowedTools)
		}
		for _, n := range host.AllMilepostTools {
			denied := slices.Contains(info.DisallowedTools, prefix+n)
			if n == "get_usage_docs" && denied {
				t.Errorf("%s%s is denied", prefix, n)
			}
			if n != "get_usage_docs" && !denied {
				t.Errorf("%s%s is not denied", prefix, n)
			}
		}
	}
	if !slices.Equal(info.MilepostTools, []string{"get_usage_docs"}) {
		t.Errorf("MilepostTools = %v", info.MilepostTools)
	}
}

func TestStartHelpChatNeedsNoProject(t *testing.T) {
	// No project in the environment has a repo_path, and none is needed.
	e, _ := newHelpEnv(t)
	if _, err := e.m.StartHelpChat(t.Context(), "tester", agent.ChatInput{Prompt: "hi"}); err != nil {
		t.Fatal(err)
	}
}

func TestStartHelpChatRejectsInput(t *testing.T) {
	e, _ := newHelpEnv(t)
	for name, in := range map[string]agent.ChatInput{
		"blank prompt": {Prompt: "  "},
		"task":         {Prompt: "hi", Task: "MOD-1"},
		"images":       {Prompt: "hi", ImageIDs: []string{"x"}},
	} {
		if _, err := e.m.StartHelpChat(t.Context(), "tester", in); !strings.Contains(errString(err), "invalid") {
			t.Errorf("%s: err = %v, want invalid", name, err)
		}
	}
	list, err := e.st.ListHelpChats(t.Context())
	if err != nil || len(list) != 0 {
		t.Errorf("list = %v, %v", list, err)
	}
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return strings.ToLower(err.Error())
}

func TestHelpChatIsNotInAProjectList(t *testing.T) {
	e, _ := newHelpEnv(t)
	ctx := t.Context()
	addChatProject(t, e)
	a, err := e.m.StartHelpChat(ctx, "tester", agent.ChatInput{Prompt: "hello"})
	if err != nil {
		t.Fatal(err)
	}
	if list, err := e.st.ListAgentChats(ctx, "CHT", ""); err != nil || len(list) != 0 {
		t.Errorf("project chats = %v, %v", list, err)
	}
	list, err := e.st.ListHelpChats(ctx)
	if err != nil || len(list) != 1 || list[0].ID != a.ID {
		t.Errorf("help chats = %v, %v", list, err)
	}
}

func TestHelpChatDeleteAndResume(t *testing.T) {
	e, _ := newHelpEnv(t)
	ctx := t.Context()
	a, err := e.m.StartHelpChat(ctx, "tester", agent.ChatInput{Prompt: "hello"})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "idle", func() bool { return e.state(t, a.ID) == model.AgentIdle })
	if err := e.m.DeleteChat(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.m.Session(ctx, a.ID); !errorsIsNotFound(err) {
		t.Errorf("session after delete: %v", err)
	}
}

func errorsIsNotFound(err error) bool {
	return err != nil && strings.Contains(err.Error(), store.ErrNotFound.Error())
}
