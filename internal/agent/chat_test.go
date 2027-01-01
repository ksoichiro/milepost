package agent_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/agent"
	"github.com/ksoichiro/milepost/internal/agent/host"
	"github.com/ksoichiro/milepost/internal/client"
	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/store"
)

func TestChatSystemPrompt(t *testing.T) {
	t.Parallel()
	lang := "Japanese"
	p := &model.Project{Prefix: "MOD", Name: "Module", RefineLanguage: &lang}
	got := agent.ChatSystemPrompt(p, "English", nil)
	for _, want := range []string{"Module", "MOD", "Japanese", "do not implement", "task IDs", "list_tasks",
		"search_tasks", "get_task", "list_milestones", "milepost task list -p MOD", "category todo", "TBD", "Ask during work"} {
		if !strings.Contains(strings.ToLower(got), strings.ToLower(want)) {
			t.Errorf("prompt lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "English") {
		t.Errorf("prompt names the default language although the project has its own:\n%s", got)
	}
	empty := ""
	for _, rl := range []*string{nil, &empty} {
		p := &model.Project{Prefix: "MOD", Name: "Module", RefineLanguage: rl}
		if got := agent.ChatSystemPrompt(p, "English", nil); !strings.Contains(got, "English") {
			t.Errorf("prompt without a project language lacks the default:\n%s", got)
		}
	}
}

// hostRuns records, per session, a channel closed when its host returned.
type hostRuns struct {
	mu   sync.Mutex
	done map[string]chan struct{}
}

func (r *hostRuns) get(sid string) chan struct{} {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.done[sid]
}

// trackedHostSpawner is hostSpawner with a Done channel per host, as the
// server's own spawner reports for the hosts it started.
func trackedHostSpawner(t *testing.T, runs *hostRuns) func(serverURL func() string) agent.Spawner {
	exe := stubPath
	runs.done = map[string]chan struct{}{}
	return func(serverURL func() string) agent.Spawner {
		var wg sync.WaitGroup
		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(func() { cancel(); wg.Wait() })
		return func(sessionID string) (agent.HostProcess, error) {
			c := client.New(serverURL(), "milepost-agent-host", testToken)
			done := make(chan struct{})
			runs.mu.Lock()
			runs.done[sessionID] = done
			runs.mu.Unlock()
			wg.Add(1)
			go func() {
				defer wg.Done()
				defer close(done)
				_ = host.Run(ctx, host.Config{
					SessionID:   sessionID,
					Client:      c,
					ClaudeArgv:  []string{exe, "--init-after-first-message"},
					Env:         stubClaudeEnv(),
					IdleTimeout: time.Minute,
				})
			}()
			return agent.HostProcess{Done: done}, nil
		}
	}
}

// addChatProject creates project CHT whose repo_path is a plain directory,
// which is all a chat needs, and returns that path.
func addChatProject(t *testing.T, e *startEnv) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "repo")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.CreateProject(t.Context(), "tester", model.CreateProjectInput{Prefix: "CHT", Name: "Chat", RepoPath: &dir}); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestStartChat(t *testing.T) {
	e := newStartEnv(t, 10*time.Second, func(c *agent.ManagerConfig) { c.DefaultLanguage = "English" }, hostSpawner(t))
	ctx := t.Context()
	a, err := e.m.StartChat(ctx, "tester", "MOD", agent.ChatInput{Prompt: "What is left to do?", Model: "opus"})
	if err != nil {
		t.Fatal(err)
	}
	if a.Kind != model.AgentKindChat || a.TaskID != nil || a.Model != "opus" || a.PermissionMode != "auto" {
		t.Errorf("session = %+v", a)
	}
	waitFor(t, "idle", func() bool { return e.state(t, a.ID) == model.AgentIdle })
	if !e.hasEvent(t, a.ID, "What is left to do?") {
		t.Error("the first message was not sent")
	}
	info, err := e.m.HostInfo(ctx, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if info.InjectPlugin {
		t.Error("a chat must not get the milepost plugin: its MCP tools can write tasks")
	}
	if info.Worktree != e.repo || info.PermissionMode != "auto" {
		t.Errorf("host info = %+v", info)
	}
	if !strings.Contains(info.AppendSystemPrompt, "Module") || !strings.Contains(info.AppendSystemPrompt, "English") {
		t.Errorf("append_system_prompt = %q", info.AppendSystemPrompt)
	}
	if want := []string{"Edit", "MultiEdit", "Write", "NotebookEdit"}; !slices.Equal(info.DisallowedTools, want) {
		t.Errorf("disallowed_tools = %q", info.DisallowedTools)
	}
	// The chat starts no task bookkeeping.
	id, _ := model.ParseDisplayID("MOD-1")
	if d, err := e.st.GetTask(ctx, id); err != nil || len(d.Comments) != 0 || len(d.AgentSessions) != 0 {
		t.Errorf("task = %+v, %v", d, err)
	}
}

func TestStartChatNeedsRepoDirectory(t *testing.T) {
	e := newStartEnvWithHosts(t, 10*time.Second)
	ctx := t.Context()
	dir := addChatProject(t, e)
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := e.m.StartChat(ctx, "tester", "CHT", agent.ChatInput{Prompt: "hi"}); !errors.Is(err, store.ErrInvalid) {
		t.Fatalf("StartChat = %v, want ErrInvalid", err)
	}
	if _, err := e.m.StartChat(ctx, "tester", "MOD", agent.ChatInput{Prompt: "  "}); !errors.Is(err, store.ErrInvalid) {
		t.Fatalf("StartChat with a blank prompt = %v, want ErrInvalid", err)
	}
	for _, prefix := range []string{"CHT", "MOD"} {
		if chats, err := e.st.ListAgentChats(ctx, prefix, ""); err != nil || len(chats) != 0 {
			t.Errorf("%s chats = %+v, %v", prefix, chats, err)
		}
	}
}

func TestStartChatFailureMarksFailed(t *testing.T) {
	e := newStartEnvWithHosts(t, 10*time.Second)
	_, err := e.m.StartChat(t.Context(), "tester", "MOD", agent.ChatInput{Prompt: "STUB-FAIL please"})
	if !errors.Is(err, agent.ErrStartFailed) {
		t.Fatalf("StartChat = %v, want ErrStartFailed", err)
	}
	chats, err := e.st.ListAgentChats(t.Context(), "MOD", "")
	if err != nil || len(chats) != 1 || chats[0].State != model.AgentFailed {
		t.Fatalf("chats = %+v, %v", chats, err)
	}
	// The repository is the working directory, never a worktree to remove.
	if fi, err := os.Stat(e.repo); err != nil || !fi.IsDir() {
		t.Errorf("repo %s: %v", e.repo, err)
	}
}

func TestResumeChatChecksRepoPath(t *testing.T) {
	e := newStartEnvWithHosts(t, 10*time.Second)
	ctx := t.Context()
	dir := addChatProject(t, e)
	a, err := e.m.StartChat(ctx, "tester", "CHT", agent.ChatInput{Prompt: "hello"})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "idle", func() bool { return e.state(t, a.ID) == model.AgentIdle })
	e.m.Stop(a.ID)
	waitFor(t, "stopped", func() bool { return e.state(t, a.ID) == model.AgentStopped })

	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	err = e.m.Send(ctx, a.ID, "again", nil)
	if !errors.Is(err, store.ErrInvalid) || !strings.Contains(err.Error(), dir) {
		t.Fatalf("Send = %v, want ErrInvalid naming %s", err, dir)
	}
	if got := e.state(t, a.ID); got != model.AgentStopped {
		t.Errorf("state = %s, want stopped", got)
	}

	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	info, err := e.m.HostInfo(ctx, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !info.Resume || info.Worktree != dir || info.AppendSystemPrompt == "" || len(info.DisallowedTools) == 0 {
		t.Errorf("host info before resume = %+v", info)
	}
	if err := e.m.Send(ctx, a.ID, "again", nil); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "resumed reply", func() bool { return e.hasEvent(t, a.ID, "Resumed "+a.ConversationID) })
	waitFor(t, "idle", func() bool { return e.state(t, a.ID) == model.AgentIdle })
}

func TestHostInfoTaskSessionAsksWithAskUserQuestion(t *testing.T) {
	e := newStartEnv(t, time.Second, nil, nil)
	ctx := t.Context()
	id, _ := model.ParseDisplayID("MOD-1")
	a, err := e.st.CreateAgentSession(ctx, "tester", id, model.NewAgentSession{
		ConversationID: newUUID("MOD-1"), WorktreePath: "/tmp/x", Branch: "b", PermissionMode: "auto", Prompt: "p"})
	if err != nil {
		t.Fatal(err)
	}
	info, err := e.m.HostInfo(ctx, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if info.Worktree != "/tmp/x" || info.PermissionMode != "auto" || info.Prompt != "p" || info.AllowedTools != nil {
		t.Errorf("host info = %+v", info)
	}
	// A task session may not restart itself; the owner does it from the Agent tab.
	if want := []string{"mcp__plugin_milepost_milepost__restart_agent_session", "mcp__milepost__restart_agent_session"}; !slices.Equal(info.DisallowedTools, want) {
		t.Errorf("DisallowedTools = %v, want %v", info.DisallowedTools, want)
	}
	if info.AppendSystemPrompt != agent.AskInstruction || !strings.Contains(info.AppendSystemPrompt, "AskUserQuestion") {
		t.Errorf("prompt = %q, want exactly the ask instruction", info.AppendSystemPrompt)
	}
	// The web UI draws Mermaid fences, so every session is told to use them.
	if !strings.Contains(info.AppendSystemPrompt, "```mermaid") {
		t.Errorf("prompt = %q, want the diagram guidance", info.AppendSystemPrompt)
	}
	// Cards came with no explanation before them and the owner could not
	// choose, so the instruction asks for the explanation first and a
	// description on each option.
	for _, want := range []string{"Before you call AskUserQuestion", "what each option means", "description"} {
		if !strings.Contains(info.AppendSystemPrompt, want) {
			t.Errorf("prompt lacks %q", want)
		}
	}
	// Plain "use Mermaid when it reads better" left diagrams almost unused, so
	// the instruction must push for a diagram by default and name the types.
	for _, want := range []string{"lead with a diagram", "sequenceDiagram", "gantt", "at least one diagram"} {
		if !strings.Contains(info.AppendSystemPrompt, want) {
			t.Errorf("prompt lacks %q", want)
		}
	}
	// "Prefer Mermaid for anything it can draw" turned shaped concepts into
	// flowcharts, so the instruction picks the fence by subject and tells
	// how to draw an illustration that follows the theme at phone width.
	for _, want := range []string{"```html", "inline SVG", "shape, position, count or proportion", "viewBox", "var(--accent)", "legend"} {
		if !strings.Contains(info.AppendSystemPrompt, want) {
			t.Errorf("prompt lacks %q", want)
		}
	}
	if strings.Contains(info.AppendSystemPrompt, "Prefer Mermaid for anything it can draw") {
		t.Errorf("prompt still prefers Mermaid for everything")
	}
	if strings.Contains(info.AppendSystemPrompt, "Do not implement anything") {
		t.Errorf("prompt = %q, must not carry the chat rules", info.AppendSystemPrompt)
	}
}

func TestHostInfoChatKeepsRulesAndAsksWithAskUserQuestion(t *testing.T) {
	e := newStartEnvWithHosts(t, 10*time.Second)
	ctx := t.Context()
	addChatProject(t, e)
	a, err := e.m.StartChat(ctx, "tester", "CHT", agent.ChatInput{Prompt: "hello"})
	if err != nil {
		t.Fatal(err)
	}
	info, err := e.m.HostInfo(ctx, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(info.AppendSystemPrompt, "Do not implement anything") {
		t.Errorf("prompt lost the chat rules: %q", info.AppendSystemPrompt)
	}
	if strings.Contains(info.AppendSystemPrompt, "\n\n\n") {
		t.Errorf("prompt has a run of blank lines: %q", info.AppendSystemPrompt)
	}
	if !strings.HasSuffix(info.AppendSystemPrompt, "\n\n"+agent.AskInstruction) {
		t.Errorf("prompt does not end with the ask instruction: %q", info.AppendSystemPrompt)
	}
	if !slices.Equal(info.DisallowedTools, agent.ChatDisallowedTools) {
		t.Errorf("DisallowedTools = %v", info.DisallowedTools)
	}
	if !slices.Equal(info.AllowedTools, agent.ChatAllowedTools()) {
		t.Errorf("AllowedTools = %v", info.AllowedTools)
	}
	for _, n := range []string{"mcp__plugin_milepost_milepost__add_comment", "mcp__milepost__create_task"} {
		if !slices.Contains(info.AllowedTools, n) {
			t.Errorf("AllowedTools lacks %s", n)
		}
	}
	for _, n := range []string{"delete_task", "delete_comment", "delete_milestone", "restart_agent_session"} {
		for _, prefix := range []string{"mcp__plugin_milepost_milepost__", "mcp__milepost__"} {
			if slices.Contains(info.AllowedTools, prefix+n) {
				t.Errorf("AllowedTools contains %s%s", prefix, n)
			}
		}
	}
}

func TestRemoveOldFilesChat(t *testing.T) {
	logDir := t.TempDir()
	e := newStartEnv(t, time.Second, func(c *agent.ManagerConfig) {
		c.LogDir = logDir
		c.LogRetention = time.Hour
	}, nil)
	ctx := t.Context()
	old := time.Now().Add(-2 * time.Hour)
	mk := func(n int, state model.AgentState, updated time.Time) string {
		a, err := e.st.CreateAgentChat(ctx, "tester", "MOD", model.NewAgentChat{
			ConversationID: newUUID(strings.Repeat("9", n)), Prompt: "p"})
		if err != nil {
			t.Fatal(err)
		}
		if err := e.st.UpdateAgentSession(ctx, a.ID, model.AgentSessionUpdate{State: &state}); err != nil {
			t.Fatal(err)
		}
		if _, err := e.st.DB().ExecContext(ctx, `UPDATE agent_sessions SET updated_at = ? WHERE id = ?`,
			updated.UTC().Format(time.RFC3339Nano), a.ID); err != nil {
			t.Fatal(err)
		}
		return a.ID
	}
	stoppedOld := mk(1, model.AgentStopped, old)
	failedOld := mk(2, model.AgentFailed, old)
	runningOld := mk(3, model.AgentRunning, old)
	stoppedNew := mk(4, model.AgentStopped, time.Now().Add(-10*time.Minute))

	write := func(name string) string {
		p := filepath.Join(logDir, name)
		if err := os.WriteFile(p, []byte("x\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
		return p
	}
	var gone, kept []string
	for _, id := range []string{stoppedOld, failedOld} {
		gone = append(gone, write(id+".jsonl"), write(id+".log"))
	}
	for _, id := range []string{runningOld, stoppedNew} {
		kept = append(kept, write(id+".jsonl"), write(id+".log"))
	}
	if err := e.m.RemoveOldFiles(ctx); err != nil {
		t.Fatal(err)
	}
	for _, p := range gone {
		if _, err := os.Stat(p); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s not removed: %v", filepath.Base(p), err)
		}
	}
	for _, p := range kept {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("%s removed: %v", filepath.Base(p), err)
		}
	}
}

func TestDeleteChatStopsHost(t *testing.T) {
	logDir := t.TempDir()
	runs := &hostRuns{}
	e := newStartEnv(t, 10*time.Second, func(c *agent.ManagerConfig) { c.LogDir = logDir }, trackedHostSpawner(t, runs))
	ctx := t.Context()
	a, err := e.m.StartChat(ctx, "tester", "MOD", agent.ChatInput{Prompt: "hello"})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "idle", func() bool { return e.state(t, a.ID) == model.AgentIdle })
	var files []string
	for _, ext := range []string{".jsonl", ".jsonl.tmp", ".log"} {
		p := filepath.Join(logDir, a.ID+ext)
		if err := os.WriteFile(p, []byte("x\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		files = append(files, p)
	}

	if err := e.m.DeleteChat(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	select {
	case <-runs.get(a.ID):
	default:
		t.Error("DeleteChat returned while the host still runs")
	}
	if _, err := e.st.GetAgentSession(ctx, a.ID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("session after delete: %v", err)
	}
	for _, p := range files {
		if _, err := os.Stat(p); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s not removed: %v", filepath.Base(p), err)
		}
	}
	if err := e.m.DeleteChat(ctx, a.ID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("second DeleteChat = %v, want ErrNotFound", err)
	}
}

func TestDeleteChatRejectsTaskSession(t *testing.T) {
	e := newStartEnv(t, time.Second, nil, nil)
	ctx := t.Context()
	id, _ := model.ParseDisplayID("MOD-1")
	a, err := e.st.CreateAgentSession(ctx, "tester", id, model.NewAgentSession{
		ConversationID: newUUID("MOD-1"), WorktreePath: "/tmp/x", Branch: "b", Prompt: "p"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.m.DeleteChat(ctx, a.ID); !errors.Is(err, store.ErrInvalid) {
		t.Errorf("DeleteChat on a task session = %v, want ErrInvalid", err)
	}
	if _, err := e.st.GetAgentSession(ctx, a.ID); err != nil {
		t.Errorf("task session after DeleteChat: %v", err)
	}
}

// A chat without a host the manager can see is deleted at once, whatever its
// row says: the owner can always remove their own chat.
func TestDeleteChatWithoutHost(t *testing.T) {
	t.Parallel()
	stale := time.Now().Add(-5 * time.Minute)
	for _, tc := range []struct {
		name  string
		state model.AgentState
		seen  *time.Time
	}{
		{"stopped", model.AgentStopped, &stale},
		{"failed", model.AgentFailed, nil},
		{"running with no host ever", model.AgentRunning, nil},
		{"running with a silent host", model.AgentRunning, &stale},
		{"idle with a silent host", model.AgentIdle, &stale},
	} {
		t.Run(tc.name, func(t *testing.T) {
			logDir := t.TempDir()
			e := newStartEnv(t, time.Second, func(c *agent.ManagerConfig) {
				c.LogDir = logDir
				c.StopGrace = 20 * time.Second
			}, nil)
			ctx := t.Context()
			a, err := e.st.CreateAgentChat(ctx, "tester", "MOD", model.NewAgentChat{ConversationID: newUUID(tc.name), Prompt: "p"})
			if err != nil {
				t.Fatal(err)
			}
			if err := e.st.UpdateAgentSession(ctx, a.ID, model.AgentSessionUpdate{State: &tc.state, HostSeenAt: tc.seen}); err != nil {
				t.Fatal(err)
			}
			p := filepath.Join(logDir, a.ID+".log")
			if err := os.WriteFile(p, []byte("x\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			begin := time.Now()
			if err := e.m.DeleteChat(ctx, a.ID); err != nil {
				t.Fatal(err)
			}
			if d := time.Since(begin); d > 5*time.Second {
				t.Errorf("DeleteChat took %s, want no wait", d)
			}
			if _, err := e.st.GetAgentSession(ctx, a.ID); !errors.Is(err, store.ErrNotFound) {
				t.Errorf("session after delete: %v", err)
			}
			if _, err := os.Stat(p); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("log not removed: %v", err)
			}
			if err := e.m.DeleteChat(ctx, a.ID); !errors.Is(err, store.ErrNotFound) {
				t.Errorf("second DeleteChat = %v, want ErrNotFound", err)
			}
		})
	}
}

// A chat whose project lost its repo_path must not start a host: the host
// would run claude in its own working directory, outside the repository the
// chat promises to only read.
// Without a configured ChatDir there is no directory to confine a chat of a
// project without a repository to, so it does not run (repoless chat design 3.2).
func TestHostInfoChatWithoutRepoPathNeedsChatDir(t *testing.T) {
	e := newStartEnv(t, time.Second, nil, nil)
	ctx := t.Context()
	a, err := e.st.CreateAgentChat(ctx, "tester", "MOD", model.NewAgentChat{ConversationID: newUUID("norepo"), Prompt: "p"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.DB().ExecContext(ctx, `UPDATE projects SET repo_path = NULL WHERE prefix = 'MOD'`); err != nil {
		t.Fatal(err)
	}
	if info, err := e.m.HostInfo(ctx, a.ID); !errors.Is(err, store.ErrInvalid) {
		t.Errorf("HostInfo = %+v, %v, want ErrInvalid", info, err)
	}
	if _, err := e.m.StartChat(ctx, "tester", "MOD", agent.ChatInput{Prompt: "hi"}); !errors.Is(err, store.ErrInvalid) {
		t.Errorf("StartChat = %v, want ErrInvalid", err)
	}
}

// A project without a repository runs its chats in an empty directory of its
// own under ChatDir, on start and on resume (repoless chat design 3.2).
func TestStartChatWithoutRepository(t *testing.T) {
	log := &gitLog{}
	chats := filepath.Join(t.TempDir(), "ask-chat")
	e := newStartEnv(t, 10*time.Second, func(c *agent.ManagerConfig) {
		c.DefaultLanguage = "English"
		setGit(c, log.git)
		c.ChatDir = chats
	}, hostSpawner(t))
	ctx := t.Context()
	p, err := e.st.CreateProject(ctx, "tester", model.CreateProjectInput{Prefix: "NOR", Name: "No repo"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.CreateTask(ctx, "tester", "NOR", model.CreateTaskInput{Title: "an idea"}); err != nil {
		t.Fatal(err)
	}
	a, err := e.m.StartChat(ctx, "tester", "NOR", agent.ChatInput{Prompt: "Let us work this out", Task: "NOR-1"})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "idle", func() bool { return e.state(t, a.ID) == model.AgentIdle })
	// There is no origin to compare the task with.
	if calls := log.snapshot(); len(calls) != 0 {
		t.Errorf("git calls = %q, want none", calls)
	}
	dir := filepath.Join(chats, p.ID)
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		t.Fatalf("chat directory: %v", err)
	}
	// Read once the host is gone: HostInfo claims the session for its caller.
	e.m.Stop(a.ID)
	waitFor(t, "stopped", func() bool { return e.state(t, a.ID) == model.AgentStopped })
	info, err := e.m.HostInfo(ctx, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if info.Worktree != dir || !info.ReadOnly || info.InjectPlugin {
		t.Errorf("host info = %+v", info)
	}
	if !strings.Contains(info.AppendSystemPrompt, "has no repository") || strings.Contains(info.AppendSystemPrompt, "git history") ||
		!strings.Contains(info.AppendSystemPrompt, "NOR-1") {
		t.Errorf("append_system_prompt = %q", info.AppendSystemPrompt)
	}
	if want := []string{"Edit", "MultiEdit", "Write", "NotebookEdit"}; !slices.Equal(info.DisallowedTools, want) {
		t.Errorf("disallowed_tools = %q", info.DisallowedTools)
	}

	// A resume makes the directory again if it went.
	if err := os.RemoveAll(chats); err != nil {
		t.Fatal(err)
	}
	if err := e.m.Send(ctx, a.ID, "again", nil); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "resumed reply", func() bool { return e.hasEvent(t, a.ID, "Resumed "+a.ConversationID) })
	waitFor(t, "idle", func() bool { return e.state(t, a.ID) == model.AgentIdle })
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		t.Errorf("chat directory after resume: %v", err)
	}
}

// A starting chat that no StartChat is spawning a host for has no host, however
// young: it is deleted at once instead of failing with a retryable conflict.
func TestDeleteChatStartingWithoutHostSeen(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		created time.Duration
	}{
		{"created just now", 0},
		{"created before the stale window", -5 * time.Minute},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newStartEnv(t, time.Second, func(c *agent.ManagerConfig) { c.StopGrace = 300 * time.Millisecond }, nil)
			ctx := t.Context()
			a, err := e.st.CreateAgentChat(ctx, "tester", "MOD", model.NewAgentChat{ConversationID: newUUID(tc.name), Prompt: "p"})
			if err != nil {
				t.Fatal(err)
			}
			if tc.created != 0 {
				if _, err := e.st.DB().ExecContext(ctx, `UPDATE agent_sessions SET created_at = ? WHERE id = ?`,
					time.Now().Add(tc.created).UTC().Format(time.RFC3339Nano), a.ID); err != nil {
					t.Fatal(err)
				}
			}
			err = e.m.DeleteChat(ctx, a.ID)
			if _, getErr := e.st.GetAgentSession(ctx, a.ID); err != nil || !errors.Is(getErr, store.ErrNotFound) {
				t.Errorf("DeleteChat = %v, session after = %v, want deleted at once", err, getErr)
			}
		})
	}
}

// A delete that arrives while StartChat is spawning the host waits for it, so
// the host is neither left running nor does failStart meet a deleted row.
func TestDeleteChatWaitsForStartChat(t *testing.T) {
	spawning, proceed := make(chan struct{}), make(chan struct{})
	e := newStartEnv(t, time.Second, nil, func(func() string) agent.Spawner {
		return func(string) (agent.HostProcess, error) {
			close(spawning)
			<-proceed
			return agent.HostProcess{}, errors.New("no host in this test")
		}
	})
	ctx := t.Context()
	startErr := make(chan error, 1)
	go func() {
		_, err := e.m.StartChat(ctx, "tester", "MOD", agent.ChatInput{Prompt: "hi"})
		startErr <- err
	}()
	<-spawning
	chats, err := e.st.ListAgentChats(ctx, "MOD", "")
	if err != nil || len(chats) != 1 {
		t.Fatalf("chats = %+v, %v", chats, err)
	}
	deleted := make(chan error, 1)
	go func() { deleted <- e.m.DeleteChat(ctx, chats[0].ID) }()
	select {
	case err := <-deleted:
		t.Fatalf("DeleteChat returned %v while the host was still starting", err)
	case <-time.After(200 * time.Millisecond):
	}
	close(proceed)
	if err := <-startErr; !errors.Is(err, agent.ErrStartFailed) {
		t.Errorf("StartChat = %v, want ErrStartFailed", err)
	}
	if err := <-deleted; err != nil {
		t.Errorf("DeleteChat = %v", err)
	}
	if _, err := e.st.GetAgentSession(ctx, chats[0].ID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("session after delete: %v", err)
	}
}

func TestChatSystemPromptWithSubject(t *testing.T) {
	t.Parallel()
	p := &model.Project{Prefix: "MOD", Name: "Module"}
	subject := &model.Task{DisplayID: "MOD-1", Title: "Tidy the header"}
	got := agent.ChatSystemPrompt(p, "English", subject)
	for _, want := range []string{"MOD-1", "Tidy the header", "get_task", "in_progress", "update_task", "start an agent session",
		"whatever the milepost workflow skill says about starting work",
		"refused because Refine is pending or running", "settles an open question blank", "Decision (source:", "do not try clear_body", "leave the result as a comment only",
		"does not list this runner"} {
		if !strings.Contains(got, want) {
			t.Errorf("prompt lacks %q:\n%s", want, got)
		}
	}
	plain := agent.ChatSystemPrompt(p, "English", nil)
	if strings.Contains(plain, "Tidy the header") || strings.Contains(plain, "in_progress") {
		t.Errorf("a plain chat prompt carries the subject block:\n%s", plain)
	}
	if !strings.Contains(got, "list_tasks") {
		t.Errorf("the subject prompt dropped the base rules:\n%s", got)
	}
	// Without a subject the prompt is the text it was before the feature: the
	// base template with the subject block cut out.
	tmpl, err := os.ReadFile("chat_prompt.tmpl")
	if err != nil {
		t.Fatal(err)
	}
	src := string(tmpl)
	// The subject block holds conditionals of its own, so it ends at the last
	// {{end}}.
	start, end := strings.Index(src, "{{if .Subject}}"), strings.LastIndex(src, "{{end}}")
	if start < 0 || end < start {
		t.Fatalf("template has no subject block:\n%s", src)
	}
	base := src[:start] + src[end+len("{{end}}"):]
	// A project with a repository takes the else branch of each NoRepo block.
	base = regexp.MustCompile(`(?s)\{\{if \.NoRepo\}\}.*?\{\{else\}\}(.*?)\{\{end\}\}`).ReplaceAllString(base, "$1")
	base = strings.NewReplacer("{{.Name}}", "Module", "{{.Prefix}}", "MOD", "{{.Language}}", "English").Replace(base)
	if plain != base {
		t.Errorf("nil-subject prompt differs from the base template:\n%s\n---\n%s", plain, base)
	}
}

func TestChatSystemPromptWithoutRepository(t *testing.T) {
	t.Parallel()
	p := &model.Project{Prefix: "IN", Name: "Inbox"}
	subject := &model.Task{DisplayID: "IN-1", Title: "An idea"}
	for _, got := range []string{
		agent.RepolessChatSystemPrompt(p, "English", nil, ""),
		agent.RepolessChatSystemPrompt(p, "English", subject, "- IN-1 [Backlog] An idea\n"),
	} {
		for _, want := range []string{"has no repository", "empty directory", "milepost tasks only", "do not implement", "list_tasks", "English"} {
			if !strings.Contains(strings.ToLower(got), strings.ToLower(want)) {
				t.Errorf("prompt lacks %q:\n%s", want, got)
			}
		}
		for _, absent := range []string{"Its repository is your working directory", "git history", "against the repository"} {
			if strings.Contains(got, absent) {
				t.Errorf("prompt has %q:\n%s", absent, got)
			}
		}
	}
	withRepo := agent.ChatSystemPromptWithMap(p, "English", subject, "")
	for _, want := range []string{"Its repository is your working directory", "git history", "against the repository"} {
		if !strings.Contains(withRepo, want) {
			t.Errorf("prompt with a repository lacks %q:\n%s", want, withRepo)
		}
	}
}

// The launch steps (project launch design 5) go to chats about a task in a
// project without a repository only: elsewhere the work already has a place.
func TestChatSystemPromptLaunchStepsOnlyForRepolessTaskChats(t *testing.T) {
	t.Parallel()
	p := &model.Project{Prefix: "IN", Name: "Inbox"}
	subject := &model.Task{DisplayID: "IN-1", Title: "An idea"}
	launch := agent.RepolessChatSystemPrompt(p, "English", subject, "- IN-1 [Backlog] An idea\n")
	for _, want := range []string{"create_project", "three candidates", "AskUserQuestion", "move_task_to_project",
		"launch task", "category todo", "final comment", "go on, change direction or stop"} {
		if !strings.Contains(launch, want) {
			t.Errorf("repoless task chat lacks %q:\n%s", want, launch)
		}
	}
	for name, got := range map[string]string{
		"plain repoless chat":    agent.RepolessChatSystemPrompt(p, "English", nil, ""),
		"task chat with a repo":  agent.ChatSystemPromptWithMap(p, "English", subject, ""),
		"plain chat with a repo": agent.ChatSystemPrompt(p, "English", nil),
	} {
		if strings.Contains(got, "create_project") {
			t.Errorf("%s has the launch steps:\n%s", name, got)
		}
	}
}

// gitLog is a Worktrees.Git stub that records "git <args>" and "spawn" in
// order, so a test can tell what happened before the host started.
type gitLog struct {
	mu    sync.Mutex
	calls []string
	dirs  []string
}

func (l *gitLog) add(dir, call string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.calls = append(l.calls, call)
	l.dirs = append(l.dirs, dir)
}

func (l *gitLog) git(_ context.Context, dir string, args ...string) (string, error) {
	l.add(dir, "git "+strings.Join(args, " "))
	return "", nil
}

func (l *gitLog) snapshot() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.calls)
}

func newTaskChatEnv(t *testing.T) (*startEnv, *gitLog) {
	t.Helper()
	log := &gitLog{}
	inner := hostSpawner(t)
	e := newStartEnv(t, 10*time.Second, func(c *agent.ManagerConfig) {
		c.DefaultLanguage = "English"
		setGit(c, log.git)
	}, func(serverURL func() string) agent.Spawner {
		spawn := inner(serverURL)
		return func(sid string) (agent.HostProcess, error) {
			log.add("", "spawn")
			return spawn(sid)
		}
	})
	return e, log
}

func TestStartChatAboutTask(t *testing.T) {
	e, log := newTaskChatEnv(t)
	ctx := t.Context()
	a, err := e.m.StartChat(ctx, "tester", "MOD", agent.ChatInput{Prompt: "Is this still needed?", Task: "MOD-1"})
	if err != nil {
		t.Fatal(err)
	}
	if a.SubjectTaskID == nil {
		t.Fatalf("session = %+v, want a subject task", a)
	}
	waitFor(t, "idle", func() bool { return e.state(t, a.ID) == model.AgentIdle })
	calls := log.snapshot()
	if len(calls) < 2 || calls[0] != "git fetch origin" || calls[1] != "spawn" {
		t.Errorf("calls = %q, want the fetch before the spawn", calls)
	}
	log.mu.Lock()
	if log.dirs[0] != e.repo {
		t.Errorf("fetch ran in %q, want %q", log.dirs[0], e.repo)
	}
	log.mu.Unlock()
	info, err := e.m.HostInfo(ctx, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(info.AppendSystemPrompt, "MOD-1") || !strings.Contains(info.AppendSystemPrompt, "This chat is about the task") {
		t.Errorf("append_system_prompt = %q", info.AppendSystemPrompt)
	}
	id, _ := model.ParseDisplayID("MOD-1")
	renamed := "Renamed title"
	if _, err := e.st.UpdateTask(ctx, "tester", id, model.UpdateTaskInput{Title: &renamed}); err != nil {
		t.Fatal(err)
	}
	info, err = e.m.HostInfo(ctx, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(info.AppendSystemPrompt, renamed) {
		t.Errorf("append_system_prompt after a rename = %q", info.AppendSystemPrompt)
	}
}

func TestStartChatWithoutTaskDoesNotFetch(t *testing.T) {
	e, log := newTaskChatEnv(t)
	a, err := e.m.StartChat(t.Context(), "tester", "MOD", agent.ChatInput{Prompt: "hello"})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "idle", func() bool { return e.state(t, a.ID) == model.AgentIdle })
	if calls := log.snapshot(); !slices.Equal(calls, []string{"spawn"}) {
		t.Errorf("calls = %q, want only the spawn", calls)
	}
}

func TestStartChatAboutForeignTask(t *testing.T) {
	e, log := newTaskChatEnv(t)
	ctx := t.Context()
	addChatProject(t, e)
	if _, err := e.st.CreateTask(ctx, "tester", "CHT", model.CreateTaskInput{Title: "other"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.m.StartChat(ctx, "tester", "MOD", agent.ChatInput{Prompt: "hi", Task: "CHT-1"}); !errors.Is(err, store.ErrInvalid) {
		t.Fatalf("StartChat = %v, want ErrInvalid", err)
	}
	if calls := log.snapshot(); len(calls) != 0 {
		t.Errorf("calls = %q, want none", calls)
	}
	if chats, err := e.st.ListAgentChats(ctx, "MOD", ""); err != nil || len(chats) != 0 {
		t.Errorf("chats = %+v, %v", chats, err)
	}
}

func TestSetChatDoneStopsIdleHost(t *testing.T) {
	runs := &hostRuns{}
	e := newStartEnv(t, 10*time.Second, nil, trackedHostSpawner(t, runs))
	ctx := t.Context()
	a, err := e.m.StartChat(ctx, "tester", "MOD", agent.ChatInput{Prompt: "hello"})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "idle", func() bool { return e.state(t, a.ID) == model.AgentIdle })

	if err := e.m.SetChatDone(ctx, a.ID, true); err != nil {
		t.Fatal(err)
	}
	select {
	case <-runs.get(a.ID):
	default:
		t.Error("SetChatDone returned while the host still runs")
	}
	got, err := e.st.GetAgentSession(ctx, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !got.Done {
		t.Error("chat is not done")
	}

	if err := e.m.SetChatDone(ctx, a.ID, false); err != nil {
		t.Fatal(err)
	}
	if got, _ = e.st.GetAgentSession(ctx, a.ID); got.Done {
		t.Error("chat is still done after reopen")
	}
}

func TestSetChatDoneRejectsTaskSession(t *testing.T) {
	e := newStartEnv(t, time.Second, nil, nil)
	if err := e.m.SetChatDone(t.Context(), "nope", true); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("unknown session = %v, want ErrNotFound", err)
	}
}

func TestSendToDoneChatReopensIt(t *testing.T) {
	runs := &hostRuns{}
	e := newStartEnv(t, 10*time.Second, nil, trackedHostSpawner(t, runs))
	ctx := t.Context()
	a, err := e.m.StartChat(ctx, "tester", "MOD", agent.ChatInput{Prompt: "hello"})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "idle", func() bool { return e.state(t, a.ID) == model.AgentIdle })
	if err := e.m.SetChatDone(ctx, a.ID, true); err != nil {
		t.Fatal(err)
	}
	// A message that is refused leaves the chat done.
	if err := e.m.Send(ctx, a.ID, " ", nil); !errors.Is(err, store.ErrInvalid) {
		t.Fatalf("blank Send = %v, want ErrInvalid", err)
	}
	if got, _ := e.st.GetAgentSession(ctx, a.ID); !got.Done {
		t.Error("a refused message reopened the chat")
	}
	if err := e.m.Send(ctx, a.ID, "one more thing", nil); err != nil {
		t.Fatal(err)
	}
	if got, _ := e.st.GetAgentSession(ctx, a.ID); got.Done {
		t.Error("chat is still done after a message")
	}
}

// A chat has no automatic resume: the rule lives in the manager, not in the
// HTTP handler.
func TestCancelAutoResumeRejectsChat(t *testing.T) {
	e := newStartEnv(t, time.Second, nil, nil)
	ctx := t.Context()
	a, err := e.st.CreateAgentChat(ctx, "tester", "MOD", model.NewAgentChat{ConversationID: newUUID("cancel"), Prompt: "p"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.m.CancelAutoResume(ctx, a.ID); !errors.Is(err, store.ErrInvalid) {
		t.Errorf("CancelAutoResume on a chat = %v, want ErrInvalid", err)
	}
	if err := e.m.CancelAutoResume(ctx, "nope"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("CancelAutoResume on an unknown session = %v, want ErrNotFound", err)
	}
}

// A chat started before chats ran in auto keeps manual in its row. Its resume
// must still run in auto, or it would stop on Bash approval cards again.
func TestHostInfoOldChatResumesInAuto(t *testing.T) {
	e := newStartEnv(t, time.Second, nil, nil)
	ctx := t.Context()
	a, err := e.st.CreateAgentChat(ctx, "tester", "MOD", model.NewAgentChat{ConversationID: newUUID("old"), Prompt: "p"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.DB().ExecContext(ctx, `UPDATE agent_sessions SET permission_mode = 'manual' WHERE id = ?`, a.ID); err != nil {
		t.Fatal(err)
	}
	info, err := e.m.HostInfo(ctx, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if info.PermissionMode != "auto" {
		t.Errorf("permission mode = %q, want auto", info.PermissionMode)
	}
}

// A Claude Code chat is told how to run commands so the auto mode classifier
// lets them through. Codex has no Read, Grep or Glob tools, so it is not.
func TestHostInfoChatCommandRules(t *testing.T) {
	e := newStartEnv(t, time.Second, nil, nil)
	ctx := t.Context()
	claude, err := e.st.CreateAgentChat(ctx, "tester", "MOD", model.NewAgentChat{ConversationID: newUUID("claude"), Prompt: "p"})
	if err != nil {
		t.Fatal(err)
	}
	codex, err := e.st.CreateAgentChat(ctx, "tester", "MOD", model.NewAgentChat{
		Backend: model.AgentBackendCodex, ConversationID: newUUID("codex"), Prompt: "p"})
	if err != nil {
		t.Fatal(err)
	}
	info, err := e.m.HostInfo(ctx, claude.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(info.AppendSystemPrompt, agent.ChatCommandInstruction) ||
		!strings.HasSuffix(info.AppendSystemPrompt, "\n\n"+agent.AskInstruction) {
		t.Errorf("claude chat prompt = %q", info.AppendSystemPrompt)
	}
	for _, want := range []string{"Read, Grep and Glob", "one simple command", "tool-results"} {
		if !strings.Contains(agent.ChatCommandInstruction, want) {
			t.Errorf("command rules lack %q", want)
		}
	}
	info, err = e.m.HostInfo(ctx, codex.ID)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(info.AppendSystemPrompt, agent.ChatCommandInstruction) {
		t.Errorf("codex chat got the Claude command rules: %q", info.AppendSystemPrompt)
	}
}

// A Codex chat runs in its read-only sandbox and is not given a Claude mode.
func TestHostInfoCodexChatKeepsItsMode(t *testing.T) {
	e := newStartEnv(t, time.Second, nil, nil)
	ctx := t.Context()
	a, err := e.st.CreateAgentChat(ctx, "tester", "MOD", model.NewAgentChat{
		Backend: model.AgentBackendCodex, ConversationID: newUUID("codex"), Prompt: "p"})
	if err != nil {
		t.Fatal(err)
	}
	info, err := e.m.HostInfo(ctx, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if info.PermissionMode == "auto" {
		t.Errorf("codex chat got permission mode %q", info.PermissionMode)
	}
}

func TestHostInfoCodexTaskSessionGetsMilepostContext(t *testing.T) {
	e := newStartEnv(t, time.Second, nil, nil)
	ctx := t.Context()
	id, _ := model.ParseDisplayID("MOD-1")
	a, err := e.st.CreateAgentSession(ctx, "tester", id, model.NewAgentSession{
		Backend: model.AgentBackendCodex, ConversationID: newUUID("MOD-1"), WorktreePath: "/tmp/x", Branch: "b", PermissionMode: "auto", Prompt: "p"})
	if err != nil {
		t.Fatal(err)
	}
	info, err := e.m.HostInfo(ctx, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"project MOD", "related_to", "category todo", "## Starting work on a task", "link_pull_request", "so refine is not needed", "answerable by itself"} {
		if !strings.Contains(info.AppendSystemPrompt, want) {
			t.Errorf("codex prompt lacks %q: %q", want, info.AppendSystemPrompt)
		}
	}
	// Codex has no AskUserQuestion and request_user_input fails outside Plan
	// mode, so the Claude ask rule would leave it with no way to ask. It gets
	// its own rules: ask in the final reply, and keep working until the first
	// message's work is done (a session once ended its turn mid-task with
	// only a progress report).
	for _, want := range []string{"no tool that asks the owner", "end of your final reply", "Keep working until", "explicit instruction", "Diagrams and charts:", "```mermaid", "Before the list", "what each option means"} {
		if !strings.Contains(info.AppendSystemPrompt, want) {
			t.Errorf("codex prompt lacks %q: %q", want, info.AppendSystemPrompt)
		}
	}
	if strings.Contains(info.AppendSystemPrompt, "call AskUserQuestion") {
		t.Errorf("codex prompt tells it to call AskUserQuestion: %q", info.AppendSystemPrompt)
	}
	if strings.Contains(info.AppendSystemPrompt, "name: fuda-workflow") {
		t.Errorf("frontmatter leaked into the prompt")
	}
}

func mapTask(id, parent, prefix, status, title, summary string) model.Task {
	t := model.Task{ID: id, Prefix: prefix, DisplayID: prefix + "-" + id, StatusName: status, Title: title, Summary: summary}
	if parent != "" {
		t.ParentID = &parent
	}
	return t
}

func TestRenderTaskMap(t *testing.T) {
	t.Parallel()
	subject := mapTask("1", "", "PLAN", "In Progress", "Undertaking title", "the summary")
	desc := []model.Task{
		mapTask("2", "1", "PLAN", "Waiting", "Ask the API team", "asked Yamada"),
		mapTask("3", "2", "PLAN", "Todo", "Deeper", ""),
		mapTask("4", "1", "WEB", "Todo", "Implement the client", ""),
	}
	want := "- PLAN-1 [In Progress] Undertaking title: the summary\n" +
		"  - PLAN-2 [Waiting] Ask the API team: asked Yamada\n" +
		"    - PLAN-3 [Todo] Deeper\n" +
		"  - WEB-4 [Todo] Implement the client\n"
	if got := agent.RenderTaskMap(subject, desc); got != want {
		t.Errorf("map =\n%s\nwant\n%s", got, want)
	}
	if got, want := agent.RenderTaskMap(subject, nil), "- PLAN-1 [In Progress] Undertaking title: the summary\n"; got != want {
		t.Errorf("subject-only map = %q, want %q", got, want)
	}
}

func TestRenderTaskMapCut(t *testing.T) {
	t.Parallel()
	subject := mapTask("1", "", "PLAN", "Todo", "Root", "")
	var desc []model.Task
	for i := 2; i <= 251; i++ {
		desc = append(desc, mapTask(strconv.Itoa(i), "1", "PLAN", "Todo", "Child", ""))
	}
	got := agent.RenderTaskMap(subject, desc)
	lines := strings.Split(strings.TrimRight(got, "\n"), "\n")
	// 200 task lines plus the note.
	if len(lines) != 201 {
		t.Fatalf("got %d lines, want 201", len(lines))
	}
	if !strings.Contains(lines[200], "51") || !strings.Contains(lines[200], "get_task") {
		t.Errorf("note = %q", lines[200])
	}
	if !strings.Contains(lines[199], "PLAN-200") || strings.Contains(got, "PLAN-201 ") {
		t.Errorf("cut at the wrong place: %q", lines[199])
	}
	exact := agent.RenderTaskMap(subject, desc[:199])
	if strings.Contains(exact, "get_task") {
		t.Errorf("200 lines need no note:\n%s", exact)
	}
}

func TestChatSystemPromptWithMap(t *testing.T) {
	t.Parallel()
	p := &model.Project{Prefix: "MOD", Name: "Module"}
	subject := &model.Task{DisplayID: "MOD-1", Title: "Tidy"}
	got := agent.ChatSystemPromptWithMap(p, "English", subject, "- MOD-1 [Todo] Tidy\n  - WEB-2 [Todo] Child\n")
	for _, want := range []string{"- MOD-1 [Todo] Tidy\n  - WEB-2 [Todo] Child", "read at the start or resume", "the map first", "blocks",
		"any other task of the map to in_progress", "plain project chats only"} {
		if !strings.Contains(got, want) {
			t.Errorf("prompt lacks %q:\n%s", want, got)
		}
	}
	if plain := agent.ChatSystemPromptWithMap(p, "English", nil, "ignored"); strings.Contains(plain, "ignored") {
		t.Errorf("a plain chat carries the map:\n%s", plain)
	}
}

func TestChatHostInfoCarriesMapAndAddDirs(t *testing.T) {
	e, _ := newTaskChatEnv(t)
	ctx := t.Context()
	other := addChatProject(t, e)
	// A project whose repository disappeared from the server.
	gone := filepath.Join(t.TempDir(), "gone")
	if err := os.Mkdir(gone, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.CreateProject(ctx, "tester", model.CreateProjectInput{Prefix: "GON", Name: "Gone", RepoPath: &gone}); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(gone); err != nil {
		t.Fatal(err)
	}
	parent := "MOD-1"
	a1, err := e.st.CreateTask(ctx, "tester", "CHT", model.CreateTaskInput{Title: "Implement it", Parent: &parent, Summary: ptrTo("sum here")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.CreateTask(ctx, "tester", "GON", model.CreateTaskInput{Title: "Lost repo", Parent: &parent}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.CreateTask(ctx, "tester", "MOD", model.CreateTaskInput{Title: "Own child", Parent: &parent}); err != nil {
		t.Fatal(err)
	}
	a, err := e.m.StartChat(ctx, "tester", "MOD", agent.ChatInput{Prompt: "hi", Task: "MOD-1"})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "idle", func() bool { return e.state(t, a.ID) == model.AgentIdle })
	info, err := e.m.HostInfo(ctx, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"- MOD-1 [", "  - " + a1.DisplayID + " [", "Implement it: sum here", "  - GON-1 [", "Own child"} {
		if !strings.Contains(info.AppendSystemPrompt, want) {
			t.Errorf("append_system_prompt lacks %q:\n%s", want, info.AppendSystemPrompt)
		}
	}
	if !slices.Equal(info.AddDirs, []string{other}) {
		t.Errorf("AddDirs = %q, want [%q]", info.AddDirs, other)
	}
	// A plain chat has none.
	b, err := e.m.StartChat(ctx, "tester", "MOD", agent.ChatInput{Prompt: "hi"})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "idle", func() bool { return e.state(t, b.ID) == model.AgentIdle })
	if info, err := e.m.HostInfo(ctx, b.ID); err != nil || len(info.AddDirs) != 0 {
		t.Errorf("plain chat AddDirs = %q, %v", info.AddDirs, err)
	}
}

func TestReviewPrompt(t *testing.T) {
	t.Parallel()
	language := "Japanese"
	project := &model.Project{RefineLanguage: &language}
	task := &model.Task{DisplayID: "MOD-1", Title: "Review target"}
	session := &model.AgentSession{Branch: "feature", BaseCommit: "abcdef", WorktreePath: "/work tree"}
	got := agent.ReviewPrompt(project, "English", task, session)
	for _, want := range []string{"MOD-1", "Review target", "feature", "abcdef", "/work tree", "Japanese", "add_comment", "git diff", "diff --cached", "status"} {
		if !strings.Contains(got, want) {
			t.Errorf("review prompt lacks %q:\n%s", want, got)
		}
	}
}
