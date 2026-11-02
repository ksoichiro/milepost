# fuda task ask Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Let the owner start a project chat about one task (an "Ask" tab in the task detail, and buttons on a Refine objection and in the task header), with the task named in the agent's instructions and two server rules that stop the agent from starting the task or overwriting a task Refine still handles.

**Architecture:** A task chat is a project chat (`kind = chat`, `task_id` NULL) with a new nullable `subject_task_id`. Existing task-keyed queries therefore never see it. The agent ID reaches the server in an `X-Fuda-Agent` header (set from `FUDA_AGENT_ID` by the shared client), a middleware puts it into the request context, and `Store.UpdateTask` applies the two rules. The web reuses `Conversation` and the chat form.

**Tech Stack:** Go 1.26, SQLite/goose, chi + Huma, cobra, React 19 + TypeScript + Vite, vitest + MSW, Playwright.

**Spec:** `docs/superpowers/specs/2026-11-03-fuda-task-ask-design.md` (builds on `2026-11-02-fuda-project-chat-design.md`).

## Global Constraints

- Tests first: write each test, see it fail, implement, see it pass, then commit. Never weaken a failing test.
- Commits: English Conventional Commits, one per task, ending with `Co-Authored-By: Claude Sonnet 5.5 <noreply@anthropic.com>`. Inside the Bash sandbox `git commit` needs `dangerouslyDisableSandbox: true` (GPG). Never `--no-gpg-sign`.
- Never write fuda task IDs (such as `FUDA-12`) into code, tests, docs, commits, branches or PR text.
- Files end with a newline. Comments explain why, not what. UI labels are English.
- `task_id` stays NULL for task chats. Do not change any query keyed by `task_id`.
- Migration is `00022_agent_chat_subject.sql` (`origin/main` ends at 00021).
- `X-Fuda-Agent` is only trusted when it names an existing chat session whose `subject_task_id` is the task being edited.
- Rule texts (exact): 422 `A chat about a task cannot start work on it`; 409 `A Refine proposal is pending for this task`.
- Status rule: target status category `in_progress` (`model.CategoryInProgress`). Body rule: applies to `title`, `body` and `clear_body` changes only, when the task's newest refinement (by `started_at DESC, id DESC`) is `running`, or is `succeeded` with `dismissed_at IS NULL AND applied_at IS NULL`. An auto-applied, unreviewed result does not block.
- Web tab key is `q`. `Shift+Q` belongs to the project chat.
- After API changes run `make openapi`; `make ci` must pass before the last commit of each task that changes Go or web code, and its result is quoted when the task is reported done.

## Review Focus

- A task chat must not show in the task row's `agent_state`, task detail `agent_sessions`, attention for tasks, auto start counts, or Merge and finish (`TestTaskChatInvisibleToTaskViews`, Task 1).
- Deleting the subject task leaves the chat alive as a plain project chat (`subject_task_id` NULL) (Task 1).
- A `task` from another project, or an unknown display ID, is a 422 and creates nothing (Task 2).
- A restarted or resumed chat rebuilds the subject block from the stored column, not from the start request (Task 2).
- The owner's own edits, Refine Apply and edits by other chats or sessions are never blocked, even with a spoofed or stale `X-Fuda-Agent` (Task 3).
- The agent sees a readable refusal text through the MCP tool and the CLI (Task 3).
- The Ask tab shows with zero sessions, keeps `?tab=ask` on reload, and an old `?tab=agent` without sessions still falls back to Detail (Task 5).

---

### Task 1: Store, model and migration

**Files:**
- Create: `internal/store/migrations/00022_agent_chat_subject.sql`
- Modify: `internal/model/agent.go` (`AgentSession`, `NewAgentChat`, `AgentChat`), `internal/store/agent.go` (`agentSessionCols`, `scanAgentSession`), `internal/store/agent_chat.go` (`CreateAgentChat`, `ListAgentChats`)
- Test: `internal/store/agent_chat_test.go`

**Interfaces:**
- Produces: `model.AgentSession.SubjectTaskID *string` (`json:"subject_task_id"`); `model.NewAgentChat.Task string` (a display ID, may be empty); `model.AgentChat.Task string` (`json:"task,omitempty"`, the subject's display ID); `func (s *Store) ListAgentChats(ctx context.Context, prefix string, task string) ([]model.AgentChat, error)` (new third parameter, `""` means all); `func (s *Store) AgentChatSubject(ctx context.Context, sid string) (*model.Task, error)` (nil task, nil error when none).

- [x] **Step 1: Write the failing tests** in `agent_chat_test.go`, using `newTestStore`, `newChat` style helpers and the `UpTo/DownTo` pattern of `TestChatMigration*`:
  - `TestSubjectMigration`: `UpTo(21)`, insert a chat row, `UpTo(22)`: row survives with `subject_task_id` NULL; `DownTo(21)` succeeds.
  - `TestCreateTaskChat`: project MOD, task MOD-1; `CreateAgentChat(ctx, "owner", "MOD", model.NewAgentChat{..., Task: "MOD-1"})` returns a session with `SubjectTaskID` set and `TaskID` nil.
  - `TestCreateTaskChatRejectsForeignTask`: a task of project OTH, and `Task: "MOD-999"`: both return `ErrInvalid`, and no row is inserted.
  - `TestListAgentChatsByTask`: two chats about MOD-1, one plain, one about MOD-2; `ListAgentChats(ctx,"MOD","MOD-1")` returns the two, each with `Task == "MOD-1"`; with `""` all four and the plain one has empty `Task`.
  - `TestTaskChatInvisibleToTaskViews`: after a chat about MOD-1 is `running`, `GetTask` shows `agent_state == nil` and empty `agent_sessions`, `WorkingAgentSessions` is 0, and `AutoStartCandidates` still includes MOD-1.
  - `TestDeleteSubjectTaskKeepsChat`: delete MOD-1; `GetAgentSession` still works and `SubjectTaskID` is nil.
  - `TestAgentChatSubject`: returns the task for a task chat and nil for a plain chat.
- [x] **Step 2: Run** `go test ./internal/store -run 'Subject|TaskChat|ChatByTask' -v`. Expected: FAIL to compile or fail on missing symbols.
- [x] **Step 3: Write the migration** `ALTER TABLE agent_sessions ADD COLUMN subject_task_id TEXT REFERENCES tasks(id) ON DELETE SET NULL;` with an index `agent_sessions_subject (subject_task_id)`. Down: drop the index, then rebuild without the column in the same style as 00021 (or `DROP COLUMN` if the SQLite in `modernc.org/sqlite` accepts it with the foreign key; verify with the migration test).
- [x] **Step 4: Implement** the model fields; append `subject_task_id` to `agentSessionCols` and `&a.SubjectTaskID` to `scanAgentSession`; in `CreateAgentChat` resolve `in.Task` with `taskByDisplayID(tx, ...)` inside the transaction, require `t.ProjectID == p.ID` else `fmt.Errorf("%w: ...", ErrInvalid)`, and add the column to the INSERT; in `ListAgentChats` select the subject's display ID (join `tasks` and `projects` for `prefix-number`) and add `AND a.subject_task_id = ?` when `task != ""` (resolve the display ID to the internal ID first, unknown ID returns an empty list); implement `AgentChatSubject`. Fix all callers of `ListAgentChats` (`internal/server/api_agent.go`, tests) to pass `""`.
- [x] **Step 5: Run** `go test ./internal/store -race` and `go build ./...`. Expected: PASS.
- [x] **Step 6: Commit** `feat(store): link a project chat to the task it asks about`.

### Task 2: Chat start API, fetch and the agent's instructions

**Files:**
- Modify: `internal/server/api_agent.go` (`chatStartRequest`, `chatListInput`, the two handlers), `internal/agent/chat.go` (`ChatInput`, `ChatSystemPrompt`, `StartChat`), `internal/agent/chat_prompt.tmpl`, `internal/agent/manager.go` (`HostInfo`, chat branch ~178-205), `internal/agent/worktree.go` (`Fetch`)
- Test: `internal/agent/chat_test.go`, `internal/server/api_agent_test.go`
- Generated: `web/openapi.json`, `web/src/api/schema.d.ts`

**Interfaces:**
- Consumes: Task 1's `NewAgentChat.Task`, `ListAgentChats(ctx, prefix, task)`, `AgentChatSubject`.
- Produces: `chatStartRequest.Task string` (`json:"task,omitempty"`); `chatListInput.Task string` (`query:"task"`); `agent.ChatInput.Task string`; `func ChatSystemPrompt(p *model.Project, defaultLanguage string, subject *model.Task) string` (nil subject gives today's text); `func (w Worktrees) Fetch(ctx context.Context, repo string)` (30 s timeout, error ignored, like `base`).

- [x] **Step 1: Write the failing tests.**
  - `TestChatSystemPromptWithSubject` (chat_test.go): with a subject `MOD-1` titled `Tidy the header`, the text contains the display ID, the title, `get_task`, `in_progress`, `update_task`, and "start an agent session"; with nil subject it equals the old output.
  - `TestStartChatAboutTask` (using `newStartEnv`, `addChatProject`, stub `Worktrees.Git` recording calls): the session has `SubjectTaskID`; `git fetch origin` ran in `repo_path` before the host started; `HostInfo(...).AppendSystemPrompt` contains the subject block; a second `HostInfo` after `UpdateTask` renamed the title shows the new title (built from the stored column every time).
  - `TestStartChatAboutForeignTask` (422 from the store, no process spawned, no fetch).
  - Server: `TestStartProjectChatWithTask` (POST with `task: "MOD-1"` returns 200 and `subject_task_id` set), `TestStartProjectChatWithUnknownTask` (422), `TestListProjectChatsFilterByTask` (`?task=MOD-1` returns only task chats, each with `task`).
- [x] **Step 2: Run** `go test ./internal/agent ./internal/server -run 'Subject|AboutTask|WithTask|FilterByTask' -v`. Expected: FAIL.
- [x] **Step 3: Implement.** Template: add a `{{if .Subject}}` block with the four points of spec 4.3 (read the task including comments and newest Refine proposal and objection; purpose is checking and improving, never `in_progress`; reflect the outcome with `update_task` plus a comment, comment only if refused; code changes mean the owner starts an agent session). `StartChat`: after `repoDir`, call `m.cfg.Worktrees.Fetch(ctx, repo)` only when `in.Task != ""`, pass `Task` into `NewAgentChat`. `HostInfo`: for a chat call `AgentChatSubject` and pass it to `ChatSystemPrompt`. Handlers: wire `Task` through, return 422 via `mapErr`.
- [x] **Step 4: Run** `make openapi && go test -race ./internal/agent ./internal/server`. Expected: PASS, and `git diff --stat` shows the two generated files changed.
- [x] **Step 5: Commit** `feat(agent): start a project chat about a task`.

### Task 3: Telling the server which agent writes, and the two rules

**Files:**
- Modify: `internal/client/client.go` (`Client`, `New`, `do`, `doRaw`), `internal/cli/root.go:97` (client construction), `internal/server/server.go` (middleware above `registerAPI`), `internal/store/task.go` (`UpdateTask`), `internal/server/errors.go` only if the message needs a change
- Create: `internal/store/agentctx.go`
- Test: `internal/client/client_test.go`, `internal/store/task_test.go` (or `agent_chat_rules_test.go`), `internal/server/api_task_test.go`, `internal/mcp/mcp_test.go`, `internal/cli/cli_test.go`

**Interfaces:**
- Produces: `func WithAgentSession(ctx context.Context, sessionID string) context.Context` and unexported `agentSessionFrom(ctx) string` in `internal/store/agentctx.go`; `func (c *Client) WithAgent(id string) *Client` (returns the client itself after setting the id, or a copy); header `X-Fuda-Agent`.

- [x] **Step 1: Write the failing tests.**
  - Client: `TestAgentHeader` (sent on `do` and `doRaw` when set, absent when empty), like `TestHeaders`.
  - Store rules (`newTestStore`, project MOD, tasks MOD-1 and MOD-2, a task chat `c1` about MOD-1, a plain chat `c0`, a task session):
    - `TestChatCannotStartSubjectTask`: `UpdateTask` with `WithAgentSession(ctx, c1.ID)` and `Status: "In Progress"` on MOD-1 returns `ErrInvalid` with the exact text; the same call on MOD-2, and the same call with `c0`, with the task session ID, with no session, and with an unknown ID, all succeed.
    - `TestChatMayChangeOtherStatus`: moving MOD-1 to a `waiting`-category status, or to Done, succeeds.
    - `TestChatBodyRuleByRefineState`: table over the newest refinement: none, running, succeeded unapplied undismissed, succeeded dismissed, succeeded applied, succeeded auto-applied unreviewed, failed. Expected block only for the first two of those that spec 4.4 lists (running, unapplied). Body, title and `ClearBody` are blocked with `ErrConflict` and the exact text; `Priority` change and `AddComment` are never blocked.
    - `TestApplyRefinementIgnoresChatRule`: `ApplyRefinement` on MOD-1 still works (it goes through `updateTaskTx`, outside the rule).
  - Server: `TestAgentHeaderReachesStore` (PATCH `/api/v1/tasks/MOD-1` with `X-Fuda-Agent: <task chat id>` and status in progress returns 422 with the detail text; without the header 200).
  - MCP: `TestUpdateTaskRefusalIsReadable` (`update_task` through `newSession` with a client carrying the agent id returns `IsError` text containing `422` and the rule text).
  - CLI: `TestCLISendsAgentHeader` (with `FUDA_AGENT_ID` set, `fuda task update` sends the header; add `FUDA_AGENT_ID` to the env list `runCLIErr` clears).
- [x] **Step 2: Run** `go test ./internal/client ./internal/store ./internal/server ./internal/mcp ./internal/cli -run 'Agent|Chat|Refusal' -v`. Expected: FAIL.
- [x] **Step 3: Implement.** Client: field `agent string`, set the header in `do` and `doRaw` when non-empty; `root.go` sets it from `os.Getenv("FUDA_AGENT_ID")` after `client.New`; the host's own client (`internal/cli/agent_host.go:85`) does not. Server: `r.Use` middleware before `registerAPI` that copies the header into `store.WithAgentSession`. Store: in `UpdateTask`'s transaction, before `updateTaskTx`, if `agentSessionFrom(ctx)` names a chat with `subject_task_id` equal to the task's ID, apply the status rule (resolve the status category with `resolveStatus`) and the body rule (one query on the newest refinement). Anything else is a no-op.
- [x] **Step 4: Run** `go test -race ./...`. Expected: PASS.
- [x] **Step 5: Commit** `feat(store): keep a task chat from starting or overwriting its task`.

### Task 4: Web data layer and the chat form for a task

**Files:**
- Modify: `web/src/api/queries.ts` (add `useTaskChats`), `web/src/api/mutations.ts` (`useStartChat` input carries `task`), `web/src/features/chat/ChatForm.tsx`, `web/src/features/chat/useChatStart.ts`, `web/src/test/handlers.ts`
- Test: `web/src/features/chat/ChatForm.test.tsx`, `web/src/features/chat/useChatStart.test.tsx` (create if missing)

**Interfaces:**
- Produces: `useTaskChats(prefix: string, task: string, enabled = true)` (key `["projects", prefix, "chats", "task", task]`, `GET /api/v1/projects/{prefix}/chats` with `params.query: { task }`, same polling as `useProjectChats`); `ChatForm` props `{ prefix: string; task?: { id: string; title: string }; initialPrompt?: string; onStarted?: (sessionId: string) => void; heading?: string }`; `useChatStart(prefix, opts?: { task?: string; onStarted?: (sessionId: string) => void })` (with `onStarted` set it does not navigate to `/p/$prefix/ask/$sessionId`).

- [x] **Step 1: Write failing tests.**
  - `useTaskChats` requests with `?task=MOD-1` and is refreshed by `invalidateQueries({queryKey: queryKeys.projectChats(prefix)})`.
  - `ChatForm` with `task` and `initialPrompt` shows the prompt text, the heading "Ask about this task", the explanation sentence and the approval-card note of spec 4.6, sends `{prompt, task}` on Cmd+Enter, calls `onStarted(id)` and does not navigate.
  - Without `task` the form behaves as before (existing tests unchanged).
- [x] **Step 2: Run** `pnpm --dir web test -- ChatForm useChatStart`. Expected: FAIL.
- [x] **Step 3: Implement** the hook, props and the `task` field in the start input (`ChatStartInput` already comes from the regenerated schema).
- [x] **Step 4: Run** `pnpm --dir web test` and `pnpm --dir web lint`. Expected: PASS.
- [x] **Step 5: Commit** `feat(web): let the chat form start a chat about a task`.

### Task 5: The Ask tab

**Files:**
- Create: `web/src/features/task-detail/AskTab.tsx`, `web/src/features/task-detail/AskTab.test.tsx`
- Modify: `web/src/features/tasks/search.ts` (`detailTabs`), `web/src/features/task-detail/TaskDetail.tsx` (tab bar, `q`, stale-tab effect, `fill` class), `web/src/components/ShortcutOverlay.tsx`, `README.md` key table, `web/src/features/task-detail/TaskDetail.test.tsx`

**Interfaces:**
- Consumes: Task 4's `useTaskChats`, `ChatForm`, `Conversation` (`web/src/features/agent/Conversation.tsx`), `ChatToolbar`, `useRenameChat`, `useDeleteChat`.
- Produces: `AskTab({ task, requested, prompt }: { task: TaskDetail; requested?: string; prompt?: string })`; `detailTabs = ["detail","agent","ask"]`; the `session` search param is shared with the Agent tab.

- [x] **Step 1: Write failing tests.**
  - `AskTab.test.tsx` (MSW + `renderWithProviders`): no chats shows the form with the explanation and a prefilled prompt naming the task ID and title; with chats it renders the newest conversation, a select lists older ones, "New chat" returns to the form, rename and delete work and deleting stays on the tab; `repo_path` missing shows the chat hint; unavailable agent sessions show the reason.
  - `TaskDetail.test.tsx`: the tab bar always shows Detail, Agent (only with sessions) and Ask; `q` switches to Ask and back, and is ignored in inputs; `?tab=ask` survives reload; `?tab=agent` without sessions still falls back to Detail; update `tabsHiddenWithoutSessions` and `agentTabWithoutSessionsFallsBackToDetail` accordingly.
  - `ShortcutOverlay`: a `q` row.
- [x] **Step 2: Run** `pnpm --dir web test -- AskTab TaskDetail ShortcutOverlay`. Expected: FAIL.
- [x] **Step 3: Implement.** `AskTab` uses `useTaskChats`, shows the newest chat in `Conversation` with `ChatToolbar` (Delete goes back to the form instead of `/ask`), a banner line "Ask: the agent reads this task and the repository and does not start work", and a select like the Agent tab's. The tab bar renders always, the Agent button only when `hasSessions`. A needs-you chat marks the tab label (reuse `AgentBadge` state).
- [x] **Step 4: Run** `pnpm --dir web test && pnpm --dir web lint`. Expected: PASS.
- [x] **Step 5: Commit** `feat(web): add an Ask tab to the task detail`.

### Task 6: Entries from the Refine card and the header, and the list label

**Files:**
- Modify: `web/src/features/refine/RefineCard.tsx` (objection block ~95-102), `web/src/features/task-detail/TaskHeader.tsx` (button row ~58-105; new prop `onAsk(): void`), `web/src/features/task-detail/TaskDetail.tsx` (wire `onAsk`, hold the prefill), `web/src/features/chat/ChatListPane.tsx` (row meta)
- Create: `web/src/features/task-detail/askPrompt.ts`
- Test: `web/src/features/refine/RefineCard.test.tsx`, `web/src/features/task-detail/TaskDetail.test.tsx`, `web/src/features/chat/ChatListPane.test.tsx`, `web/src/features/task-detail/askPrompt.test.ts`

**Interfaces:**
- Produces: `askPrompt(task: { display_id: string; title: string }, objection?: { kind: string; reason: string }): string` (English text: a short request to check the task, the task ID and title, and, when given, "Refine objection (<label>):" with the reason).

- [x] **Step 1: Write failing tests.** `askPrompt` with and without an objection; `RefineCard` with an objection shows a button "Ask about this" that navigates to `?tab=ask` with the prompt in the form, and shows no such button without an objection; header button "Ask about this" does the same without an objection; `ChatListPane` row for a task chat shows the task ID as a link to `/p/$prefix/tasks/$id?tab=ask`, a plain chat shows none.
- [x] **Step 2: Run** `pnpm --dir web test -- askPrompt RefineCard TaskDetail ChatListPane`. Expected: FAIL.
- [x] **Step 3: Implement.** The prefill travels in router state (`navigate({ ..., state })`) or a small module-level store, whichever keeps `?tab=ask` shareable; the Ask tab reads it once and clears it.
- [x] **Step 4: Run** `make web-lint web-test` (or the `pnpm --dir web` equivalents). Expected: PASS.
- [x] **Step 5: Commit** `feat(web): open the task Ask tab from a Refine objection and the header`.

### Task 7: End-to-end flow and documentation

**Files:**
- Create: `web/e2e/task-ask.spec.ts`
- Modify: `AGENTS.md` (paragraph after the project chat one, ~line 163), `README.md` (the `## Ask` section), `docs/superpowers/specs/2026-11-02-fuda-project-chat-design.md` and `2026-10-31-fuda-agent-sessions-design.md` (one-line pointers to the new spec), the plan checkboxes in this file

- [x] **Step 1: Write the e2e test** with the stub claude (`STUB-APPROVE` in the prompt as `chat.spec.ts` does): create a task through the API, open it, press `q`, fill the prompt, send, expect `Needs you`, Allow, expect `Your turn`, reload and see the conversation on the tab, check the task row has no agent badge, and check the chat in the Ask page list carries the task label. Clean up chats in `afterEach` like `chat.spec.ts`.
- [x] **Step 2: Run** `make web-e2e`. Expected: PASS.
- [x] **Step 3: Update the docs** (status paragraph, README, pointers). No task IDs.
- [x] **Step 4: Run** `make ci` and quote the result.
- [x] **Step 5: Commit** `docs: describe asking about a task` (and the e2e file in the preceding commit if split).
