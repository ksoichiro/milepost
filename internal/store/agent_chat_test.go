package store

import (
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/ksoichiro/milepost/internal/model"
)

func newChat(t *testing.T, s *Store, prefix, prompt string) *model.AgentSession {
	t.Helper()
	a, err := s.CreateAgentChat(t.Context(), "owner", prefix, model.NewAgentChat{
		ConversationID: "33333333-3333-3333-3333-333333333333", Prompt: prompt})
	if err != nil {
		t.Fatalf("CreateAgentChat: %v", err)
	}
	return a
}

// chatMigration is the version of 00021_agent_chat.sql. The test migrates to
// the version before it, fills the old table shape, then runs the rebuild, so
// renumber it together with the file when main takes the number first.
const chatMigration = 21

func TestMigrationAgentChatKeepsTaskSessions(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "fuda.db")
	db, err := openDB(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	provider, err := newMigrationProvider(db)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provider.UpTo(t.Context(), chatMigration-1); err != nil {
		t.Fatal(err)
	}
	const now = "2026-11-02T00:00:00.000000000Z"
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(t.Context(), q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	exec(`INSERT INTO projects (id, prefix, name, created_at, updated_at) VALUES ('p1', 'MOD', 'MOD', ?, ?)`, now, now)
	exec(`INSERT INTO task_types (id, project_id, name, rank, is_default, created_at, updated_at) VALUES ('ty1', 'p1', 'Task', 'a0', 1, ?, ?)`, now, now)
	exec(`INSERT INTO statuses (id, project_id, name, category, rank, is_default, created_at, updated_at) VALUES ('st1', 'p1', 'Todo', 'todo', 'a0', 1, ?, ?)`, now, now)
	exec(`INSERT INTO tasks (id, project_id, number, title, type_id, status_id, rank, created_at, updated_at) VALUES ('t1', 'p1', 1, 'T', 'ty1', 'st1', 'a0', ?, ?)`, now, now)
	exec(`INSERT INTO agent_sessions (id, task_id, claude_session_id, state, actor, created_at, updated_at, attention, resume_count)
		VALUES ('s1', 't1', 'c1', 'idle', 'owner', ?, ?, 'CI failing', 2)`, now, now)
	for i, seq := range []int{1, 2} {
		exec(`INSERT INTO agent_events (id, session_id, seq, source, type, payload, created_at) VALUES (?, 's1', ?, 'claude', 'assistant', '{}', ?)`,
			string(rune('a'+i)), seq, now)
	}
	if _, err := provider.UpTo(t.Context(), chatMigration); err != nil {
		t.Fatal(err)
	}
	var kind, project, title, attention string
	var taskID *string
	var count int
	if err := db.QueryRowContext(t.Context(), `SELECT kind, project_id, title, task_id, attention, resume_count FROM agent_sessions WHERE id = 's1'`).
		Scan(&kind, &project, &title, &taskID, &attention, &count); err != nil {
		t.Fatal(err)
	}
	if kind != "task" || project != "p1" || title != "" || taskID == nil || *taskID != "t1" || attention != "CI failing" || count != 2 {
		t.Errorf("session after up = %q %q %q %v %q %d", kind, project, title, taskID, attention, count)
	}
	var events int
	if err := db.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM agent_events WHERE session_id = 's1'`).Scan(&events); err != nil || events != 2 {
		t.Errorf("events after up = %d, %v", events, err)
	}
	// The foreign key from the events to the sessions survived the rebuild.
	if _, err := db.ExecContext(t.Context(), `INSERT INTO agent_events (id, session_id, seq, source, type, payload, created_at) VALUES ('x', 'nope', 1, 'claude', 'assistant', '{}', ?)`, now); err == nil {
		t.Error("an event of an unknown session was accepted")
	}

	exec(`INSERT INTO agent_sessions (id, task_id, project_id, kind, title, claude_session_id, state, actor, created_at, updated_at)
		VALUES ('c1', NULL, 'p1', 'chat', 'hello', 'cc1', 'idle', 'owner', ?, ?)`, now, now)
	exec(`INSERT INTO agent_events (id, session_id, seq, source, type, payload, created_at) VALUES ('ce', 'c1', 1, 'claude', 'assistant', '{}', ?)`, now)
	if _, err := provider.DownTo(t.Context(), chatMigration-1); err != nil {
		t.Fatal(err)
	}
	var sessions int
	if err := db.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM agent_sessions`).Scan(&sessions); err != nil || sessions != 1 {
		t.Errorf("sessions after down = %d, %v", sessions, err)
	}
	if err := db.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM agent_events`).Scan(&events); err != nil || events != 2 {
		t.Errorf("events after down = %d, %v", events, err)
	}
	if _, err := db.ExecContext(t.Context(), `INSERT INTO agent_sessions (id, task_id, claude_session_id, state, actor, created_at, updated_at)
		VALUES ('c2', NULL, 'cc2', 'idle', 'owner', ?, ?)`, now, now); err == nil {
		t.Error("a session without a task was accepted after down")
	}
}

func TestChatTitle(t *testing.T) {
	t.Parallel()
	if got := chatTitle("  \n\nHow far is feature X?\nmore"); got != "How far is feature X?" {
		t.Errorf("title = %q", got)
	}
	words := strings.TrimSpace(strings.Repeat("word ", 100))
	got := chatTitle(words)
	if n := utf8.RuneCountInString(got); n == 0 || n > 80 || strings.HasSuffix(got, " ") {
		t.Errorf("ascii title = %q (%d runes)", got, n)
	}
	if !strings.HasSuffix(got, "word") {
		t.Errorf("title should be cut on a word boundary: %q", got)
	}
	ja := chatTitle(strings.Repeat("あ", 90))
	if n := utf8.RuneCountInString(ja); n != 80 || !utf8.ValidString(ja) {
		t.Errorf("japanese title has %d runes, valid %v", n, utf8.ValidString(ja))
	}
	if got := chatTitle(" \n "); got != "" {
		t.Errorf("blank title = %q", got)
	}
}

// No space in the last chatTitleWordWindow runes: the title is cut at the
// limit instead of at an earlier space.
func TestChatTitleLongASCIIWithoutNearSpace(t *testing.T) {
	t.Parallel()
	line := "short " + strings.Repeat("x", 100)
	if got := chatTitle(line); got != line[:chatTitleMax] {
		t.Errorf("title = %q, want the first %d runes", got, chatTitleMax)
	}
}

// Full-width spaces and tabs end a word like a half-width space.
func TestChatTitleCutsOnAnyWhiteSpace(t *testing.T) {
	t.Parallel()
	for name, sep := range map[string]string{"full-width space": "\u3000", "tab": "\t"} {
		line := strings.Repeat("あ", 70) + sep + strings.Repeat("い", 30)
		want := strings.Repeat("あ", 70)
		if got := chatTitle(line); got != want {
			t.Errorf("%s: title = %q, want %q", name, got, want)
		}
	}
}

func TestLiveAgentSessionsIncludesChats(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustRepoProject(t, s, "AAA")
	live := newChat(t, s, "AAA", "live")
	stopped := newChat(t, s, "AAA", "stopped")
	setState(t, s, stopped.ID, model.AgentStopped)
	got, err := s.LiveAgentSessions(t.Context())
	if err != nil || len(got) != 1 || got[0].ID != live.ID || got[0].Kind != model.AgentKindChat {
		t.Errorf("live = %+v, %v", got, err)
	}
}

func TestAgentAttentionListsStoppedChatsUntilDone(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustRepoProject(t, s, "AAA")
	idle := newChat(t, s, "AAA", "idle")
	setState(t, s, idle.ID, model.AgentIdle)
	stopped := newChat(t, s, "AAA", "stopped")
	setState(t, s, stopped.ID, model.AgentStopped)
	items, err := s.AgentAttention(t.Context())
	if err != nil || len(items) != 2 {
		t.Fatalf("attention = %+v, %v", items, err)
	}
	if err := s.SetAgentChatDone(t.Context(), stopped.ID, true); err != nil {
		t.Fatal(err)
	}
	items, err = s.AgentAttention(t.Context())
	if err != nil || len(items) != 1 || items[0].SessionID != idle.ID {
		t.Errorf("attention after done = %+v, %v", items, err)
	}
}

func TestAgentAttentionIncludesHelpChat(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	c, err := s.CreateHelpChat(t.Context(), "owner", model.NewAgentChat{
		ConversationID: "33333333-3333-3333-3333-333333333333", Prompt: "how do I use milepost?"})
	if err != nil {
		t.Fatal(err)
	}
	setState(t, s, c.ID, model.AgentIdle)
	items, err := s.AgentAttention(t.Context())
	if err != nil || len(items) != 1 || items[0].SessionID != c.ID || items[0].ProjectPrefix != "" || items[0].Badge != "your_turn" {
		t.Errorf("attention = %+v, %v", items, err)
	}
}

func TestCreateListRenameDeleteAgentChat(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustRepoProject(t, s, "AAA")
	mustRepoProject(t, s, "BBB")
	first := newChat(t, s, "AAA", "first question\nmore")
	second := newChat(t, s, "AAA", "second question")
	newChat(t, s, "BBB", "other project")

	if first.Kind != model.AgentKindChat || first.TaskID != nil || first.Title != "first question" ||
		first.State != model.AgentStarting || first.PermissionMode != "auto" || first.WorktreePath != "" || first.ProjectID == "" {
		t.Errorf("chat = %+v", first)
	}
	list, err := s.ListAgentChats(t.Context(), "AAA", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].ID != second.ID || list[1].ID != first.ID {
		t.Fatalf("list = %+v", list)
	}
	if list[0].Badge != "working" || list[0].Title != "second question" {
		t.Errorf("row = %+v", list[0])
	}
	if _, err := s.ListAgentChats(t.Context(), "NOPE", ""); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown prefix: %v", err)
	}
	if _, err := s.CreateAgentChat(t.Context(), "owner", "NOPE", model.NewAgentChat{Prompt: "x"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("create in unknown prefix: %v", err)
	}
	if _, err := s.CreateAgentChat(t.Context(), "owner", "AAA", model.NewAgentChat{Prompt: " \n"}); !errors.Is(err, ErrInvalid) {
		t.Errorf("blank prompt: %v", err)
	}
	if n := countRows(t, s, `SELECT COUNT(*) FROM events WHERE type = 'agent_session.started' AND task_id IS NULL`); n != 3 {
		t.Errorf("started events without a task = %d, want 3", n)
	}

	if err := s.RenameAgentChat(t.Context(), first.ID, "x"); err != nil {
		t.Fatal(err)
	}
	if got := sessionState(t, s, first.ID); got.Title != "x" {
		t.Errorf("title = %q", got.Title)
	}
	if err := s.RenameAgentChat(t.Context(), first.ID, "  "); !errors.Is(err, ErrInvalid) {
		t.Errorf("blank rename: %v", err)
	}
	if err := s.RenameAgentChat(t.Context(), first.ID, strings.Repeat("あ", chatTitleMax+1)); !errors.Is(err, ErrInvalid) {
		t.Errorf("too long rename: %v", err)
	}
	if err := s.RenameAgentChat(t.Context(), first.ID, strings.Repeat("あ", chatTitleMax)); err != nil {
		t.Errorf("rename at the limit: %v", err)
	}
	mustTask(t, s, "AAA", model.CreateTaskInput{Title: "task"})
	task := newSession(t, s, "AAA-1")
	if err := s.RenameAgentChat(t.Context(), task.ID, "x"); !errors.Is(err, ErrInvalid) {
		t.Errorf("rename of a task session: %v", err)
	}
	if err := s.DeleteAgentChat(t.Context(), task.ID); !errors.Is(err, ErrInvalid) {
		t.Errorf("delete of a task session: %v", err)
	}
	if err := s.RenameAgentChat(t.Context(), "nope", "x"); !errors.Is(err, ErrNotFound) {
		t.Errorf("rename of an unknown session: %v", err)
	}

	for _, c := range []*model.AgentSession{first, second} {
		mustAppend(t, s, c.ID, claudeEvent(1, "assistant", `{}`))
		if err := s.DeleteAgentChat(t.Context(), c.ID); err != nil {
			t.Fatal(err)
		}
	}
	if n := countRows(t, s, `SELECT COUNT(*) FROM agent_events WHERE session_id IN (?, ?)`, first.ID, second.ID); n != 0 {
		t.Errorf("events left after delete = %d", n)
	}
	if list, _ := s.ListAgentChats(t.Context(), "AAA", ""); len(list) != 0 {
		t.Errorf("list after delete = %+v", list)
	}
}

func TestChatDoesNotTouchTaskViews(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	p := mustRepoProject(t, s, "AAA")
	mustTask(t, s, "AAA", model.CreateTaskInput{Title: "work", Status: ptr("Todo")})
	task := newSession(t, s, "AAA-1")
	setState(t, s, task.ID, model.AgentIdle)
	chat := newChat(t, s, "AAA", "question")
	setState(t, s, chat.ID, model.AgentFailed)

	d, err := s.GetTask(t.Context(), mustDisplayID(t, "AAA-1"))
	if err != nil {
		t.Fatal(err)
	}
	if len(d.AgentSessions) != 1 || d.AgentSessions[0].ID != task.ID {
		t.Errorf("task sessions = %+v", d.AgentSessions)
	}
	if d.AgentState == nil || *d.AgentState != "your_turn" {
		t.Errorf("task agent_state = %v", d.AgentState)
	}
	rows, err := s.ListTasks(t.Context(), model.ListOptions{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows.Items) != 1 || rows.Items[0].AgentState == nil || *rows.Items[0].AgentState != "your_turn" {
		t.Errorf("list rows = %+v", rows.Items)
	}
	enableAgentAutoStart(t, s, p.Prefix)
	if got := candidateIDs(t, s, task.CreatedAt); len(got) != 0 {
		t.Errorf("candidates = %v, want none while the task session is live", got)
	}
	// Only the task session counts as working. Attention lists the chat as its
	// own item after the task's, and does not let it replace the task's.
	setState(t, s, chat.ID, model.AgentRunning)
	if n, err := s.WorkingAgentSessions(t.Context()); err != nil || n != 0 {
		t.Errorf("working = %d, %v", n, err)
	}
	if items, err := s.AgentAttention(t.Context()); err != nil || len(items) != 2 ||
		items[0].SessionID != task.ID || items[0].Kind != "task" ||
		items[1].SessionID != chat.ID || items[1].Kind != "chat" {
		t.Errorf("attention = %+v, %v", items, err)
	}
	if _, err := s.CreateAgentSession(t.Context(), "owner", mustDisplayID(t, "AAA-1"), model.NewAgentSession{ConversationID: "x"}); !errors.Is(err, ErrConflict) {
		t.Errorf("second task session: %v", err)
	}
	setState(t, s, task.ID, model.AgentStopped)
	setState(t, s, task.ID, model.AgentFinished)
	// A live chat does not block a new task session.
	if _, err := s.CreateAgentSession(t.Context(), "owner", mustDisplayID(t, "AAA-1"), model.NewAgentSession{ConversationID: "y"}); err != nil {
		t.Errorf("task session next to a live chat: %v", err)
	}
	if repo, err := s.AgentSessionRepo(t.Context(), chat.ID); err != nil || repo != *p.RepoPath {
		t.Errorf("chat repo = %q, %v", repo, err)
	}
}

// A project without a repository can have chats: the manager gives them an
// empty directory of their own (repoless chat design 3.2).
func TestCreateAgentChatWithoutRepoPath(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "NOR")
	mustTask(t, s, "NOR", model.CreateTaskInput{Title: "an idea"})
	a, err := s.CreateAgentChat(t.Context(), "owner", "NOR", model.NewAgentChat{ConversationID: "c", Prompt: "hi", Task: "NOR-1"})
	if err != nil {
		t.Fatal(err)
	}
	if a.SubjectTaskID == nil {
		t.Errorf("chat = %+v, want a subject task", a)
	}
	info, err := s.AgentHostInfo(t.Context(), a.ID)
	if err != nil || info.Worktree != "" {
		t.Errorf("host info = %+v, %v, want no worktree", info, err)
	}
}

// Only a Claude Code chat runs in auto: a Codex chat keeps the value it always
// had, which its read-only sandbox ignores.
func TestCreateAgentChatPermissionModeByBackend(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustRepoProject(t, s, "AAA")
	codex, err := s.CreateAgentChat(t.Context(), "owner", "AAA", model.NewAgentChat{
		Backend: model.AgentBackendCodex, ConversationID: "44444444-4444-4444-4444-444444444444", Prompt: "hi"})
	if err != nil {
		t.Fatal(err)
	}
	if codex.PermissionMode != "manual" {
		t.Errorf("codex chat mode = %q, want manual", codex.PermissionMode)
	}
	help, err := s.CreateHelpChat(t.Context(), "owner", model.NewAgentChat{
		ConversationID: "55555555-5555-5555-5555-555555555555", Prompt: "hi"})
	if err != nil {
		t.Fatal(err)
	}
	if help.PermissionMode != "manual" {
		t.Errorf("help chat mode = %q, want manual", help.PermissionMode)
	}
}

func TestAgentHostInfoChatUsesRepoPath(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	p := mustRepoProject(t, s, "AAA")
	a := newChat(t, s, "AAA", "hi")
	info, err := s.AgentHostInfo(t.Context(), a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if info.Worktree != *p.RepoPath || info.PermissionMode != "auto" || info.Prompt != "hi" {
		t.Errorf("info = %+v", info)
	}
	got, err := s.AgentChatProject(t.Context(), a.ID)
	if err != nil || got.ID != p.ID {
		t.Errorf("AgentChatProject = %+v, %v", got, err)
	}
	mustTask(t, s, "AAA", model.CreateTaskInput{Title: "x"})
	task := newSession(t, s, "AAA-1")
	if _, err := s.AgentChatProject(t.Context(), task.ID); !errors.Is(err, ErrInvalid) {
		t.Errorf("AgentChatProject of a task session = %v, want ErrInvalid", err)
	}
}

func TestChatNeverRecordsResume(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustRepoProject(t, s, "AAA")
	mustTask(t, s, "AAA", model.CreateTaskInput{Title: "task"})
	task := newSession(t, s, "AAA-1")
	chat := newChat(t, s, "AAA", "question")
	reset := float64(time.Now().Add(time.Hour).Unix())
	limit := "Claude usage limit reached|resets at 3pm (Asia/Tokyo)"
	at := time.Now().Add(-time.Minute)
	for _, id := range []string{task.ID, chat.ID} {
		mustAppend(t, s, id, rateEvent(1, "rejected", reset), limitResult(2, at, limit))
	}
	if got := sessionState(t, s, task.ID).ResumeAt; got == nil {
		t.Error("task session resume_at = nil, want a resume time")
	}
	if got := sessionState(t, s, chat.ID).ResumeAt; got != nil {
		t.Errorf("chat resume_at = %v, want none", got)
	}
}

func TestChatListOrderFollowsEventsNotHeartbeats(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustRepoProject(t, s, "AAA")
	older := newChat(t, s, "AAA", "older")
	newer := newChat(t, s, "AAA", "newer")
	mustAppend(t, s, older.ID, claudeEvent(1, "assistant", `{}`))
	seen := time.Now()
	if err := s.UpdateAgentSession(t.Context(), newer.ID, model.AgentSessionUpdate{HostSeenAt: &seen}); err != nil {
		t.Fatal(err)
	}
	list, err := s.ListAgentChats(t.Context(), "AAA", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].ID != older.ID || list[1].ID != newer.ID {
		t.Fatalf("list = %+v, want the chat with the newest event first", list)
	}
	ev, err := s.AgentEvents(t.Context(), older.ID, 0, 100)
	if err != nil || len(ev) == 0 {
		t.Fatalf("events = %+v, %v", ev, err)
	}
	if !list[0].UpdatedAt.Equal(ev[len(ev)-1].CreatedAt) {
		t.Errorf("updated_at = %v, want the newest event's time %v", list[0].UpdatedAt, ev[len(ev)-1].CreatedAt)
	}
	if !list[1].UpdatedAt.Equal(newer.CreatedAt) {
		t.Errorf("updated_at without events = %v, want created_at %v", list[1].UpdatedAt, newer.CreatedAt)
	}
}

func TestChatListBadges(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustRepoProject(t, s, "AAA")
	chat := newChat(t, s, "AAA", "question")
	for _, c := range []struct {
		state model.AgentState
		badge string
	}{
		{model.AgentRunning, "working"},
		{model.AgentRequiresAction, "needs_you"},
		{model.AgentIdle, "your_turn"},
		{model.AgentFailed, "failed"},
		// A chat that stopped after its answer still has it to read.
		{model.AgentStopped, "your_turn"},
	} {
		setState(t, s, chat.ID, c.state)
		list, err := s.ListAgentChats(t.Context(), "AAA", "")
		if err != nil {
			t.Fatal(err)
		}
		if len(list) != 1 || list[0].Badge != c.badge {
			t.Errorf("%s: list = %+v, want badge %q", c.state, list, c.badge)
		}
	}
}

func newTaskChat(t *testing.T, s *Store, prefix, task string) *model.AgentSession {
	t.Helper()
	a, err := s.CreateAgentChat(t.Context(), "owner", prefix, model.NewAgentChat{
		ConversationID: "44444444-4444-4444-4444-444444444444", Prompt: "about " + task, Task: task})
	if err != nil {
		t.Fatalf("CreateAgentChat(%s): %v", task, err)
	}
	return a
}

// subjectMigration is the version of 00022_agent_chat_subject.sql.
const subjectMigration = 22

func TestSubjectMigration(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "fuda.db")
	db, err := openDB(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	provider, err := newMigrationProvider(db)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provider.UpTo(t.Context(), subjectMigration-1); err != nil {
		t.Fatal(err)
	}
	const now = "2026-11-02T00:00:00.000000000Z"
	if _, err := db.ExecContext(t.Context(), `INSERT INTO projects (id, prefix, name, created_at, updated_at) VALUES ('p1', 'MOD', 'MOD', ?, ?)`, now, now); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(t.Context(), `INSERT INTO agent_sessions (id, task_id, project_id, kind, title, claude_session_id, state, actor, created_at, updated_at)
		VALUES ('c1', NULL, 'p1', 'chat', 'hello', 'cc1', 'idle', 'owner', ?, ?)`, now, now); err != nil {
		t.Fatal(err)
	}
	if _, err := provider.UpTo(t.Context(), subjectMigration); err != nil {
		t.Fatal(err)
	}
	var subject *string
	var title string
	if err := db.QueryRowContext(t.Context(), `SELECT subject_task_id, title FROM agent_sessions WHERE id = 'c1'`).Scan(&subject, &title); err != nil {
		t.Fatal(err)
	}
	if subject != nil || title != "hello" {
		t.Errorf("after up: subject %v, title %q", subject, title)
	}
	if _, err := provider.DownTo(t.Context(), subjectMigration-1); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(t.Context(), `SELECT title FROM agent_sessions WHERE id = 'c1'`).Scan(&title); err != nil || title != "hello" {
		t.Errorf("after down: %q, %v", title, err)
	}
	var columns, indexes int
	if err := db.QueryRowContext(t.Context(), `SELECT count(*) FROM pragma_table_info('agent_sessions') WHERE name = 'subject_task_id'`).Scan(&columns); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(t.Context(), `SELECT count(*) FROM sqlite_master WHERE type = 'index' AND tbl_name = 'agent_sessions' AND sql LIKE '%subject_task_id%'`).Scan(&indexes); err != nil {
		t.Fatal(err)
	}
	if columns != 0 || indexes != 0 {
		t.Errorf("after down: %d subject_task_id columns and %d indexes remain, want none", columns, indexes)
	}
}

func TestCreateTaskChat(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustRepoProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "one"})
	a := newTaskChat(t, s, "MOD", "MOD-1")
	if a.SubjectTaskID == nil || a.TaskID != nil || a.Kind != model.AgentKindChat {
		t.Errorf("chat = %+v", a)
	}
}

func TestCreateTaskChatRejectsForeignTask(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustRepoProject(t, s, "MOD")
	mustProject(t, s, "OTH")
	mustTask(t, s, "OTH", model.CreateTaskInput{Title: "other"})
	for _, task := range []string{"OTH-1", "MOD-999"} {
		_, err := s.CreateAgentChat(t.Context(), "owner", "MOD", model.NewAgentChat{ConversationID: "c", Prompt: "hi", Task: task})
		if !errors.Is(err, ErrInvalid) {
			t.Errorf("task %s: err = %v, want ErrInvalid", task, err)
		}
	}
	if list, err := s.ListAgentChats(t.Context(), "MOD", ""); err != nil || len(list) != 0 {
		t.Errorf("chats = %+v, %v", list, err)
	}
}

func TestListAgentChatsByTask(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustRepoProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "one"})
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "two"})
	newTaskChat(t, s, "MOD", "MOD-1")
	newTaskChat(t, s, "MOD", "MOD-1")
	plain := newChat(t, s, "MOD", "plain")
	newTaskChat(t, s, "MOD", "MOD-2")

	list, err := s.ListAgentChats(t.Context(), "MOD", "MOD-1")
	if err != nil || len(list) != 2 || list[0].Task != "MOD-1" || list[1].Task != "MOD-1" {
		t.Fatalf("by task = %+v, %v", list, err)
	}
	all, err := s.ListAgentChats(t.Context(), "MOD", "")
	if err != nil || len(all) != 4 {
		t.Fatalf("all = %+v, %v", all, err)
	}
	for _, c := range all {
		if (c.ID == plain.ID) != (c.Task == "") {
			t.Errorf("chat %s task = %q", c.ID, c.Task)
		}
	}
	if none, err := s.ListAgentChats(t.Context(), "MOD", "MOD-999"); err != nil || len(none) != 0 {
		t.Errorf("unknown task = %+v, %v", none, err)
	}
}

func TestTaskChatInvisibleToTaskViews(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	p := mustRepoProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "one", Status: ptr("Todo")})
	chat := newTaskChat(t, s, "MOD", "MOD-1")
	setState(t, s, chat.ID, model.AgentRunning)
	d, err := s.GetTask(t.Context(), mustDisplayID(t, "MOD-1"))
	if err != nil {
		t.Fatal(err)
	}
	if d.AgentState != nil || len(d.AgentSessions) != 0 {
		t.Errorf("task shows the chat: state %v, sessions %+v", d.AgentState, d.AgentSessions)
	}
	if n, err := s.WorkingAgentSessions(t.Context()); err != nil || n != 0 {
		t.Errorf("working = %d, %v", n, err)
	}
	enableAgentAutoStart(t, s, p.Prefix)
	if got := candidateIDs(t, s, chat.CreatedAt); len(got) != 1 {
		t.Errorf("candidates = %v, want MOD-1", got)
	}
}

func TestDeleteSubjectTaskKeepsChat(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustRepoProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "one"})
	chat := newTaskChat(t, s, "MOD", "MOD-1")
	if err := s.DeleteTask(t.Context(), "owner", mustDisplayID(t, "MOD-1")); err != nil {
		t.Fatal(err)
	}
	var got *model.AgentSession
	err := s.readTx(t.Context(), func(tx *sql.Tx) error {
		var err error
		got, err = agentSessionByID(tx, chat.ID)
		return err
	})
	if err != nil || got.SubjectTaskID != nil {
		t.Errorf("chat after delete = %+v, %v", got, err)
	}
}

func TestAgentChatSubject(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustRepoProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "one"})
	tc := newTaskChat(t, s, "MOD", "MOD-1")
	plain := newChat(t, s, "MOD", "plain")
	if task, err := s.AgentChatSubject(t.Context(), tc.ID); err != nil || task == nil || task.DisplayID != "MOD-1" {
		t.Errorf("task chat subject = %+v, %v", task, err)
	}
	if task, err := s.AgentChatSubject(t.Context(), plain.ID); err != nil || task != nil {
		t.Errorf("plain chat subject = %+v, %v", task, err)
	}
}

func TestSetAgentChatDone(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustRepoProject(t, s, "AAA")
	chat := newChat(t, s, "AAA", "question")
	setState(t, s, chat.ID, model.AgentIdle)
	badge := func() string {
		list, err := s.ListAgentChats(t.Context(), "AAA", "")
		if err != nil || len(list) != 1 {
			t.Fatalf("list = %+v, %v", list, err)
		}
		return list[0].Badge
	}
	if got := badge(); got != "your_turn" {
		t.Fatalf("badge before done = %q", got)
	}

	if err := s.SetAgentChatDone(t.Context(), chat.ID, true); err != nil {
		t.Fatal(err)
	}
	if !sessionState(t, s, chat.ID).Done {
		t.Error("session is not done")
	}
	if got := badge(); got != "" {
		t.Errorf("badge of a done idle chat = %q, want none", got)
	}
	// Done hides only "Your turn": what is happening now still shows.
	setState(t, s, chat.ID, model.AgentRunning)
	if got := badge(); got != "working" {
		t.Errorf("badge of a done chat that works = %q", got)
	}
	setState(t, s, chat.ID, model.AgentFailed)
	if got := badge(); got != "failed" {
		t.Errorf("badge of a done chat that failed = %q", got)
	}

	if err := s.SetAgentChatDone(t.Context(), chat.ID, false); err != nil {
		t.Fatal(err)
	}
	if sessionState(t, s, chat.ID).Done {
		t.Error("session is still done after reopen")
	}

	mustTask(t, s, "AAA", model.CreateTaskInput{Title: "task"})
	task := newSession(t, s, "AAA-1")
	if err := s.SetAgentChatDone(t.Context(), task.ID, true); !errors.Is(err, ErrInvalid) {
		t.Errorf("done of a task session: %v", err)
	}
	if err := s.SetAgentChatDone(t.Context(), "nope", true); !errors.Is(err, ErrNotFound) {
		t.Errorf("done of an unknown session: %v", err)
	}
}

func TestSearchChatsMatchesConversationText(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustRepoProject(t, s, "AAA")
	first := newChat(t, s, "AAA", "alpha topic")
	second := newChat(t, s, "AAA", "beta topic")
	help, err := s.CreateHelpChat(t.Context(), "owner", model.NewAgentChat{
		ConversationID: "44444444-4444-4444-4444-444444444444", Prompt: "help topic"})
	if err != nil {
		t.Fatal(err)
	}
	ev := func(sid string, seq int64, source, typ, payload string) {
		t.Helper()
		if _, err := s.AppendAgentEvents(t.Context(), sid, []model.AgentEvent{{
			SessionID: sid, Seq: seq, Source: source, Type: typ, Payload: []byte(payload), CreatedAt: time.Now()}}); err != nil {
			t.Fatal(err)
		}
	}
	ev(first.ID, 1, "owner", "user", `{"type":"user","message":{"role":"user","content":"Where is the Needle?"}}`)
	ev(second.ID, 1, "claude", "assistant", `{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"found a NEEDLE here"},{"type":"tool_use","name":"Read","input":{"path":"haystack"}}]}}`)
	ev(help.ID, 1, "claude", "assistant", `{"type":"assistant","message":{"content":[{"type":"text","text":"needle in help"}]}}`)

	ids := func(list []model.AgentChat) []string {
		var out []string
		for _, c := range list {
			out = append(out, c.ID)
		}
		return out
	}
	list, err := s.SearchAgentChats(t.Context(), "AAA", "needle")
	if err != nil {
		t.Fatal(err)
	}
	if got := ids(list); len(got) != 2 || got[0] != second.ID || got[1] != first.ID {
		t.Errorf("needle = %v", got)
	}
	// Title matches too, even with no event, and tool input is not searched.
	for q, want := range map[string]int{"ALPHA": 1, "haystack": 0, "nothing": 0, "": 2, "  ": 2} {
		list, err := s.SearchAgentChats(t.Context(), "AAA", q)
		if err != nil || len(list) != want {
			t.Errorf("q=%q: %d chats, %v, want %d", q, len(list), err, want)
		}
	}
	// A LIKE wildcard is a plain character.
	if list, _ := s.SearchAgentChats(t.Context(), "AAA", "%"); len(list) != 0 {
		t.Errorf("%% matched %d", len(list))
	}
	hl, err := s.SearchHelpChats(t.Context(), "needle")
	if err != nil || len(hl) != 1 || hl[0].ID != help.ID {
		t.Errorf("help = %+v, %v", hl, err)
	}
}
