package agent

import (
	"bytes"
	"cmp"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"text/template"
	"time"

	"github.com/ksoichiro/milepost/internal/agent/host"
	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/store"
)

// ChatDisallowedTools are claude's file writing tools, removed from a chat so
// it can read the repository but not change it (project chat design 4.4).
// MultiEdit is listed because claude 2.1.316 still names it among its file
// writing tools; denying a name claude no longer offers does no harm.
// Bash runs in the auto permission mode, where Claude Code's classifier decides
// whether a command needs the owner's approval.
var ChatDisallowedTools = []string{"Edit", "MultiEdit", "Write", "NotebookEdit"}

// ChatAllowedTools returns host.ChatMilepostTools under every name claude gives the
// server. A chat loads the owner's own Claude Code settings instead of the
// embedded plugin, so the tools are named mcp__plugin_milepost_milepost__* when
// milepost was installed as a plugin and mcp__milepost__* after `claude mcp add`.
func ChatAllowedTools() []string {
	out := make([]string, 0, len(toolPrefixes)*len(host.ChatMilepostTools))
	for _, prefix := range toolPrefixes {
		for _, t := range host.ChatMilepostTools {
			out = append(out, prefix+t)
		}
	}
	return out
}

// helpDisallowedTools are claude's tools a help chat may not use: the file
// writing tools and Bash, plus every milepost tool but the documentation one under
// both names claude gives the milepost server. Bash is denied outright instead of
// going through an approval card: a help chat asks the owner for nothing.
func helpDisallowedTools() []string {
	out := slices.Clone(ChatDisallowedTools)
	out = append(out, "Bash")
	for _, prefix := range toolPrefixes {
		for _, t := range host.AllMilepostTools {
			if !slices.Contains(host.HelpMilepostTools, t) {
				out = append(out, prefix+t)
			}
		}
	}
	return out
}

// taskDisallowedTools denies restart_agent_session to a task session under both
// names claude gives the milepost server (see host.TaskMilepostTools for why).
func taskDisallowedTools() []string {
	var out []string
	for _, prefix := range toolPrefixes {
		out = append(out, prefix+"restart_agent_session")
	}
	return out
}

// helpAllowedTools is host.HelpMilepostTools under both server names.
func helpAllowedTools() []string {
	var out []string
	for _, prefix := range toolPrefixes {
		for _, t := range host.HelpMilepostTools {
			out = append(out, prefix+t)
		}
	}
	return out
}

var toolPrefixes = []string{
	"mcp__plugin_milepost_milepost__", "mcp__milepost__",
}

// ChatInput is what the owner chooses when starting a chat. A Claude Code chat
// always runs in model.ChatPermissionMode, so there is no mode to choose.
type ChatInput struct {
	Prompt, Model, Effort string
	// Backend is model.AgentBackendClaude or model.AgentBackendCodex; empty
	// means Claude Code.
	Backend string
	// Task is the display ID of the task the chat asks about; empty for a
	// plain project chat.
	Task string
	// ImageIDs are images uploaded with SavePendingImage, sent with the prompt.
	ImageIDs []string
}

//go:embed chat_prompt.tmpl
var chatPromptTmpl string

// AskInstruction tells claude to ask the owner with AskUserQuestion, which the
// Agent tab shows as buttons, and to draw diagrams as Mermaid, which the web UI
// renders. It is sent on every start and resume, to task sessions and chats
// alike.
//
// The file ends with a newline; it is trimmed so joining it to the chat rules
// does not leave a run of blank lines.
var AskInstruction = strings.TrimRight(askInstructionText, "\n")

//go:embed ask_prompt.txt
var askInstructionText string

// ChatCommandInstruction tells a Claude Code chat how to run commands so that
// the auto mode classifier can check them: commands with variables, loops or
// quoting it cannot check stop on an approval card. Codex has no Read, Grep or
// Glob tools and runs in a read-only sandbox, so its chats do not get it.
var ChatCommandInstruction = strings.TrimRight(chatCommandText, "\n")

//go:embed chat_command_prompt.txt
var chatCommandText string

// The project's name reaches the template as data, never as template source.
var chatPrompt = template.Must(template.New("chat").Parse(chatPromptTmpl))

// ChatSystemPrompt is the text appended to claude's system prompt in a chat
// about project p. Replies are in the project's refine language, or in
// defaultLanguage when it has none, as the MCP instructions tell agents.
// A non-nil subject is the task the chat asks about; it adds the rules for
// checking and improving that task.
func ChatSystemPrompt(p *model.Project, defaultLanguage string, subject *model.Task) string {
	return ChatSystemPromptWithMap(p, defaultLanguage, subject, "")
}

// maxMapLines is how many task lines the chat instructions carry; a larger
// undertaking is cut so the prompt stays small.
const maxMapLines = 200

// RenderTaskMap renders the map of an undertaking for the chat instructions:
// the subject and every descendant, one line each, indented two spaces per
// level. desc must be depth first, as store.Descendants returns it. Lines past
// maxMapLines are replaced by a note saying how many were left out.
func RenderTaskMap(subject model.Task, desc []model.Task) string {
	depth := map[string]int{subject.ID: 0}
	var b strings.Builder
	line := func(t model.Task) {
		b.WriteString(strings.Repeat("  ", depth[t.ID]))
		fmt.Fprintf(&b, "- %s [%s] %s", t.DisplayID, t.StatusName, t.Title)
		if t.Summary != "" {
			b.WriteString(": " + t.Summary)
		}
		b.WriteString("\n")
	}
	line(subject)
	for i, t := range desc {
		if i+1 >= maxMapLines {
			fmt.Fprintf(&b, "(%d more items are left out. Read them with get_task.)\n", len(desc)-i)
			break
		}
		d := 1
		if t.ParentID != nil {
			d = depth[*t.ParentID] + 1
		}
		depth[t.ID] = d
		line(t)
	}
	return b.String()
}

// ChatSystemPromptWithMap is ChatSystemPrompt for a chat about a task whose
// map (RenderTaskMap) is given to the agent. taskMap is ignored without a
// subject.
func ChatSystemPromptWithMap(p *model.Project, defaultLanguage string, subject *model.Task, taskMap string) string {
	return chatSystemPrompt(p, defaultLanguage, subject, taskMap, false)
}

// RepolessChatSystemPrompt is ChatSystemPromptWithMap for a project without a
// repository, whose chats run in an empty directory and work with milepost tasks
// only (repoless chat design 3.3).
func RepolessChatSystemPrompt(p *model.Project, defaultLanguage string, subject *model.Task, taskMap string) string {
	return chatSystemPrompt(p, defaultLanguage, subject, taskMap, true)
}

func chatSystemPrompt(p *model.Project, defaultLanguage string, subject *model.Task, taskMap string, noRepo bool) string {
	lang := defaultLanguage
	if p.RefineLanguage != nil && *p.RefineLanguage != "" {
		lang = *p.RefineLanguage
	}
	if lang == "" {
		lang = "the language the owner writes in"
	}
	var buf bytes.Buffer
	// The template is fixed and its data are strings, so it cannot fail.
	_ = chatPrompt.Execute(&buf, struct {
		Name, Prefix, Language string
		Subject                *model.Task
		Map                    string
		NoRepo                 bool
	}{p.Name, p.Prefix, lang, subject, taskMap, noRepo})
	return buf.String()
}

//go:embed help_prompt.tmpl
var helpPromptTmpl string

var helpPrompt = template.Must(template.New("help").Parse(helpPromptTmpl))

// HelpSystemPrompt is the text appended to the system prompt of a help chat.
// Replies are in the server's default language, or in the language the owner
// writes in when there is none.
func HelpSystemPrompt(defaultLanguage string) string {
	lang := defaultLanguage
	if lang == "" {
		lang = "the language the owner writes in"
	}
	var buf bytes.Buffer
	// The template is fixed and its data is a string, so it cannot fail.
	_ = helpPrompt.Execute(&buf, struct{ Language string }{lang})
	return buf.String()
}

// helpDir returns the working directory of help chats, an empty directory of
// their own so that nothing of the owner's is within reach, and creates it.
func (m *Manager) helpDir() (string, error) {
	dir := m.cfg.HelpDir
	if dir == "" {
		return "", errors.New("help chats have no working directory")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("create help chat directory: %w", err)
	}
	return dir, nil
}

// chatDir returns the working directory of the chats of a project without a
// repository, an empty directory per project, and creates it. Without one the
// host would run claude in the server's own working directory. A project per
// directory keeps what an approved command leaves in one project's chats away
// from the others.
func (m *Manager) chatDir(projectID string) (string, error) {
	if m.cfg.ChatDir == "" || projectID == "" {
		return "", fmt.Errorf("%w: the project has no repository path", store.ErrInvalid)
	}
	dir := filepath.Join(m.cfg.ChatDir, projectID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("create chat directory: %w", err)
	}
	return dir, nil
}

// StartHelpChat records a help chat, a question about milepost itself that belongs
// to no project, and starts its host in an empty directory. Like StartChat it
// waits for claude's system/init and leaves a failed chat and ErrStartFailed
// when the host does not get there. A help chat takes no images with its first
// prompt: those are stored per project.
func (m *Manager) StartHelpChat(ctx context.Context, actor string, in ChatInput) (*model.AgentSession, error) {
	if strings.TrimSpace(in.Prompt) == "" {
		return nil, fmt.Errorf("%w: prompt must not be blank", store.ErrInvalid)
	}
	if in.Task != "" || len(in.ImageIDs) > 0 {
		return nil, fmt.Errorf("%w: a help chat takes no task and no images with its first message", store.ErrInvalid)
	}
	if err := checkBackendChoices(StartInput{Backend: in.Backend, Model: in.Model, Effort: in.Effort}); err != nil {
		return nil, fmt.Errorf("%w: %v", store.ErrInvalid, err)
	}
	runnerID, err := m.chatRunner(ctx, "", cmp.Or(in.Backend, model.AgentBackendClaude))
	if err != nil {
		return nil, err
	}
	if runnerID == model.LocalRunnerID {
		if err := m.needSpawner(m.here("")); err != nil {
			return nil, err
		}
		if _, err := m.helpDir(); err != nil {
			return nil, err
		}
	}
	a, err := m.st.CreateHelpChat(ctx, actor, model.NewAgentChat{
		Backend: in.Backend, ConversationID: newConversationID(in.Backend), Model: in.Model, Effort: in.Effort, Prompt: in.Prompt})
	if err != nil {
		return nil, err
	}
	// Held while the host starts, as in StartChat.
	release, err := m.lockResume(context.WithoutCancel(ctx), a.ID)
	if err != nil {
		return nil, err
	}
	defer release()
	if runnerID != model.LocalRunnerID {
		if err := m.st.UpdateAgentSession(ctx, a.ID, model.AgentSessionUpdate{RunnerID: &runnerID}); err != nil {
			return nil, err
		}
	}
	if a, err = m.st.GetAgentSession(ctx, a.ID); err != nil {
		return nil, err
	}
	pl := m.here("")
	if runnerID != model.LocalRunnerID {
		pl = m.there("", runnerID, "")
	}
	if err := m.launch(ctx, pl, a, "", nil); err != nil {
		return nil, err
	}
	return m.Session(context.WithoutCancel(ctx), a.ID)
}

// repoDir checks that a chat's working directory still exists. The path was
// checked when it was saved, but the directory may have moved since. This is
// a filesystem fact, not a store rule.
func (m *Manager) repoDir(ctx context.Context, repo string) error {
	if repo == "" {
		return fmt.Errorf("%w: the project has no repository path", store.ErrInvalid)
	}
	if m.cfg.RepoReader.CheckDir(ctx, repo) != nil {
		return fmt.Errorf("%w: repository path %s is not a directory on the server", store.ErrInvalid, repo)
	}
	return nil
}

// checkChatDir checks the working directory of a chat of project projectID
// whose repo_path is repo: the repository must still be there, and a project
// without one gets its empty chat directory.
func (m *Manager) checkChatDir(ctx context.Context, projectID, repo string) error {
	if repo == "" {
		_, err := m.chatDir(projectID)
		return err
	}
	if err := m.repoDir(ctx, repo); err != nil {
		return err
	}
	return m.checkRepoPath(repo)
}

// StartChat records a chat about the project, starts its host in the
// project's repository (or in the project's empty chat directory when it has
// none) and waits for claude's system/init, as Start does for a task but with
// no worktree and no task bookkeeping. A host that does not get there leaves a
// failed chat and ErrStartFailed with the reason.
func (m *Manager) StartChat(ctx context.Context, actor, prefix string, in ChatInput) (*model.AgentSession, error) {
	if strings.TrimSpace(in.Prompt) == "" {
		return nil, fmt.Errorf("%w: prompt must not be blank", store.ErrInvalid)
	}
	// A chat has no permission mode: Codex runs it in a read-only sandbox.
	if err := checkBackendChoices(StartInput{Backend: in.Backend, Model: in.Model, Effort: in.Effort}); err != nil {
		return nil, fmt.Errorf("%w: %v", store.ErrInvalid, err)
	}
	p, err := m.st.GetProject(ctx, prefix)
	if err != nil {
		return nil, err
	}
	runnerID, err := m.chatRunner(ctx, p.ID, cmp.Or(in.Backend, model.AgentBackendClaude))
	if err != nil {
		return nil, err
	}
	if runnerID == model.LocalRunnerID {
		if err := m.ensureCheckout(ctx, p); err != nil {
			return nil, err
		}
		repo := ""
		if p.RepoPath != nil {
			repo = *p.RepoPath
		}
		if err := m.checkChatDir(ctx, p.ID, repo); err != nil {
			return nil, err
		}
		if err := m.needSpawner(m.here(repo)); err != nil {
			return nil, err
		}
	}
	if _, err := m.checkPendingImages(p.ID, in.ImageIDs); err != nil {
		return nil, err
	}
	a, err := m.st.CreateAgentChat(ctx, actor, prefix, model.NewAgentChat{
		Backend: in.Backend, ConversationID: newConversationID(in.Backend), Model: in.Model, Effort: in.Effort, Prompt: in.Prompt, Task: in.Task,
		PromptImages: uniqueIDs(in.ImageIDs)})
	if err != nil {
		return nil, err
	}
	if err := m.adoptPendingImages(p.ID, a.ID, in.ImageIDs); err != nil {
		m.failBeforeWorktree(context.WithoutCancel(ctx), a.ID, err.Error())
		return nil, err
	}
	// Held while the host starts so a delete waits for it instead of racing it:
	// it then finds the host tracked, or the chat failed, never a row that
	// failStart is about to update.
	release, err := m.lockResume(context.WithoutCancel(ctx), a.ID)
	if err != nil {
		return nil, err
	}
	defer release()
	// The row is visible before the slot is taken, so a delete may have won the
	// race. Starting a host for a deleted chat would leave it running.
	if runnerID != model.LocalRunnerID {
		if err := m.st.UpdateAgentSession(ctx, a.ID, model.AgentSessionUpdate{RunnerID: &runnerID}); err != nil {
			return nil, err
		}
	}
	if a, err = m.st.GetAgentSession(ctx, a.ID); err != nil {
		return nil, err
	}
	pl, err := m.sessionPlace(ctx, a)
	if err != nil {
		return nil, err
	}
	// After the store has accepted the task, so a refused one costs no fetch.
	// The chat is told to compare the task with origin, not with whatever
	// the checkout last fetched.
	if in.Task != "" && pl.repo != "" {
		pl.worktrees.Fetch(ctx, pl.repo)
	}
	if err := m.launch(ctx, pl, a, pl.repo, nil); err != nil {
		return nil, err
	}
	return m.Session(context.WithoutCancel(ctx), a.ID)
}

// DeleteChat stops the chat's host, waits until it is gone, and removes the
// chat with its events, spool and log. A task session is store.ErrInvalid.
func (m *Manager) DeleteChat(ctx context.Context, sessionID string) error {
	// Held to the end: a message sent meanwhile waits, then finds no chat
	// instead of starting a host and a spool for one being removed.
	release, err := m.lockResume(ctx, sessionID)
	if err != nil {
		return err
	}
	defer release()
	a, err := m.st.GetAgentSession(ctx, sessionID)
	if err != nil {
		return err
	}
	// Checked before the stop: a task session's host must not be ended here.
	if a.Kind != model.AgentKindChat {
		return fmt.Errorf("%w: agent session %s is not a chat", store.ErrInvalid, sessionID)
	}
	// A host left running would keep polling a session that no longer exists.
	if m.chatHostMayRun(a) && !m.stopAndWait(ctx, *a) {
		return fmt.Errorf("%w: the chat's agent did not stop, try again", store.ErrConflict)
	}
	if err := m.st.DeleteAgentChat(ctx, sessionID); err != nil {
		return err
	}
	m.forgetSession(sessionID)
	m.Notify(sessionID)
	return nil
}

// forgetSession drops the in-memory host of a session that was deleted and
// removes its spool and log. The row is gone already, so a file left behind is
// only logged; RemoveOldFiles takes it once it is as old as the retention.
func (m *Manager) forgetSession(sessionID string) {
	m.mu.Lock()
	delete(m.procs, sessionID)
	m.mu.Unlock()
	if m.cfg.LogDir == "" {
		return
	}
	for _, suffix := range sessionFileSuffixes {
		if err := os.Remove(filepath.Join(m.cfg.LogDir, sessionID+suffix)); err != nil && !errors.Is(err, os.ErrNotExist) {
			slog.Warn("remove agent session file", "session", sessionID, "file", sessionID+suffix, "err", err)
		}
	}
}

// CancelAutoResume clears the resume time of a task session. A chat has no
// automatic resume, so it is store.ErrInvalid. The check is not in the store
// because Interrupt clears the resume of a chat through the same store call.
func (m *Manager) CancelAutoResume(ctx context.Context, sessionID string) error {
	a, err := m.st.GetAgentSession(ctx, sessionID)
	if err != nil {
		return err
	}
	if a.Kind == model.AgentKindChat {
		return fmt.Errorf("%w: a chat has no automatic resume", store.ErrInvalid)
	}
	return m.st.ClearAgentResume(ctx, sessionID)
}

// SetChatDone marks a chat done or reopens it. Marking an idle chat done also
// stops its host, since nobody is going to answer it: the next message resumes
// the conversation like for any stopped chat. A chat that is working or waits
// for an approval keeps its host. A task session is store.ErrInvalid.
func (m *Manager) SetChatDone(ctx context.Context, sessionID string, done bool) error {
	a, err := m.st.GetAgentSession(ctx, sessionID)
	if err != nil {
		return err
	}
	if a.Kind != model.AgentKindChat {
		return fmt.Errorf("%w: agent session %s is not a chat", store.ErrInvalid, sessionID)
	}
	if err := m.st.SetAgentChatDone(ctx, sessionID, done); err != nil {
		return err
	}
	if done && a.State == model.AgentIdle && m.chatHostMayRun(a) && !m.stopAndWait(ctx, *a) {
		return fmt.Errorf("%w: the chat is marked done but its agent did not stop", store.ErrConflict)
	}
	m.Notify(sessionID)
	return nil
}

// chatHostMayRun reports whether a host may still be running for the chat: this
// server tracks one, or one that survived a restart polled within
// hostStaleAfter. hostGone is not used since it measures from the server's
// start, which would make the owner wait out the stale window to delete a chat
// whose row says running but whose host is gone. A host that only just
// vanished is stopped needlessly at worst, as it ends on the 404 anyway.
// A host StartChat is spawning needs no case: DeleteChat holds the chat's
// resuming slot, which StartChat holds until the host is tracked or has failed.
func (m *Manager) chatHostMayRun(a *model.AgentSession) bool {
	if m.hostAlive(a.ID) || m.queue.Polling(a.ID) {
		return true
	}
	switch a.State {
	case model.AgentStarting, model.AgentRunning, model.AgentRequiresAction, model.AgentIdle:
		return a.HostSeenAt != nil && time.Since(*a.HostSeenAt) <= hostStaleAfter
	}
	return false
}

// chatFilesExpired reports whether a chat's spool and log may go: a chat is
// never finished, so one that has been stopped or failed for longer than the
// retention counts as one.
func chatFilesExpired(a *model.AgentSession, cutoff time.Time) bool {
	return slices.Contains([]model.AgentState{model.AgentStopped, model.AgentFailed}, a.State) && a.UpdatedAt.Before(cutoff)
}
