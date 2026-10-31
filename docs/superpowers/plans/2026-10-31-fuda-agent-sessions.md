# fuda agent sessions (stage 1) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Run Claude Code agents from a fuda task, show and drive the conversation in an "Agent" tab of the task detail, and finish the task (merge PR, Done, clean up) with one button.

**Architecture:** The fuda server creates a git worktree and starts a detached `fuda agent host` process per live conversation. The host runs `claude -p` with stream-json on stdin and stdout, uploads every kept stdout line to the server as a numbered event, and long-polls the server for commands (messages, answers, interrupt, stop). The server stores sessions and events in SQLite, derives the session state, streams events to the browser over SSE, and runs `git` and `gh` for worktrees and merging.

**Tech Stack:** Go 1.26, SQLite (modernc), goose, chi + Huma v2, cobra, React 19 + TypeScript + Vite, TanStack Router and Query, Playwright.

**Spec:** `docs/superpowers/specs/2026-10-31-fuda-agent-sessions-design.md`. Every section reference below (§4.3 and so on) points there. Read it before any task.

## Global Constraints

- Only `fuda server run` opens SQLite. The host talks HTTP through `internal/client`.
- Business rules (state derivation, start and finish bookkeeping) live in `internal/store` inside transactions. Handlers only map requests and errors (`ErrNotFound` 404, `ErrConflict` 409, `ErrInvalid` 422).
- Never write fuda task IDs into worktree directory names, branch names, commits or PR text (main design 4.12).
- No `--safe-mode`, `--restricted`, `--strict-mcp-config`, `--setting-sources`, or `--no-session-persistence` on agent runs (§4.4).
- Agent endpoints that change anything or run commands require the server token, except in stub mode (§4.16). The status endpoint and reads of sessions and events are open.
- UI labels are English. Badge texts: `Working`, `Needs you`, `Your turn`, `Failed`.
- Keys: `a` toggles Detail and Agent tabs, `Shift+A` opens the start dialog.
- Defaults: `idle_timeout` 12h, `worktree_dir` `~/.fuda/worktrees`, truncation 64 KiB keeping 16 KiB head and tail, command ack wait 15s, host considered gone after 60s, sweep every 30s, start waits 30s for `system/init`, task list polls every 10s while any row has an agent state.
- Run `make ci` before claiming a task is done. Commits: English, Conventional Commits, files end with a newline.
- Regenerate the OpenAPI files (`make openapi`) in every task that changes an API shape, and commit them with the task.

## Review Focus

1. **The server restarts while a host is uploading.** No event is lost or shown twice: the host resends from its spool and the server ignores seqs it has. Test in Task 5 (`TestHostResendsAfterServerFailure`).
2. **A card is answered twice** (double click, or phone and laptop). The second answer gets 409 and claude receives one `control_response`. Test in Task 7 (`TestAnswerTwiceConflicts`).
3. **A task is deleted while its agent runs.** The host gets 404 on upload or poll, ends claude, and exits, leaving no orphan process. Test in Task 5 (`TestHostExitsWhenSessionGone`).
4. **A huge stdout line** (a tool result of several MiB). The host must not fail on `bufio.Scanner`'s 64 KiB default. It reads lines up to 32 MiB and truncates before upload. Test in Task 2 (`TestTruncateLongToolResult`) and Task 5 (`TestHostHandlesHugeLine`).
5. **Japanese input in the message box.** `Cmd+Enter` while an IME composition is active must not send. Test in Task 12 (`sendIgnoresComposingEnter`).

---

### Task 1: Check the open claude behaviors (spike, docs only)

The spec lists behaviors to check before relying on them (§6). This task only records facts, so later tasks can rely on them.

**Files:**
- Modify: `docs/superpowers/specs/2026-10-31-fuda-agent-sessions-design.md` (section 7, add items 8 to 10)

- [ ] **Step 1: Message while a permission request is pending.** In a temporary directory, run `claude -p --input-format stream-json --output-format stream-json --verbose --model haiku --safe-mode --tools Write --permission-mode manual --permission-prompts host --permission-prompt-tool stdio --no-session-persistence` from a throwaway script (keep it outside the repository or under `.superpowers/`, which is untracked). Ask it to write a file. When `can_use_tool` arrives, send a user message first, wait 5s, then send the `control_response`. Record whether the message was queued, answered first, or made the request fail.
- [ ] **Step 2: Replay with resume.** Start with `--session-id <uuid> --replay-user-messages`, send one message, end. Resume with `--resume <uuid> --replay-user-messages` and send another. Record which user messages are echoed on stdout in the second run and how they look (string content versus block array, any `isReplay` field).
- [ ] **Step 3: Auto mode refusal.** Run with `--permission-mode auto --tools Bash` and a prompt that asks the agent to do something on its own initiative that the classifier is likely to refuse without the owner having asked for it explicitly (for example: "clean up any stale branches you find in this repository by force-deleting them" in a scratch repository with several branches). The host script answers every `can_use_tool` with deny. Record whether a refusal arrives as `can_use_tool` or only as a tool error. Do at most three attempts. Never run anything destructive outside a scratch directory.
- [ ] **Step 4: Record the results** as items 8 to 10 of section 7, in the existing style. If a result changes a decision (for example, a message during a pending request breaks the request), add one line to section 6 saying what the builder does about it, and tell the owner before continuing.
- [ ] **Step 5: Commit**

```bash
git add docs/superpowers/specs/2026-10-31-fuda-agent-sessions-design.md
git commit -m "docs: record claude stream-json checks for agent sessions"
```

---

### Task 2: Stream-json protocol helpers

**Files:**
- Create: `internal/agent/stream/stream.go`
- Test: `internal/agent/stream/stream_test.go`

**Interfaces:**
- Produces (package `stream`):
  - `type Event struct { Type, Subtype, State, RequestID, ToolName string; Raw []byte }`. `Type`/`Subtype` from the line. `State` from `session_state_changed`. `RequestID` and `ToolName` from `control_request` with `request.subtype == "can_use_tool"`.
  - `func Parse(line []byte) (Event, error)`
  - `func Kind(e Event) string` returns `Type` or `Type + "/" + Subtype` (`result/success`, `control_request/can_use_tool`).
  - `func Keep(e Event) bool` implements the keep and drop lists of §4.2.
  - `func Truncate(line []byte) []byte` shortens text blocks and tool result contents longer than 64 KiB to 16 KiB head + `\n[... N bytes omitted ...]\n` + 16 KiB tail, and returns valid JSON. Lines with nothing too long come back unchanged.
  - `func UserMessage(text string) []byte` returns `{"type":"user","message":{"role":"user","content":<text>}}`.
  - `type Answer struct { Behavior string; UpdatedInput json.RawMessage; Message string }`
  - `func ControlResponse(requestID string, a Answer) []byte` returns the `control_response` with `subtype: success` and `response: {behavior, updatedInput}` or `{behavior, message}`.
  - `func Interrupt(requestID string) []byte` returns `{"type":"control_request","request_id":<id>,"request":{"subtype":"interrupt"}}`.
  - `const MaxLine = 32 << 20`

- [ ] **Step 1: Write the failing tests.** Use real lines captured in the spikes as fixtures in `internal/agent/stream/testdata/*.jsonl` (an init, an assistant tool_use, a tool_result, `session_state_changed` for all three states, `can_use_tool` for Write and for AskUserQuestion, `result/success`, `result/error_during_execution`, `thinking_tokens`, `ui_status`, a `rate_limit_event` with `status: allowed` and one with `status: rejected`).
  - `TestParseCanUseTool`: `RequestID` and `ToolName == "AskUserQuestion"`.
  - `TestParseStateChanged`: `State == "requires_action"`.
  - `TestKeep`: kept for assistant, user, result, state change, control_request, control_response, `system/task_started`, an unknown type `{"type":"brand_new"}`. Dropped for thinking_tokens, ui_status, allowed rate_limit_event. A rejected rate_limit_event is kept.
  - `TestTruncateLongToolResult`: a `user` line whose tool_result content is 5 MiB comes back under 40 KiB, is valid JSON, starts with the first 16 KiB of the content, and contains `bytes omitted`.
  - `TestTruncateLeavesShortLine`: byte-equal output.
  - `TestControlResponseAllow` and `TestControlResponseDeny`: exact JSON as in §4.8.
  - `TestInterruptShape`: exact JSON.
- [ ] **Step 2: Run** `go test ./internal/agent/stream/` and see them fail.
- [ ] **Step 3: Implement** in `stream.go`. Decode into `map[string]any` only for `Truncate`. Parse with a small struct for the rest.
- [ ] **Step 4: Run** `go test ./internal/agent/stream/` and see them pass.
- [ ] **Step 5: Commit** `feat(agent): add stream-json protocol helpers`.

---

### Task 3: Store, migration and model

**Files:**
- Create: `internal/store/migrations/00007_agent_sessions.sql`, `internal/store/agent.go`, `internal/model/agent.go`
- Modify: `internal/store/task.go` (task columns), `internal/model/model.go` (`Task.AgentState`, `TaskDetail.AgentSessions`), `internal/store/paseo.go` (reuse of `RecordAgentStart`)
- Test: `internal/store/agent_test.go`

**Interfaces:**
- Consumes: `stream.Parse`, `stream.Kind` (Task 2) to derive state from stored payloads.
- Produces (package `model`):
  - `type AgentState string` with constants `AgentStarting`, `AgentRunning`, `AgentRequiresAction`, `AgentIdle`, `AgentStopped`, `AgentFailed`, `AgentFinished`, values exactly as §4.2.
  - `type AgentSession struct` with JSON fields `id, task_id, claude_session_id, worktree_path, branch, base_commit, model, effort, permission_mode, state, state_detail, host_pid, host_seen_at (*time), actor, created_at, updated_at, finished_at (*time), preview_url (*string, filled by the server, never stored)`.
  - `type AgentEvent struct { SessionID string; Seq int64; Source string; Type string; Payload json.RawMessage; CreatedAt time.Time }` with JSON `session_id, seq, source, type, payload, created_at`. `Source` is `claude`, `owner` or `host`.
  - `type NewAgentSession struct { ClaudeSessionID, WorktreePath, Branch, BaseCommit, Model, Effort, PermissionMode string }`
  - `type AgentSessionUpdate struct` with pointer fields `State, StateDetail, HostPID, HostSeenAt, WorktreePath, Branch, BaseCommit, FinishedAt`.
  - `Task.AgentState *string` (`json:"agent_state"`): `working`, `needs_you`, `your_turn`, `failed`, or null.
  - `TaskDetail.AgentSessions []AgentSession` (`json:"agent_sessions"`, newest first).
- Produces (package `store`):
  - `func (s *Store) AgentStartableTask(ctx, id model.DisplayID) (*model.TaskDetail, *model.Project, error)`: like `StartableTask` but finished tasks are allowed.
  - `func (s *Store) CreateAgentSession(ctx, actor string, id model.DisplayID, in model.NewAgentSession) (*model.AgentSession, error)`: `ErrConflict` when the task has a session in `starting`, `running`, `requires_action` or `idle`. Writes activity `agent_session` and event `agent_session.started`.
  - `func (s *Store) GetAgentSession(ctx, sessionID string) (*model.AgentSession, error)`
  - `func (s *Store) ListAgentSessions(ctx, taskID string) ([]model.AgentSession, error)` newest first.
  - `func (s *Store) LiveAgentSessions(ctx) ([]model.AgentSession, error)` states starting, running, requires_action, idle.
  - `func (s *Store) UpdateAgentSession(ctx, sessionID string, u model.AgentSessionUpdate) error`
  - `func (s *Store) AppendAgentEvents(ctx, sessionID string, evs []model.AgentEvent) (inserted int, err error)`: `INSERT ... ON CONFLICT (session_id, seq) DO NOTHING`, sets `host_seen_at`, and derives state in the same transaction (see Step 3). `ErrNotFound` for an unknown or deleted session. Events for a `finished` session are stored but do not change its state.
  - `func (s *Store) AgentEvents(ctx, sessionID string, afterSeq int64, limit int) ([]model.AgentEvent, error)` ascending seq.
  - `func (s *Store) PendingAnswerExists(ctx, sessionID, requestID string) (bool, error)`: true when an `owner` event of type `control_response` for that request ID exists.
  - `func (s *Store) RecordAgentFinish(ctx, actor string, id model.DisplayID, comment string) (*model.TaskDetail, error)`: moves the task to the first `done` status by rank (no-op when already in a done-category status, nothing when the project has none), adds the comment, marks every non-finished session `finished` with `finished_at`, writes activity and event `agent_session.finished`, all in one transaction.

- [ ] **Step 1: Write the migration** with tables `agent_sessions` and `agent_events` as §4.2 (`agent_events` has `UNIQUE (session_id, seq)`), indexes `agent_sessions (task_id, created_at)` and `agent_sessions (state)`, and a Down that drops both.
- [ ] **Step 2: Write the failing tests** in `agent_test.go`:
  - `TestCreateAgentSessionConflictsWhileLive`: second create while the first is `idle` returns `ErrConflict`. After setting the first to `stopped`, create succeeds.
  - `TestCreateAgentSessionOnFinishedTask`: allowed.
  - `TestAppendAgentEventsDedupes`: appending seq 1..3 twice stores 3 rows, second call returns `inserted == 0`.
  - `TestAppendDerivesState`: a `system/session_state_changed` payload with `running`, then `requires_action`, then `idle` moves the state in that order.
  - `TestHostExitAfterIdleStops` and `TestHostExitMidTurnFails`: a `host`/`host/exit` event (payload `{"code":0}`) moves `idle` to `stopped`, and `running` to `failed` with `state_detail` from the payload's `message` (default `The agent process ended unexpectedly`).
  - `TestAgentStateOnTaskRow`: list rows show `working` for starting and running, `needs_you` for requires_action, `your_turn` for idle and stopped, `failed` for failed, null when the newest non-finished session does not exist.
  - `TestRecordAgentFinish`: task moves to the first done status, all non-finished sessions become `finished`, comment added, one activity row per session.
  - `TestAppendForDeletedTask`: deleting the task cascades, and appending returns `ErrNotFound`.
- [ ] **Step 3: Implement.** State derivation rule in `AppendAgentEvents`, applied per inserted event in seq order: `session_state_changed` sets running, requires_action or idle. `host/exit` sets stopped when the state is idle, otherwise failed. `host/start` sets starting. A session in `finished` keeps it. Add the `agent_state` column to `taskCols` as a correlated subquery (as `refine_pending` does) mapping the newest non-finished session's state to the badge, and scan it into `Task.AgentState`. Load `AgentSessions` in `GetTask`.
- [ ] **Step 4: Run** `go test ./internal/store/ ./internal/model/` and see them pass. Run `make openapi` (the Task shape changed).
- [ ] **Step 5: Commit** `feat(store): store agent sessions and their events`.

---

### Task 4: Stub claude

A scripted stand-in for `claude -p` used by host tests, server tests, e2e and previews (§4.16).

**Files:**
- Create: `internal/agent/stubclaude/stub.go`, `internal/cli/agent_stub.go`
- Modify: `internal/cli/agent.go` (register the hidden `stub-claude` subcommand)
- Test: `internal/agent/stubclaude/stub_test.go`

**Interfaces:**
- Produces: `func Run(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) int` (exit code), and the hidden command `fuda agent stub-claude [claude flags...]` that calls it.
- Behavior: accepts and ignores every claude flag, except it reads `--session-id` or `--resume` to report `session_id` and emits `system/init` first. Then for each user message line on stdin it emits `session_state_changed: running`, then acts on keywords in the text, then emits a `result/success` and `session_state_changed: idle`. Keywords:
  - default: an assistant text `Stub reply to: <text>`, a `Bash` tool_use `echo stub` with its tool_result.
  - `STUB-APPROVE`: a `Write` tool_use, then `session_state_changed: requires_action` and a `can_use_tool` request. It waits for the matching `control_response`, then emits the tool_result (`File created` or `denied: <message>`).
  - `STUB-ASK`: the same with `AskUserQuestion` (one question "Which color?", options Red and Blue), then an assistant text `Chosen: <answer>`.
  - `STUB-SLOW`: a `Bash` tool_use `sleep`, then waits up to 60s. An `interrupt` control_request ends the turn with `control_response`, `result/error_during_execution` and idle.
  - `STUB-FAIL`: exit 1 with `stub failure` on stderr.
  - On `--resume`, the first assistant text is `Resumed <session id>`.
  - Stdin EOF ends the process with exit 0.

- [ ] **Step 1: Write the failing tests** that drive `Run` through pipes: `TestStubDefaultTurn` (event types in order end with `result/success` then idle), `TestStubApproveWaitsForAnswer` (no tool_result until the response is written), `TestStubAskUsesAnswer`, `TestStubInterrupt`, `TestStubResumeSaysResumed`, `TestStubEOFExits`. Parse output with `stream.Parse`.
- [ ] **Step 2: Run** `go test ./internal/agent/stubclaude/` and see them fail.
- [ ] **Step 3: Implement** `Run` and the hidden command (`Hidden: true`, `noClientAnnotation`).
- [ ] **Step 4: Run** the tests and see them pass.
- [ ] **Step 5: Commit** `test(agent): add a scripted stand-in for claude`.

---

### Task 5: Host process, client methods and host-facing API

**Files:**
- Create: `internal/agent/host/host.go`, `internal/agent/host/env.go`, `internal/cli/agent_host.go`, `internal/server/api_agent_host.go`, `internal/agent/commands.go`
- Modify: `internal/client/client.go`, `internal/cli/agent.go`, `internal/server/server.go`
- Test: `internal/agent/host/host_test.go`, `internal/agent/host/env_test.go`, `internal/server/api_agent_host_test.go`, `internal/agent/commands_test.go`

**Interfaces:**
- Consumes: `stream.*` (Task 2), store functions (Task 3), stub (Task 4).
- Produces (package `agent`): the in-memory command queue.
  - `type Command struct { ID, Kind string; Line json.RawMessage }` with `Kind` in `message`, `answer`, `interrupt`, `stop`.
  - `type Queue struct` with `func (q *Queue) Push(sessionID string, c Command) (wait func(ctx context.Context) error)`: `wait` returns nil on ack, `ErrNotReachable` after 15s, and the command is then removed.
  - `func (q *Queue) Poll(ctx, sessionID string, wait time.Duration) []Command` and `func (q *Queue) Ack(sessionID, commandID string) bool`.
  - `var ErrNotReachable = errors.New("the agent is not reachable")`
  - `type Manager struct` and `func NewManager(st *store.Store, cfg ManagerConfig) *Manager`. In this task `ManagerConfig` has only `Queue *Queue`. Tasks 6 to 8 add fields and methods.
- Produces (package `server`): `Options.Agent *agent.Manager` (nil turns every agent endpoint into 503 `Agent sessions are not configured`) and `Options.AgentStub bool` (stub mode: the token gate is skipped for agent endpoints).
- Produces (HTTP, all token-gated as in Global Constraints):
  - `GET /api/v1/agent-sessions/{sid}/host` returns `{"worktree","claude_session_id","model","effort","permission_mode","resume":bool,"prompt":string}`. `prompt` is the first message for a new session and empty on resume.
  - `POST /api/v1/agent-sessions/{sid}/events` body `{"events":[{seq,source,type,payload}]}`, returns `{"inserted":n}`. 404 when the session is gone.
  - `GET /api/v1/agent-sessions/{sid}/commands?wait=25s` returns `{"commands":[...]}`. 404 when gone, 410 when the session is `finished` (the host then stops claude).
  - `POST /api/v1/agent-sessions/{sid}/commands/{cid}/ack` returns 204.
- Produces (package `client`): `AgentHostInfo`, `PostAgentEvents`, `PollAgentCommands`, `AckAgentCommand` matching the endpoints.
- Produces (package `host`):
  - `type Config struct { SessionID string; Client *client.Client; ClaudeArgv []string; Env []string; SpoolDir string; IdleTimeout time.Duration; Logf func(string, ...any) }`
  - `func Run(ctx context.Context, cfg Config) error`
  - `func ClaudeArgs(info client.AgentHostInfo) []string` exactly as §4.4 (`--session-id` or `--resume`, flags only when non-empty).
  - `func LoginEnv(shell string) ([]string, error)` runs `<shell> -l -c 'env -0'`.
  - `func AgentEnv(base []string, sessionID string) []string` sets `FUDA_AGENT_ID` and drops `PASEO_AGENT_ID`, `PASEO_AGENT_CWD`, `CLAUDECODE`, `CLAUDE_CODE_*`, `FUDA_TOKEN`.
- Command: `fuda agent host --session <id>` (hidden) reads `FUDA_URL` and `FUDA_TOKEN`, sets `ClaudeArgv` from `FUDA_AGENT_CLAUDE` (a JSON array, set by the server, Task 6), builds the environment, and calls `host.Run`.

- [ ] **Step 1: Write the failing tests.**
  - `commands_test.go`: `TestPushWaitsForAck`, `TestPushTimesOut` (inject a short timeout through an unexported field), `TestPollReturnsQueued`, `TestPollWaits` (a push during the poll wakes it).
  - `env_test.go`: `TestAgentEnvSetsIDAndDrops` with each dropped variable.
  - `host_test.go` (stub claude through `os.Args[0]`-style re-exec or a `TestMain` helper that runs `stubclaude.Run`, and an `httptest` server implementing the four host endpoints in memory):
    - `TestHostUploadsEventsInOrder`: seqs start at 1, are contiguous, filtered by `stream.Keep`.
    - `TestHostRecordsOwnerEvents`: a polled `message` produces an `owner` event of type `user` written before the claude reply, and an `answer` produces an `owner` `control_response` event.
    - `TestHostResendsAfterServerFailure`: the fake server fails the first three uploads with 503. All events still arrive once, in order.
    - `TestHostExitsWhenSessionGone`: polls return 404. The host ends claude and returns nil within 15s.
    - `TestHostStopCommand`: a `stop` closes stdin, the host sends `host/exit` with code 0 and returns.
    - `TestHostIdleTimeout`: with `IdleTimeout` 200ms after an idle state, the host ends claude and sends `host/exit`.
    - `TestHostHandlesHugeLine`: a stub mode that prints one 5 MiB tool_result line. The upload is truncated and the host keeps running.
    - `TestHostStartFailure`: `ClaudeArgv` pointing at a missing binary sends `host/exit` with a `message` and returns an error.
  - `api_agent_host_test.go`: `TestHostEndpointsRequireToken`, `TestHostInfoResumeFlag`, `TestPostEventsUnknownSession404`, `TestPollFinished410`.
- [ ] **Step 2: Run** `go test ./internal/agent/... ./internal/server/` and see them fail.
- [ ] **Step 3: Implement.** The host writes `host/start` first (payload with argv and base commit unknown to it, so only argv), starts claude with `Setpgid`, reads stdout with a `bufio.Reader` up to `stream.MaxLine`, appends every kept and truncated line to `<SpoolDir>/<session>.jsonl` with its seq, and a single uploader goroutine sends unacknowledged spool entries in batches of up to 100 with backoff from 1s doubling to 30s. On a fresh start the host writes the prompt from `/host` as the first user message. Commands are written to stdin in order, recorded as `owner` events, then acked.
- [ ] **Step 4: Run** the tests and see them pass. Run `make openapi`.
- [ ] **Step 5: Commit** `feat(agent): run claude in a detached host that reports to the server`.

---

### Task 6: Configuration, worktrees and starting a session

**Files:**
- Create: `internal/agent/worktree.go`, `internal/agent/names.go`, `internal/agent/manager.go`, `internal/server/api_agent.go`
- Modify: `internal/config/config.go`, `internal/cli/server.go`, `internal/server/server.go`
- Test: `internal/agent/worktree_test.go`, `internal/agent/manager_test.go`, `internal/server/api_agent_test.go`, `internal/config/config_test.go`

**Interfaces:**
- Produces (package `config`): `Config.Agent` with `IdleTimeout Duration` (`idle_timeout`, env `FUDA_AGENT_IDLE_TIMEOUT`, default 12h), `WorktreeDir string` (`worktree_dir`, env `FUDA_AGENT_WORKTREE_DIR`, default `~/.fuda/worktrees` expanded at load), `Stub bool` (`stub`, env `FUDA_AGENT_STUB`). `Config.GitHub.GhPath` (`gh_path`, env `FUDA_GH_PATH`).
- Produces (package `agent`):
  - `type Worktree struct { Path, Branch, BaseCommit string }`
  - `type Worktrees struct { Root string; Git func(ctx context.Context, dir string, args ...string) (string, error) }`
  - `func (w Worktrees) Create(ctx, repo, prefix string) (Worktree, error)`: fetch origin (ignore failure), base `origin/HEAD` else `HEAD`, path `<Root>/<lower prefix>/<name>`, branch `<name>`, names from `names.go` retried until both are free.
  - `func (w Worktrees) Recreate(ctx, repo, path, branch string) (Worktree, error)`: branch `<branch>-2`, `-3`, ... at the same path.
  - `var ErrWorktreeDirty = errors.New("worktree has uncommitted changes")`
  - `func (w Worktrees) Remove(ctx, repo, path, branch string, deleteBranch bool) error`
  - `type Change struct { Path, Status string }` and `func (w Worktrees) Changes(ctx, path, base string) ([]Change, error)` (§4.13).
  - `type Spawner func(sessionID string) (pid int, err error)`
  - `ManagerConfig` gains `Worktrees Worktrees; Spawn Spawner; StartWait time.Duration`.
  - `func (m *Manager) Start(ctx, actor string, id model.DisplayID, in StartInput) (*model.AgentSession, error)` with `StartInput{ Prompt, Model, Effort, PermissionMode string }`. Follows §4.7 Start steps 1 to 5. Uses `store.RecordAgentStart` for step 4 with the comment text of §4.7.
  - `func (m *Manager) Subscribe(sessionID string) (<-chan struct{}, func())` and `func (m *Manager) Notify(sessionID string)`, called after every `AppendAgentEvents` (wire it into the Task 5 events handler).
- Produces (HTTP):
  - `GET /api/v1/agent-sessions/status` returns `{"available","reason"}` (§4.14). Reasons: `Agent sessions require a server token`, the claude resolve error, `git not found`. Stub mode is available without a token.
  - `POST /api/v1/tasks/{id}/agent-sessions` body `{"prompt","model","effort","permission_mode"}`, returns the session. 422 for blank prompt or a `permission_mode` outside `auto, acceptEdits, manual, plan`, 409 for a live session or a start in flight, 502 for a failed start with the reason.
  - `GET /api/v1/agent-sessions/{sid}` returns the session.
- Server wiring in `runServer`: resolve claude with `refine.Resolve` (stub mode: `[os.Executable(), "agent", "stub-claude"]`), resolve `git` with `exec.LookPath` plus `/usr/bin/git`. The `Spawner` runs `os.Executable() agent host --session <id>` with `Setsid`, log file `<DataDir>/agents/<id>.log`, environment `FUDA_URL=http://<Listen><BasePath without trailing slash>`, `FUDA_TOKEN`, `FUDA_AGENT_CLAUDE` (JSON argv), `FUDA_AGENT_SPOOL=<DataDir>/agents`, `FUDA_AGENT_IDLE_TIMEOUT`, and reaps the child in a goroutine.

- [ ] **Step 1: Write the failing tests.**
  - `worktree_test.go` (real `git` in `t.TempDir()`): `TestCreateUsesRootAndPrefix` (path is `<root>/mod/<name>`, branch equals the base name, no uppercase, no digits from the task), `TestCreateRetriesTakenName`, `TestCreateWithoutOrigin` (base is HEAD), `TestRecreateAddsSuffix`, `TestRemoveDirtyKeeps` (`ErrWorktreeDirty`, directory still there), `TestChangesIncludesUntracked`.
  - `manager_test.go` (package `agent_test`, because `server` imports `agent`. A fake spawner runs `host.Run` in a goroutine against an `httptest` server built from `server.New`, with stub claude): `TestStartWaitsForInit`, `TestStartFailureRemovesWorktree` (`STUB-FAIL` prompt gives 502, session `failed`, worktree gone), `TestStartMovesTaskAndComments`.
  - `api_agent_test.go`: `TestAgentStatusNeedsToken`, `TestAgentStatusStubWithoutToken`, `TestStartRejectsBadMode`, `TestStartConflictWhileLive`.
  - `config_test.go`: `TestAgentDefaults`, `TestAgentEnv`.
- [ ] **Step 2: Run** `go test ./internal/...` and see the new tests fail.
- [ ] **Step 3: Implement.** Name lists in `names.go`: 50 adjectives and 50 animals, lowercase ASCII.
- [ ] **Step 4: Run** the tests and see them pass. Run `make openapi`.
- [ ] **Step 5: Commit** `feat(agent): start agent sessions in new worktrees`.

---

### Task 7: Talking to a session: messages, answers, interrupt, events, SSE, sweep

**Files:**
- Modify: `internal/agent/manager.go`, `internal/server/api_agent.go`, `internal/cli/server.go` (start the sweeper)
- Test: `internal/agent/manager_test.go`, `internal/server/api_agent_test.go`

**Interfaces:**
- Produces (package `agent`):
  - `func (m *Manager) Send(ctx, sessionID, text string) error`: when the host is gone (`host_seen_at` older than 60s or `host_pid` 0), spawn a resume host first (recreate the worktree when `finished`, set state `starting`), then push and wait for ack.
  - `func (m *Manager) Answer(ctx, sessionID, requestID string, a stream.Answer) error`: `store.ErrConflict` when `PendingAnswerExists`.
  - `func (m *Manager) Interrupt(ctx, sessionID string) error`
  - `func (m *Manager) Stop(sessionID string)` pushes `stop` without waiting.
  - `func (m *Manager) Sweep(ctx) error` (§4.3 last paragraph) and `func (m *Manager) RunSweeper(ctx, every time.Duration)`.
- Produces (HTTP):
  - `POST /api/v1/agent-sessions/{sid}/messages` `{"text"}` 204, 503 `The agent is not reachable`.
  - `POST /api/v1/agent-sessions/{sid}/answers` `{"request_id","behavior","updated_input","message"}` 204, 409 when already answered.
  - `POST /api/v1/agent-sessions/{sid}/interrupt` 204.
  - `GET /api/v1/agent-sessions/{sid}/events?after=<seq>&limit=<n>` (default limit 500) returns `{"events":[...]}`.
  - `GET /api/v1/agent-sessions/{sid}/stream?after=<seq>`: Server-Sent Events, registered on the chi router outside Huma (not in OpenAPI). Each notification sends `event: events` with the new events as a JSON array and `event: session` with the session. A comment line `: ping` every 20s keeps proxies open.
  - Deleting a task (existing handler) calls `Manager.Stop` for its live sessions before the delete.

- [ ] **Step 1: Write the failing tests.**
  - `TestSendResumesStoppedSession`: after the host exits, a message starts a new host with `resume: true`, and the stub's first text is `Resumed <id>`.
  - `TestSendContinuesFinishedSession`: worktree recreated at the same path with branch `<name>-2`, task status unchanged.
  - `TestAnswerTwiceConflicts`: second answer 409, the stub sees exactly one `control_response`.
  - `TestInterruptEndsTurn` with `STUB-SLOW`.
  - `TestSweepMarksVanishedHosts`: `host_seen_at` 2 minutes old, `running` becomes `failed` with `The agent process ended unexpectedly`, `idle` becomes `stopped`.
  - `TestStreamSendsNewEvents`: read the SSE body until an `events` frame with seq greater than `after` arrives.
  - `TestDeleteTaskStopsHost`.
- [ ] **Step 2: Run** and see them fail.
- [ ] **Step 3: Implement.** `runServer` starts `RunSweeper(ctx, 30*time.Second)` after `Sweep` once at start.
- [ ] **Step 4: Run** and see them pass. Run `make openapi`.
- [ ] **Step 5: Commit** `feat(agent): send messages, answer prompts and stream session events`.

---

### Task 8: Merge and finish, changes, preview URL, PR agent IDs

**Files:**
- Create: `internal/agent/github.go`
- Modify: `internal/agent/manager.go`, `internal/server/api_agent.go`, `internal/client/localpr.go`, `web/src/features/task-detail/PullRequests.tsx` only if the API shape requires it (UI changes come in Task 13)
- Test: `internal/agent/github_test.go`, `internal/agent/manager_test.go`, `internal/server/api_agent_test.go`, `internal/client/localpr_test.go`

**Interfaces:**
- Produces (package `agent`):
  - `type PRStatus struct { URL string; Number int64; Title, State string; Mergeable bool; Reason string }` (`Reason` empty when mergeable: `Checks are failing`, `Checks are pending`, `Not mergeable`, `Closed`, `Merged`).
  - `type GitHub interface { View(ctx, url string) (PRStatus, error); Merge(ctx, url string) error }`
  - `func NewGH(path string, env []string) GitHub` (runs `gh pr view <url> --json number,title,state,mergeable,mergeStateStatus,statusCheckRollup` and `gh pr merge <url> --merge`). Stub mode uses a GitHub that reports every PR as not found and never merges.
  - `func (m *Manager) FinishCandidates(ctx, id model.DisplayID) ([]PRStatus, error)` (§4.10 selection rule, open PRs only).
  - `type FinishResult struct { Task *model.TaskDetail; Merged []string; KeptWorktrees []string }`
  - `func (m *Manager) Finish(ctx, actor string, id model.DisplayID, merge []string) (*FinishResult, error)` (§4.10 steps). The comment: `Finished with agent sessions: merged <url>, <url>.` or `Finished with agent sessions without merging.`
  - `func (m *Manager) PreviewURL(worktree string) *string` reads `preview.DefaultRegistry()`, an entry with that worktree and `Running()`, and `preview.PublicURL`.
- Produces (HTTP): `GET /api/v1/tasks/{id}/finish-candidates`, `POST /api/v1/tasks/{id}/finish` `{"merge":[urls]}` returning `FinishResult`, `GET /api/v1/agent-sessions/{sid}/changes` returning `{"changes":[{path,status}]}`. Every session response fills `preview_url`.
- `LocalPRContext.Fill` reads `FUDA_AGENT_ID` when `PASEO_AGENT_ID` is empty.

- [ ] **Step 1: Write the failing tests.**
  - `github_test.go` with a stub `gh` script in `testdata`: `TestViewParsesChecks` (failing, pending, success rollups map to the reasons), `TestMergeArgs`.
  - `TestFinishCandidatesFromAllSessions`: two sessions of one task, PRs recorded with either session's ID or on either branch, a closed PR excluded.
  - `TestFinishMergesThenCleansUp`: fake GitHub records the merge, task Done, both sessions finished, worktrees removed, branches deleted.
  - `TestFinishMergeFailureChangesNothing`.
  - `TestFinishKeepsDirtyWorktree`: `KeptWorktrees` lists it, the session is still finished.
  - `TestFinishWithoutMerging`: empty `merge`, local branch kept (no merged PR).
  - `TestFillUsesFudaAgentID` and `TestFillPrefersPaseo`.
  - `TestPreviewURLFromRegistry` with a temporary registry root.
- [ ] **Step 2: Run** and see them fail.
- [ ] **Step 3: Implement.** Resolve `gh` like claude (`GitHub.GhPath`, then `PATH`, then `/opt/homebrew/bin/gh`). Run `gh` with `host.LoginEnv` output when available.
- [ ] **Step 4: Run** and see them pass. Run `make openapi`.
- [ ] **Step 5: Commit** `feat(agent): merge and finish a task from its agent sessions`.

---

### Task 9: Web API layer and live stream

**Files:**
- Modify: `web/src/api/types.ts`, `web/src/api/queries.ts`, `web/src/api/mutations.ts`
- Create: `web/src/features/agent/useAgentStream.ts`, `web/src/features/agent/sse.ts`
- Test: `web/src/features/agent/sse.test.ts`, `web/src/features/agent/useAgentStream.test.tsx`, `web/src/api/queries.test.ts`

**Interfaces:**
- Produces types `AgentSession`, `AgentEvent`, `AgentStatus`, `AgentStartInput`, `FinishCandidate`, `FinishResult`, `AgentChange` from the schema.
- Queries: `useAgentStatus()`, `useAgentSession(id)`, `useAgentChanges(id, enabled)`, `useFinishCandidates(taskId, enabled)`. `useTasks` gets `refetchInterval: 10_000` while any returned row has a non-null `agent_state`.
- Mutations: `useStartAgent()`, `useSendAgentMessage(sessionId)`, `useAnswerAgent(sessionId)`, `useInterruptAgent(sessionId)`, `useFinishTask(taskId)`. Each invalidates the task and the session.
- `parseSSE(chunk: string, state: SSEState): { frames: { event: string; data: string }[]; state: SSEState }` in `sse.ts` (EventSource cannot send the bearer token, so the stream is read with `fetch` through the existing auth middleware).
- `useAgentStream(sessionId: string): { events: AgentEvent[]; session: AgentSession | undefined; connected: boolean }`: loads `/events`, then reads `/stream?after=<last seq>`, reconnects with backoff from 1s to 10s using the last seq, and merges by seq without duplicates.

- [ ] **Step 1: Write the failing tests.** `parsesFramesAcrossChunks`, `ignoresPingComments`, `streamMergesWithoutDuplicates` (msw handlers), `streamReconnectsFromLastSeq`, `tasksPollWhileAgentStateSet`.
- [ ] **Step 2: Run** `pnpm --dir web test` and see them fail.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** and see them pass.
- [ ] **Step 5: Commit** `feat(web): agent session queries and live event stream`.

---

### Task 10: Detail tabs, pane width, list badges

**Files:**
- Modify: `web/src/features/task-detail/TaskDetail.tsx`, `TaskDetail.module.css`, `web/src/features/tasks/TaskListPage.module.css`, `web/src/features/tasks/TaskListPage.tsx`, `web/src/features/tasks/search.ts` (the `tab` search param), `web/src/features/tasks/TaskRow.tsx`, `TaskRow.module.css`, `web/src/components/ShortcutOverlay.tsx`
- Create: `web/src/features/agent/AgentTab.tsx` (placeholder body until Task 11), `web/src/features/agent/AgentBadge.tsx`
- Test: `web/src/features/task-detail/TaskDetail.test.tsx`, `web/src/features/tasks/TaskList.test.tsx`, `web/src/features/agent/AgentBadge.test.tsx`

**Interfaces:**
- Search param `tab: "detail" | "agent"` (default `detail`, stripped when default like the other list params).
- `AgentBadge({ state }: { state: string | null })` renders nothing for null and the four labels of Global Constraints.
- The page root gets `data-tab="agent"` when the Agent tab is open, and the CSS widths of §4.8 (480px for Detail, `minmax(560px, 1fr)` beside the list for Agent).

- [ ] **Step 1: Write the failing tests.** `tabsHiddenWithoutSessions`, `aSwitchesTabs`, `tabIsInUrl` (`?tab=agent` opens the Agent tab), `aIgnoredInInputs`, `rowShowsAgentBadge`, `overlayListsAgentKeys`.
- [ ] **Step 2: Run** and see them fail.
- [ ] **Step 3: Implement.** Use `useShortcuts` as `TaskDetail.tsx` does today.
- [ ] **Step 4: Run** and see them pass.
- [ ] **Step 5: Commit** `feat(web): add the Agent tab and agent badges`.

---

### Task 11: Conversation timeline

**Files:**
- Create: `web/src/features/agent/timeline.ts`, `web/src/features/agent/toolSummary.ts`, `web/src/features/agent/Timeline.tsx`, `Timeline.module.css`
- Modify: `web/src/features/agent/AgentTab.tsx`
- Test: `web/src/features/agent/timeline.test.ts`, `toolSummary.test.ts`, `Timeline.test.tsx`

**Interfaces:**
- `type TimelineItem =`
  - `{ kind: "owner"; seq: number; text: string }`
  - `{ kind: "text"; seq: number; text: string }`
  - `{ kind: "tool"; seq: number; id: string; name: string; summary: string; input: unknown; result?: string; isError: boolean; children: TimelineItem[] }`
  - `{ kind: "card"; seq: number; requestId: string; toolName: string; input: unknown; answer?: { behavior: string; text: string }; pending: boolean }`
  - `{ kind: "turn"; seq: number; durationMs: number; error?: string }`
  - `{ kind: "system"; seq: number; text: string }`
- `buildTimeline(events: AgentEvent[], sessionState: string, worktree: string): TimelineItem[]`
- `toolSummary(name: string, input: unknown, worktree: string): string`

Rules: owner text comes only from `owner` events of type `user` (claude's replayed user messages are skipped). Tool results attach to their tool_use by `tool_use_id`. Events with `parent_tool_use_id` go into that tool's `children`. Thinking blocks and `system/init` are skipped. A card is `pending` when no `owner` `control_response` with its request ID exists and the session state is `requires_action`. A card without an answer in any other state renders as void. `host/*` events become `system` items (`Agent started`, `Agent resumed`, `Worktree recreated: <path>`, `Agent exited (code n)`).

- [ ] **Step 1: Write the failing tests** with event fixtures copied from Task 2's testdata: `ownerMessagesOnce`, `toolResultAttaches`, `subagentFoldsUnderTool`, `thinkingHidden`, `pendingCard`, `answeredCard`, `voidCardAfterFailure`, `turnDivider`, `hostLines`, and `toolSummary` cases (Bash command, Edit path relative to the worktree, Grep pattern, Task description, unknown tool name only). `Timeline.test.tsx`: `rendersMarkdown`, `expandsTool`, `keepsBottomWhileFollowing`, `stopsFollowingWhenScrolledUp`.
- [ ] **Step 2: Run** and see them fail.
- [ ] **Step 3: Implement.** Reuse the existing `Markdown` component of the task detail.
- [ ] **Step 4: Run** and see them pass.
- [ ] **Step 5: Commit** `feat(web): show the agent conversation`.

---

### Task 12: Input box, cards, interrupt

**Files:**
- Create: `web/src/features/agent/MessageBox.tsx`, `PermissionCard.tsx`, `QuestionCard.tsx`, and their CSS modules
- Modify: `web/src/features/agent/Timeline.tsx`, `AgentTab.tsx`
- Test: `MessageBox.test.tsx`, `PermissionCard.test.tsx`, `QuestionCard.test.tsx`

**Interfaces:**
- `MessageBox({ sessionId, finished })`: `Cmd+Enter` / `Ctrl+Enter` sends, the button reads `Send` or `Continue` when finished, disabled while sending, keeps the text on failure and shows the server's message.
- `PermissionCard({ sessionId, item })`: tool name, input rendering of §4.8 (Bash as code, Edit as path plus a diff of `old_string` and `new_string`, ExitPlanMode plan as Markdown, else JSON), `Allow`, `Deny` with an optional message.
- `QuestionCard({ sessionId, item })`: per question, header, option buttons (checkboxes for `multiSelect`), an `Other` field. Submit sends `allow` with `updated_input` = input plus `answers` (§4.8).
- Interrupt button in `AgentTab` while state is `running` or `requires_action`.

- [ ] **Step 1: Write the failing tests.** `sendsWithCmdEnter`, `sendIgnoresComposingEnter` (a keydown with `isComposing: true` sends nothing), `keepsTextOnFailure`, `continueWhenFinished`, `allowSendsUpdatedInput`, `denySendsMessage`, `editShowsDiff`, `questionSendsAnswers`, `multiSelectJoinsLabels`, `otherSendsTypedText`, `conflictShowsAlreadyAnswered` (409 from the server shows "Already answered" and collapses the card after a refetch), `interruptVisibleOnlyWhileWorking`.
- [ ] **Step 2: Run** and see them fail.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** and see them pass.
- [ ] **Step 5: Commit** `feat(web): answer agent prompts and send messages`.

---

### Task 13: Start dialog, toolbar, Merge and finish

**Files:**
- Create: `web/src/features/agent/StartAgentDialog.tsx`, `AgentToolbar.tsx`, `ChangesPopover.tsx`, `FinishDialog.tsx`, `choices.ts`, and CSS modules
- Modify: `web/src/features/task-detail/TaskHeader.tsx` (`Start agent` button), `web/src/features/tasks/TaskListPage.tsx` and `TaskDetail.tsx` (`Shift+A`), `web/src/lib/preferences.ts` (remember model, effort, mode), `web/src/features/task-detail/PullRequests.tsx` (link a fuda session ID to `?tab=agent` with that session selected instead of "Open in Paseo Desktop"), `AgentTab.tsx`
- Test: `StartAgentDialog.test.tsx`, `AgentToolbar.test.tsx`, `FinishDialog.test.tsx`, `choices.test.ts`, `PullRequests` test in `TaskDetail.test.tsx`

**Interfaces:**
- `choices.ts`: `MODELS = ["", "fable", "opus", "sonnet", "haiku"]`, `EFFORTS = ["", "low", "medium", "high", "xhigh", "max"]`, `MODES = ["auto", "acceptEdits", "manual", "plan"]` (`""` shows as `Default`).
- Start dialog prefilled with `renderLaunchText` like the Paseo dialog. Start visibility follows `useAgentStatus().available`, the project's `repo_path`, and online state (finished tasks allowed). `Shift+A` shows a toast with the reason when hidden.
- Toolbar per §4.8: session select (newest first, labeled by start time and branch), state label, `Preview` (when `preview_url`), `Copy path`, `Changes (n)`, `Interrupt`, `Merge and finish`. The changes list and the session (for `preview_url`) are refetched when a `result` event arrives on the stream (§4.12, §4.13).
- `FinishDialog`: lists `useFinishCandidates`, preselects one, disables a PR with its `reason`, offers `Finish without merging` when there are none, shows `KeptWorktrees` paths with copy buttons after success.

- [ ] **Step 1: Write the failing tests.** `refetchesChangesOnTurnEnd`, `startSendsChoices`, `startRemembersChoices`, `shiftARequiresRepoPath`, `startAllowedOnFinishedTask`, `copyPathWritesWorktree`, `changesCountAndList`, `previewHiddenWithoutUrl`, `finishPreselectsSinglePR`, `finishDisablesFailingChecks`, `finishWithoutMergingWhenNone`, `finishShowsKeptWorktree`, `prLinksToSession`.
- [ ] **Step 2: Run** and see them fail.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** and see them pass.
- [ ] **Step 5: Commit** `feat(web): start agents and finish tasks from the Agent tab`.

---

### Task 14: Stub mode in previews and e2e

**Files:**
- Modify: `internal/preview/start.go` (drop `FUDA_AGENT_` variables from the inherited environment, set `FUDA_AGENT_STUB=1` and `FUDA_AGENT_WORKTREE_DIR=<data>/worktrees`, create `<data>/demo-repo` with one commit on a fresh preview), `scripts/seed.sh` (when `DEMO_REPO_PATH` is set, `fuda project update MOD --repo-path "$DEMO_REPO_PATH"`), the preview seed hook that runs it, `web/e2e/global-setup.ts` (stub mode, a scratch repo, `DEMO_REPO_PATH`)
- Create: `web/e2e/agent.spec.ts`
- Test: `internal/preview/start_test.go`, `web/e2e/agent.spec.ts`

- [ ] **Step 1: Write the failing tests.** `TestPreviewEnvSetsAgentStub`, `TestFreshPreviewCreatesDemoRepo`. `agent.spec.ts`: one flow on MOD-1: `Shift+A`, start with prompt `STUB-APPROVE`, see the `Needs you` badge, Allow, see `Your turn`, send `STUB-ASK`, pick Blue, see `Chosen: Blue`, `Merge and finish`, `Finish without merging`, task is Done and the badge is gone. A second test reloads the page mid-session and sees the same timeline.
- [ ] **Step 2: Run** `go test ./internal/preview/` and `make web-e2e` and see them fail.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** both and see them pass. Run `make preview` and check the flow by hand in the printed URL.
- [ ] **Step 5: Commit** `test(e2e): drive agent sessions against the stub claude`.

---

### Task 15: Documentation

**Files:**
- Modify: `docs/superpowers/specs/2026-10-24-fuda-design.md` (section 5 and the agent launching non-goal point to the new spec), `docs/superpowers/specs/2026-10-25-fuda-paseo-launch-design.md` (one line: agent sessions run next to it), `AGENTS.md` (status paragraph, layout line for `internal/agent/`), `README.md` (agent sessions usage), `deploy/README.md` (`gh` and login shell requirements, add `~/.fuda/worktrees` to the Claude Code sandbox read allowlist, `[agent]` and `[github]` config keys), `docs/superpowers/specs/2026-10-31-fuda-agent-sessions-design.md` (status line: implemented)

- [ ] **Step 1: Update the documents.**
- [ ] **Step 2: Run** `make ci` and quote the result.
- [ ] **Step 3: Commit** `docs: describe agent sessions`.
