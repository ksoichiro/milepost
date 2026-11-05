# Project Chat Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** The owner can start and reopen AI chats inside a project that read the project's tasks (fuda MCP) and repository (`repo_path`), may create tasks and comments, and may not change the repository.

**Architecture:** A chat is an `agent_sessions` row with `kind = 'chat'`, no task and no worktree. The existing host, stream, events, cards and Agent tab conversation are reused. The store gets a nullable `task_id` plus `project_id`, `kind` and `title`; the manager gets `StartChat` and a chat branch in `resume`; the host passes `--append-system-prompt` and `--disallowedTools` for chats; the web gets an Ask section (Rail, routes, list, form, a conversation extracted from `AgentTab`), a second floating button, palette entries and a shortcut.

**Tech Stack:** Go 1.26, SQLite (`modernc.org/sqlite`), goose, Huma v2, React 19 + TypeScript, TanStack Router and Query, Vitest, Playwright.

**Spec:** `docs/superpowers/specs/2026-11-02-fuda-project-chat-design.md` (read it first; section numbers below refer to it). The agent sessions spec `2026-10-31-fuda-agent-sessions-design.md` still applies.

## Global Constraints

- Chat: `kind = 'chat'`, `task_id` NULL, `worktree_path`, `branch`, `base_commit` empty, never `finished`. A chat whose host ended is `stopped` or `failed`; the next message resumes it.
- Working directory of a chat: the project's current `repo_path`, read when the host info is built. Not stored. 422 when the project has no `repo_path` or it is not a directory.
- Claude flags for a chat, on every start and resume: `--append-system-prompt <text>` and `--disallowedTools Edit,MultiEdit,Write,NotebookEdit`. Permission mode is always `manual`; the start form has no mode.
- Title: the first line of the first prompt, cut to 80 characters (runes, not bytes). Renamable. Blank titles are 422.
- Start waits up to 30 seconds for `system/init` (as tasks); failure marks the session `failed` and answers 502 with the log tail.
- Task-only endpoints answer 422 for a chat: finish, changes, preview, auto-resume cancel. Rename and delete answer 422 for a task session.
- The task list `agent_state`, the Agent tab default, "Start agent", the auto start scheduler (candidates and the working-agent limit) and auto resume look at task sessions only.
- Push and attention: a chat notifies for `needs_you` and `failed` only, never `your_turn`, never usage-limit or resumed texts. `AgentAttention.kind` is `task` or `chat`. A chat's `display_id` is empty and its title is the chat title. Payload title: `Approval needed: <title>`, `Question: <title>`, `Failed: <title>`. Clicking opens `/p/<prefix>/ask/<session id>`.
- Spool and log files of a chat that has been `stopped` or `failed` longer than `log_retention` are removed like a finished session's.
- Web copy, verbatim: Rail label `Ask`; palette `Ask about this project`; palette chat entries `Open chat: <title>`; floating button accessible name `Ask about this project`; form placeholder `Ask about this project`; button `New chat`; new-chat form heading `Ask about <project name> project`; hint `Set the repository path in Settings to ask about the repository`. Shortcut `Shift+Q`.
- Phone floating button: 48px circle, speech bubble icon, 16px from the right. On the Tasks list it sits 12px above the 48px "New task" button; on Milestones (no "New task" button) it takes the bottom slot at 16px. Hidden when the task detail is open and on the Ask pages.
- Migration number: the next free one (`00019` when written, `00021` after `main` gained its own `00019` and `00020`). Renumber if `main` gains one before merge.
- No task IDs in code, comments, commits or docs of this repository. Comments explain why. Files end with a newline. Commits are Conventional Commits in English.

## Review Focus

1. Existing task sessions and their events survive the migration (up and down) with `project_id` backfilled. Pinned in Task 1.
2. A task with a live task session and a chat in the same project: badges, finish, auto start counts and the task's `agent_sessions` list show only the task session. Pinned in Tasks 1 and 2.
3. A Japanese first prompt longer than 80 characters: the title is cut on a rune boundary. Pinned in Task 1.
4. The project's `repo_path` removed or changed after the chat started, then a message is sent: a clear 422, no dead host, the session not left in `starting`. Pinned in Task 3.
5. Deleting a chat while its host is live and its stream is open: the host ends, files go, the stream closes, no orphan. Pinned in Tasks 3 and 4.

---

### Task 1: Store: chat rows, nullable task

**Files:**
- Create: `internal/store/migrations/00021_agent_chat.sql`, `internal/store/agent_chat.go`, `internal/store/agent_chat_test.go`
- Modify: `internal/model/agent.go`, `internal/store/agent.go` (`agentSessionCols`, `scanAgentSession`, readers of `TaskID`), `internal/store/paseo.go` if it reads `TaskID`; every `go build ./...` error the type change causes.

**Interfaces:**
- Produces:
  - `type model.AgentKind string`; `AgentKindTask = "task"`, `AgentKindChat = "chat"`.
  - `model.AgentSession`: `TaskID *string` (`json:"task_id"`, nullable), new `ProjectID string`, `Kind AgentKind`, `Title string` (json `project_id`, `kind`, `title`).
  - `type model.NewAgentChat struct{ ClaudeSessionID, Model, Effort, Prompt string }`.
  - `type model.AgentChat struct{ ID, Title string; State AgentState; Badge string; CreatedAt, UpdatedAt time.Time }`.
  - `func (s *Store) CreateAgentChat(ctx context.Context, actor, prefix string, in model.NewAgentChat) (*model.AgentSession, error)` (state `starting`, permission mode `manual`, title from `chatTitle(in.Prompt)`; writes event `agent_session.started` with the project id and no task; ErrNotFound for an unknown prefix, ErrInvalid for a blank prompt or a project without `repo_path`).
  - `func (s *Store) ListAgentChats(ctx context.Context, prefix string) ([]model.AgentChat, error)` (newest `updated_at` first; `Badge` from the existing `agentBadge` SQL expression).
  - `func (s *Store) RenameAgentChat(ctx context.Context, sessionID, title string) error`
  - `func (s *Store) DeleteAgentChat(ctx context.Context, sessionID string) error` (row and events; ErrInvalid for a task session).
  - `func chatTitle(prompt string) string` (first non-empty line, trimmed, at most 80 runes, cut on a word boundary when one exists in the last 20 runes).

- [x] **Step 1: Write failing tests** in `agent_chat_test.go`:
  - `TestMigrationAgentChatKeepsTaskSessions`: apply up to the previous migration, insert a project, task, task session and two events, migrate, assert the session has `kind='task'`, `project_id` equals the task's project, and both events remain; migrate down and assert chats are gone and `task_id` is `NOT NULL` again (insert with NULL fails).
  - `TestChatTitle`: `"  \n\nHow far is feature X?\nmore"` → `"How far is feature X?"`; 100 ASCII words → at most 80 runes; 90 Japanese characters → exactly 80 runes and valid UTF-8.
  - `TestCreateListRenameDeleteAgentChat`: create two chats in project A and one in B; list A returns two, newest `updated_at` first, with badge `working` while `starting`; rename to `"x"`; blank rename is `ErrInvalid`; `RenameAgentChat` on a task session is `ErrInvalid`; delete removes events (`SELECT COUNT(*) FROM agent_events` is 0).
  - `TestChatDoesNotTouchTaskViews`: a task with a live task session plus a chat in the same project: `GetTask(...).AgentSessions` has one entry, the task list row's `agent_state` is the task session's badge, `AutoStartCandidates` still treats the task as having a live session, and creating a second task session still conflicts only with the task session.
  - `TestCreateAgentChatNeedsRepoPath`: project without `repo_path` → `ErrInvalid`.
- [x] **Step 2: Run** `go test ./internal/store -run 'Chat|Migration' -v`. Expected: FAIL (undefined symbols).
- [x] **Step 3: Migration `00021_agent_chat.sql`** rebuilding `agent_sessions` (create `agent_sessions_new` with `task_id` nullable, `project_id NOT NULL REFERENCES projects(id) ON DELETE CASCADE`, `kind TEXT NOT NULL DEFAULT 'task'`, `title TEXT NOT NULL DEFAULT ''`, and every existing column from migrations 00007 to 00018; copy rows with `project_id` from `tasks`; drop; rename; recreate the indexes). Check how earlier migrations that rebuilt tables handled `agent_events` and the foreign keys pragma, and do the same. Down deletes chats and restores the old shape.
- [x] **Step 4: Implement** the model changes and the four store methods in `agent_chat.go`; add the new columns to `agentSessionCols` and `scanAgentSession`; fix every reader of `TaskID` (`go build ./...`) so a nil task id is handled: task-keyed queries stay inner joins or `task_id = ?` filters, and `loadAgentSessions` and `queryAgentSessions(WHERE state IN liveStates ...)` callers are checked one by one for what a chat means (design section 6).
- [x] **Step 5: Run** `go build ./... && go test ./internal/store -race`. Expected: PASS.
- [x] **Step 6: Commit** `feat(store): add project chat sessions without a task`

### Task 2: Store: attention and push for chats

**Files:**
- Modify: `internal/store/agent.go` (`queryAttention`, `attentionOf`, `pushDue`, and the `attentionOf(tx, a.TaskID)` call sites in `AppendAgentEvents`, `UpdateAgentSession`, `ClearAgentAttention`, `SetAgentAttention`), `internal/model/agent.go`, `internal/push/payload.go`, `internal/store/agent_attention_test.go`, `internal/push/payload_test.go` (find the existing test file name)
- Modify: `web/public/push-sw.js`, `web/src/sw/pushScript.test.ts`

**Interfaces:**
- Consumes: Task 1 model.
- Produces:
  - `model.AgentAttention.Kind string` (`json:"kind" enum:"task,chat"`), and `ChatID string` is not added: the chat's `SessionID` is its id.
  - `func (s *Store) attentionOfSession(tx *sql.Tx, a *model.AgentSession) (*model.AgentAttention, error)`: calls the task path for a task session, the chat path for a chat (each live chat on its own, state not `finished`; `DisplayID` empty; `ProjectPrefix` from the project; `Title` the chat title).
  - `push.Payload` gains `Kind string` (`json:"kind"`) and `SessionID string` (`json:"session_id"`).

- [x] **Step 1: Write failing tests**: `TestAgentAttentionIncludesChats` (a chat in `requires_action` appears with kind `chat`, empty display id, its title; a task session still appears with kind `task`); `TestPushDueChat` (needs_you and failed due; your_turn not due; a limit result with a resume time not due); `TestChatPushOnStateChange` (updating a chat to `requires_action` through `UpdateAgentSession` calls the notifier once with kind `chat`); `TestNewPayloadChat` (titles `Approval needed: <title>`, `Question: <title>`, `Failed: <title>`, tag `agent-<session>-<badge>`, `Kind: "chat"`, `SessionID` set); in `pushScript.test.ts`, a chat payload's notification data carries `kind` and `sessionId`, and a click opens `p/<prefix>/ask/<sessionId>`.
- [x] **Step 2: Run** `go test ./internal/store ./internal/push -run 'Attention|Chat|Payload' -v` and `pnpm --dir web exec vitest run src/sw`. Expected: FAIL.
- [x] **Step 3: Implement** `attentionOfSession` and switch the call sites to it; `queryAttention` returns task items as today plus chat items (a second query appended, ordered after tasks); for chats `pushDue` additionally requires the badge to be `needs_you` or `failed`, and `Resumed` and limit texts never apply (`NewPayload` returns false for a chat with `Resumed`, and for a chat `your_turn`). Set `Kind: "task"` on the task path. In `push-sw.js`, put `kind`, `sessionId` into the notification data and choose the click path by kind.
- [x] **Step 4: Run** the commands of Step 2 plus `go test ./internal/store -race`. Expected: PASS.
- [x] **Step 5: Commit** `feat(push): notify when a project chat needs the owner`

### Task 3: Manager and host: start, resume, delete, files

**Files:**
- Create: `internal/agent/chat.go`, `internal/agent/chat_test.go`, `internal/agent/chat_prompt.tmpl` (embedded)
- Modify: `internal/agent/manager.go` (`HostInfo`, `resume`, `removeSessionFiles`), `internal/agent/host/host.go` (`ClaudeArgs`) and its test, `internal/model/agent.go` (`AgentHostInfo`), `internal/store/agent.go` (`AgentHostInfo` for chats)

**Interfaces:**
- Consumes: Task 1 store methods.
- Produces:
  - `model.AgentHostInfo` gains `AppendSystemPrompt string` (`json:"append_system_prompt"`) and `DisallowedTools []string` (`json:"disallowed_tools"`); both empty for task sessions.
  - `type agent.ChatInput struct{ Prompt, Model, Effort string }`.
  - `func (m *Manager) StartChat(ctx context.Context, actor, prefix string, in ChatInput) (*model.AgentSession, error)` (shares spawn, `waitForInit` and `failStart`; extract the shared parts from `Start` rather than copy them; no worktree arguments for `failStart` on the chat path).
  - `func (m *Manager) DeleteChat(ctx context.Context, sessionID string) error` (stop the host, `waitHostGone`, `Store.DeleteAgentChat`, remove its spool and log).
  - `var agent.ChatDisallowedTools = []string{"Edit", "MultiEdit", "Write", "NotebookEdit"}`.
  - `func ChatSystemPrompt(p *model.Project, defaultLanguage string) string` rendering `chat_prompt.tmpl`.

- [x] **Step 1: Write failing tests**:
  - host: `TestClaudeArgsChat`: with `AppendSystemPrompt: "P"` and `DisallowedTools` the argv contains `--append-system-prompt P` and `--disallowedTools Edit,MultiEdit,Write,NotebookEdit`, on start and on resume; for a task session neither flag appears.
  - `TestChatSystemPrompt`: contains the project name and prefix, the language, "do not implement", "task IDs", mentions `list_tasks`, and the `fuda task list -p <PREFIX>` CLI fallback; falls back to `defaultLanguage` when the project has none.
  - `TestStartChat` (stub spawner, as `manager_test.go` does): session `kind` chat, state moves to `idle` after init, `HostInfo.Worktree` is the project's `repo_path`, mode `manual`, prompt set, both new fields set; a project without a directory `repo_path` → `store.ErrInvalid` and no row left.
  - `TestResumeChatChecksRepoPath`: a `stopped` chat whose `repo_path` directory is gone → `store.ErrInvalid` mentioning the path, state unchanged (not `starting`); with the directory present it resumes with `Resume: true`.
  - `TestHostInfoTaskUnchanged`: a task session's host info has empty new fields.
  - `TestRemoveOldFilesChat`: a `stopped` chat older than `LogRetention` loses its files, a `running` one and a recent `stopped` one keep them.
  - `TestDeleteChatStopsHost`: live host gets stop, files gone, row gone, second delete is `ErrNotFound`.
- [x] **Step 2: Run** `go test ./internal/agent/... -run 'Chat|ClaudeArgs|HostInfo|RemoveOld' -v`. Expected: FAIL.
- [x] **Step 3: Implement.** `Manager.HostInfo` fills the chat fields (repo path from the project, prompt from `ChatSystemPrompt`, the default language the way `internal/mcp/instructions.go` gets it). `resume` gets a chat branch that skips the `finished` and worktree logic and checks `repo_path` is a directory before touching the row. `removeSessionFiles` treats a chat that is not live and whose `updated_at` is older than the cutoff like a finished one. `ClaudeArgs` appends the two flags when set. The template text follows spec 4.5 (six points).
- [x] **Step 4: Verify the flag names** outside the sandbox: `claude --help | grep -iE 'append-system-prompt|disallowedTools'`; if a write tool such as `MultiEdit` exists in the installed version, add it to `ChatDisallowedTools` and its test. Record the result in the commit body.
- [x] **Step 5: Run** `go test ./internal/agent/... -race`. Expected: PASS.
- [x] **Step 6: Commit** `feat(agent): start and resume project chats without a worktree`

### Task 4: Server API

**Files:**
- Modify: `internal/server/api_agent.go`, `internal/server/api_agent_host.go` (if a handler needs the kind), `internal/server/api_agent_test.go`, regenerate `docs/openapi` output and `web/src/api/schema.d.ts` with the existing `make` target the CI `openapi-check` uses (find it in the Makefile).

**Interfaces:**
- Consumes: Tasks 1 and 3.
- Produces (spec 4.2):
  - `POST /api/v1/projects/{prefix}/chats` body `{prompt, model, effort}` (operation `start-project-chat`) → `agentSessionOutput`; 502 on `agent.ErrStartFailed`.
  - `GET /api/v1/projects/{prefix}/chats` (`list-project-chats`) → `{items: []model.AgentChat}`.
  - `PATCH /api/v1/agent-sessions/{sid}` (`rename-agent-chat`) body `{title}` → the session.
  - `DELETE /api/v1/agent-sessions/{sid}` (`delete-agent-chat`) → 204.
  - 422 for chats on `finish`, `changes`, preview URL fill and `auto-resume` cancel; `GET attention` includes chats (Task 2).

- [x] **Step 1: Write failing tests** in `api_agent_test.go` using the existing helpers: start requires the token (same gate as task start), blank prompt 422, unknown prefix 404, project without repo 422; list order and shape; rename 422 on a task session and on a blank title; delete stops the host and the SSE stream of that session ends (`TestDeleteChatEndsStream`); `GET /api/v1/agent-sessions/{sid}/changes` on a chat is 422; finish candidates are task-keyed so need no change; events, messages, answers, interrupt and the stream work for a chat (one table-driven test).
- [x] **Step 2: Run** `go test ./internal/server -run 'Chat' -v`. Expected: FAIL.
- [x] **Step 3: Implement** the four handlers next to the existing ones, using `s.agentGate()` and `mapAgentErr`. Go through every `/agent-sessions/{sid}/...` handler (`go doc`-free: `grep -n agentSessionsBasePath internal/server/*.go`) and add the chat 422 where spec 4.2 says. `Session()` in the manager must not fill `preview_url` for a chat.
- [x] **Step 4: Regenerate** the OpenAPI document and `schema.d.ts`; run `make openapi-check`. Expected: clean.
- [x] **Step 5: Run** `go test ./... -race`. Expected: PASS.
- [x] **Step 6: Commit** `feat(server): add project chat endpoints`

### Task 5: Web: Ask section

**Files:**
- Create: `web/src/features/chat/ChatListPane.tsx`, `ChatForm.tsx`, `ChatPage.tsx`, `ChatToolbar.tsx`, `chat.module.css`, `useChatStart.ts`, and tests next to them
- Create: `web/src/features/agent/Conversation.tsx` (extracted), `web/src/routes/p.$prefix.ask.tsx`, `web/src/routes/p.$prefix.ask.$sessionId.tsx`
- Modify: `web/src/features/agent/AgentTab.tsx`, `web/src/features/agent/toolSummary.ts`, `web/src/features/shell/Rail.tsx` (+ `Rail.test.tsx`), `web/src/api/queries.ts`, `web/src/api/mutations.ts`, `web/src/api/types.ts`, `web/src/features/agent/choices.ts`; the route tree regenerates (`routeTree.gen.ts`).

**Interfaces:**
- Consumes: Task 4 endpoints and regenerated types.
- Produces:
  - `export function Conversation(props: { initial: AgentSession; toolbar: (live: AgentSession, question: boolean) => ReactNode; onStateChange?: (state: string) => void }): JSX.Element`, holding what `AgentTab`'s inner `Conversation` does (stream, timeline, older-event loading, refetch on turn end, resume card, activity bar, message box). `AgentTab` passes `AgentToolbar` and its task refresh; its tests pass unchanged.
  - `queryKeys.projectChats(prefix)`; `useProjectChats(prefix)` (refetch every 10 s while any item's badge is `working` or `needs_you`).
  - `useStartChat()`, `useRenameChat()`, `useDeleteChat()` mutations (invalidate `projectChats` and the session).
  - `choices.ts`: chat model and effort stored under their own keys.

- [x] **Step 1: Write failing tests**: `Rail.test.tsx` (an `Ask` link between Milestones and Settings, `aria-current` on both ask routes); `ChatListPane.test.tsx` (rows newest first with title, badge and relative time; New chat navigates to `/p/X/ask`; Rename and Delete in the row menu, Delete confirms); `ChatForm.test.tsx` (placeholder `Ask about this project`, `Cmd+Enter` sends, Options row holds Model and Effort and remembers them, sending shows `Starting…` then navigates to `/p/X/ask/<id>`, 502 shows the reason; a project without a repository shows the hint and disables the form; unavailable agent sessions show the reason from `useAgentStatus`); `ChatPage.test.tsx` (toolbar shows the title, click renames, Delete button; no Preview, Changes or Merge and finish; a pending permission card is answerable); `toolSummary.test.ts` (`mcp__fuda__create_task` gets a short line, an unknown tool keeps the fallback); `AgentTab.test.tsx` unchanged and green.
- [x] **Step 2: Run** `pnpm --dir web exec vitest run src/features/chat src/features/shell src/features/agent`. Expected: FAIL.
- [x] **Step 3: Implement.** Extract `Conversation` first and make `AgentTab` use it (tests green), then the chat pieces. Desktop: two panes (list about 240px, conversation or form). Under 768px: `/ask` is the list full screen with a New chat button, a chat is full screen with a back arrow and its title in the header, the form is full screen. Follow `MilestonesScreen` for page chrome and `AgentTab.module.css` for the conversation height rules.
- [x] **Step 4: Run** `pnpm --dir web exec vitest run` and `pnpm --dir web lint` and `pnpm --dir web exec tsc --noEmit`. Expected: PASS.
- [x] **Step 5: Commit** `feat(web): add the Ask section for project chats`

### Task 6: Web: entry points and notifications

**Files:**
- Create: `web/src/features/chat/AskFab.tsx`, `AskFab.test.tsx`
- Modify: `web/src/features/tasks/TaskListPage.tsx` and `.module.css`, `web/src/features/milestones/MilestonesScreen.tsx`, `web/src/features/palette/commands.ts`, `CommandPalette.tsx` and tests, the shortcut handler where `Shift+A` is wired (`web/src/features/agent/useAgentStart.tsx`, `web/src/features/shell/AppLayout.tsx`) and the shortcut overlay, `web/src/features/agent/agentPushAlerts.ts` and its test, `web/e2e/agent.spec.ts` (or a new `web/e2e/chat.spec.ts`)

**Interfaces:**
- Consumes: Task 5 routes and hooks.
- Produces: `export function AskFab({ prefix, stacked }: { prefix: string; stacked: boolean }): JSX.Element | null`; `CommandId` gains `"ask"` and `"open-chat"`-style entries built from `useProjectChats` (the three most recent).

- [x] **Step 1: Write failing tests**: `AskFab.test.tsx` (accessible name `Ask about this project`, link to `/p/X/ask?new=true`, `stacked` adds the offset class, hidden when the task detail is open); `TaskListPage` renders it above the New task button and not when `detail` is set; `MilestonesScreen` renders it at the bottom slot; palette: `Ask about this project` is scoped and navigates, `Open chat: <title>` entries appear for the three most recent chats; `Shift+Q` opens the form (and is listed in the overlay) and does nothing inside inputs, like `Shift+A`; `agentPushAlerts`: a chat push closes when that chat is open (match on `sessionId`, route `/p/X/ask/<id>`).
- [x] **Step 2: Run** `pnpm --dir web exec vitest run src/features`. Expected: FAIL.
- [x] **Step 3: Implement.** Check `Shift+Q` is free against the shortcut table and overlay; if not, pick a free key and update the spec's text and the Global Constraints line. The button is hidden at 768px and wider (the phone layout only), like `.fab`. `Toast.module.css` already moves toasts above `data-fab` buttons: give the new button the same attribute and make sure the stack does not hide toasts.
- [x] **Step 4: Add the Playwright flow** in `web/e2e`: with the stub claude, start a chat from the Ask page, answer an approval card, reload and reopen the chat from the list, rename it, delete it; on the phone project, the floating button opens the form. Run `make web-e2e`. Expected: PASS.
- [x] **Step 5: Run** `make ci`. Expected: PASS.
- [x] **Step 6: Commit** `feat(web): add Ask entry points and chat notifications`

### Task 7: Documentation

**Files:**
- Modify: `docs/superpowers/specs/2026-10-31-fuda-agent-sessions-design.md` (one line in 4.2), `docs/superpowers/specs/2026-10-24-fuda-design.md` (section 2 note), `README.md` (a short Ask section), `AGENTS.md` (status paragraph, as the existing ones), this plan (tick the boxes)

- [x] **Step 1: Write** the doc changes listed in spec 4.10, with no task IDs.
- [x] **Step 2: Run** `make ci`. Expected: PASS; quote the result.
- [x] **Step 3: Commit** `docs: describe project chats`

---

Not in this plan, on purpose (spec section 2): chats across projects, AI-written titles, auto resume for chats, "Your turn" notifications for chats, export, and a stub flag assertion (argv is pinned by the `ClaudeArgs` unit test and the manager's host-info tests instead). The project delete path does not exist today (projects are archived), so there is no host to stop there.
