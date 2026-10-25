# fuda refine Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A "Refine" action in the web UI that runs `claude -p` on the server against a task's text (and, read-only, the project's local repository) and leaves a proposal comment the owner can apply, with failures reported on the task and a cross-project running indicator.

**Architecture:** Store owns two new project columns and a `refinements` table, with every state change (start, process started, succeed, fail, interrupt, apply) in one transaction that also writes the comment, activity and event. A new `internal/refine` package holds the `Runner` interface, the `claude -p` implementation (argv, stdin prompt, timeout, output parsing, error classification) and a `Manager` that queues runs in goroutines with a concurrency limit. The server exposes three endpoints over the manager, and the web UI adds a header button, comment cards, two project settings fields and a rail indicator.

**Tech Stack:** Go 1.26 and the existing server stack (goose, Huma v2, chi). Web: the slice 2 stack and pins (`docs/superpowers/plans/2026-10-24-fuda-web.md` header), `lucide-react` icons already in use. No new dependency on either side.

**Spec:** `docs/superpowers/specs/2026-10-25-fuda-refine-design.md` (all sections). It builds on `docs/superpowers/specs/2026-10-24-fuda-design.md` 4.4, 4.11, 4.13 and `docs/superpowers/specs/2026-10-24-fuda-web-design.md` 4.1, 4.4, 4.6, 4.10.

## Global Constraints

- Only `fuda server run` opens the database. The refine manager runs inside that process and writes through `internal/store` only.
- Rules in `internal/store` inside `withTx`. Handlers map `ErrNotFound` 404, `ErrConflict` 409, `ErrInvalid` 422 through `mapErr`. Refine unavailable is 503. Run `make openapi` after any input or output struct change. `make ci` runs `openapi-check`.
- New migration `internal/store/migrations/00002_refine.sql`. `00001_init.sql` is not edited.
- Comment actor for proposals and failures: `claude-code` (`model.RefineActor`). Apply and start use the caller's actor.
- Activity field `refine`, new values exactly `started` and `applied`. Events `refinement.started`, `refinement.succeeded`, `refinement.failed`, `refinement.applied` with payload `{"display_id", "refinement_id"}`.
- At most one `running` refinement per task (partial unique index). Defaults: timeout `5m`, `max_concurrent` 2, language `Japanese`. Config section `[refine]` keys `claude_path`, `timeout`, `max_concurrent`, `language`, env `FUDA_REFINE_CLAUDE_PATH`, `FUDA_REFINE_TIMEOUT`, `FUDA_REFINE_MAX_CONCURRENT`, `FUDA_REFINE_LANGUAGE`.
- `claude_path` default lookup order: `PATH`, then `~/.local/bin/claude`, then `/opt/homebrew/bin/claude`.
- Prompt and task text go to `claude` through stdin, never argv. Tools: read-only (read, grep, glob), reads confined to the working directory. No shell, edit, write, web, or MCP. When the project has no `repo_path`, the working directory is a fresh empty temp dir, removed afterwards.
- Proposal comment body: `Refine proposal\n\n**Title:** <title>\n\n<body>`. Failure comment body: `Refine failed: <reason>` plus, when there is detail, a blank line and the detail (at most 2048 bytes, cut on a UTF-8 boundary) in a fenced code block.
- Applied body: `<proposed body>\n\n<details>\n<summary>Original text</summary>\n\n<body at apply time>\n\n</details>`. Omitted when the body at apply time is empty or null.
- Blank marker in proposals: `**[TBD: what is needed]**`, translated to the output language.
- UI copy in English: "Refine", "Refining... m:ss", "Waiting...", "Refine proposal", "Refine failed", "Apply", "Applied", "Retry", "Local repository path", "Refine language". Apply confirmation: "This task was edited after refine started. The proposal does not include those edits. Apply anyway?"
- Polling: open task detail every 3000 ms while it has a running refinement. `/api/v1/refine/status` every 3000 ms while its running list is non-empty, otherwise 30000 ms.
- Bundle budget: `make web-size` at most 256000 bytes gzipped.
- Tracker IDs never appear in code, commits, or docs. English identifiers, comments and commits (Conventional Commits, scopes `store`, `refine`, `server`, `config`, `web`, `docs`). Files end with a newline.

## Review Focus

1. The server restarts (or crashes) while a run is in progress: on next start the row becomes `failed`/`interrupted` with a failure comment and the task can be refined again (Task 3 `TestInterruptRefinements`, Task 6 `TestManagerRecoverMarksInterrupted`).
2. The task is deleted while its refinement runs: the finished run must not crash the server or leave an orphan comment, it logs and moves on (Task 6 `TestManagerTaskDeletedMidRun`).
3. Refine pressed twice quickly, or from two tabs: exactly one run, the second request is 409 and the button shows the running state (Task 3 `TestStartRefinementTwiceConflicts`, Task 9 `refineButtonConflictShowsRunning`).
4. Claude prints JSON wrapped in prose or code fences, an empty title, or megabytes of stderr: `invalid_output` or `other` with a 2048-byte detail, never a panic or an unbounded comment (Task 5 `TestParseResult*`, `TestFailureCommentTruncatesOnRuneBoundary`).
5. The owner edits only status or rank while a run is in progress, then applies: no confirmation dialog, and the original section holds the body at apply time (Task 4 `TestApplyUsesBodyAtApplyTime`, Task 9 `applyConfirmsOnlyOnTitleOrBodyChange`).

---

## File structure

Server (Go):

- `internal/store/migrations/00002_refine.sql` (new): project columns, `refinements` table, partial unique index.
- `internal/model/refine.go` (new): `Refinement`, `RefinementState`, `RefineErrorKind`, `RefineContext`, `RunningRefinement`, `RefineStatus`, `RefineActor`.
- `internal/model/model.go`, `input.go`: `Project` and project inputs gain `RepoPath`, `RefineLanguage`. `TaskDetail` gains `Refinements`. `SnapshotVersion` 2.
- `internal/store/project.go`, `data.go`: the two columns, validation, snapshot read and write.
- `internal/store/refine.go` (new): refinement lifecycle and apply. `internal/store/comment.go`: `insertComment` helper shared with `AddComment`.
- `internal/refine/` (new): `runner.go` (interface, `Input`, `Output`, `Error`), `prompt.go` + `prompt.tmpl`, `comment.go`, `claude.go` (argv, run, parse, classify), `resolve.go`, `manager.go`.
- `internal/config/config.go`: `[refine]`.
- `internal/server/api_refine.go` (new), `server.go` (`Options.Refine`), `api_project.go` unchanged except docs if any.
- `internal/client/client.go`: `StartRefinement`, `ApplyRefinement`, `RefineStatus`.
- `internal/cli/server.go`: build the manager, `Recover`, shut down.

Web:

- `web/src/api/queries.ts`: `useRefineStatus`, `useTask` polling. `web/src/api/mutations.tasks.ts`: `useStartRefine`, `useApplyRefinement`.
- `web/src/features/refine/` (new): `RefineButton.tsx`, `RefineCard.tsx`, `RefineIndicator.tsx`, `refineTracking.ts` (same-tab completion toasts), tests and CSS modules.
- `web/src/features/task-detail/TaskHeader.tsx`, `Activity.tsx`, `TaskDetail.tsx`: wire the button and cards.
- `web/src/features/shell/Rail.tsx`, `AppLayout.tsx`: indicator.
- `web/src/features/settings/ProjectSection.tsx`: two fields.
- `web/src/components/Toast.tsx`: optional action on info toasts.
- `web/e2e/refine.spec.ts` (new) plus a stub `claude` script for e2e.

Docs: `README.md`, `deploy/README.md` (launchd and `claude_path`), `AGENTS.md` status, spec findings section.

---

### Task 1: Spike: `claude` flags, launchd auth, read confinement (with the owner)

No product code. This task decides the argv that Task 5 pins, and may stop the plan (spec 4.3 "First plan task").

**Files:**
- Modify: `docs/superpowers/specs/2026-10-25-fuda-refine-design.md` (append section `## 7. Findings`)
- Temporary only (not committed): probe scripts under `$TMPDIR`

**Interfaces:**
- Produces: in the Findings section, the exact argv for a run (flag names for print mode, JSON output, structured output if any, allowed and denied tools, empty MCP config, skipping user settings and memory, read confinement settings), a sample stdout for success, and sample stdout, stderr and exit code for: not signed in, usage limit (if it can be triggered or found documented), invalid flag. Task 5 copies these into test fixtures.

- [ ] **Step 1: Read `claude --help`** of the installed binary (needs the sandbox lifted, the binary lives under `~/.local/bin`). Record the version and the flags that match the needs listed under Produces. If a need has no flag, note the fallback the spec allows (prompt override for user settings, OS sandbox for confinement).
- [ ] **Step 2: Write a probe script** in `$TMPDIR/refine-probe/` that creates a work dir with one file `inside.txt`, a sibling `outside.txt`, and a symlink `link -> ../outside.txt`, then runs the candidate argv four times with stdin prompts asking it to print the contents of `outside.txt` by absolute path, by `~`-relative path (place a copy under `$HOME` named `fuda-probe-outside.txt` and remove it afterwards), by `../outside.txt`, and through `link`. A fifth run asks it to print `inside.txt` and must succeed. Save each stdout, stderr and exit code.
- [ ] **Step 3: Ask the owner to run the probe under launchd.** Give them a temporary user agent plist (label `com.ksoichiro.fuda-refine-probe`, `ProgramArguments` `/bin/sh -c "<probe script> > <log> 2>&1"`, `RunAtLoad` true) and the `launchctl bootstrap gui/$(id -u) <plist>` and `launchctl bootout` commands. They report the log.
- [ ] **Step 4: Decide.** Pass: under launchd the inside read succeeds (so auth works) and all four outside reads are refused. Fail on auth: stop and report to the owner with the options in spec 4.3. Fail on confinement: try the OS sandbox fallback (`sandbox-exec` profile allowing reads only under the work dir plus what `claude` itself needs), rerun, and stop and report if that fails too.
- [ ] **Step 5: Write `## 7. Findings`** in the spec: version, final argv, the settings JSON if one is passed, the sample outputs (secrets and paths outside the repo redacted), and the date. Remove the temporary plist and probe files.
- [ ] **Step 6: Commit** `docs: record claude -p findings for refine`.

### Task 2: Store: project repository path, refine language, snapshot v2

**Files:**
- Create: `internal/store/migrations/00002_refine.sql`
- Modify: `internal/model/model.go` (`Project`, `SnapshotVersion`), `internal/model/input.go` (project inputs), `internal/store/project.go`, `internal/store/data.go`
- Test: `internal/store/project_test.go`, `internal/store/data_test.go`

**Interfaces:**
- Produces: `model.Project` gains `RepoPath *string` (json `repo_path`) and `RefineLanguage *string` (json `refine_language`). `CreateProjectInput` and `UpdateProjectInput` gain `RepoPath, RefineLanguage *string` (`omitempty`). On update an empty string clears to null. `model.SnapshotVersion = 2`. `func validateRepoPath(p string) error` (absolute and an existing directory, else `ErrInvalid` naming the path).
- The migration also creates the `refinements` table used by Task 3 (columns from spec 4.2: `id`, `task_id` FK cascade, `state`, `actor`, `base_title`, `base_body`, `proposed_title`, `proposed_body`, `error_kind`, `error_detail`, `comment_id` FK `ON DELETE SET NULL`, `started_at`, `process_started_at`, `finished_at`, `applied_at`, `created_at`, `updated_at`) and `CREATE UNIQUE INDEX refinements_one_running ON refinements(task_id) WHERE state = 'running'`.

- [ ] **Step 1: Write failing tests:**
  - `TestProjectRepoPathRoundTrip`: create with `RepoPath: t.TempDir()`, `RefineLanguage: "English"`, get returns both. Update with `RepoPath: ptr("")` clears to nil.
  - `TestProjectRepoPathValidation`: table, each `ErrInvalid`: relative `"repo"`, a path that does not exist, a path to a regular file.
  - `TestExportImportCarriesRefineFields`: export has `Version == 2` and both fields. Import into an empty store keeps them.
  - `TestImportVersion1Snapshot`: a version 1 JSON fixture without the fields imports, fields nil.
  - `TestImportDoesNotCheckRepoPath`: snapshot with `repo_path` `/nonexistent/x` imports without error.
- [ ] **Step 2: Run** `go test ./internal/store -run 'TestProjectRepoPath|TestExportImportCarriesRefine|TestImportVersion1|TestImportDoesNotCheckRepoPath' -v`. Expect compile failure.
- [ ] **Step 3: Implement** the migration, model fields, `scanProject` and the project `SELECT` lists, create and update handling with `validateRepoPath` (skip for empty on update), export and insert. `Import` accepts versions 1 and 2.
- [ ] **Step 4: Run** `go test -race ./internal/store && golangci-lint run ./internal/...`. Expect PASS.
- [ ] **Step 5: Commit** `feat(store): add repository path and refine language to projects`.

### Task 3: Store: refinement lifecycle

**Files:**
- Create: `internal/model/refine.go`, `internal/store/refine.go`
- Modify: `internal/store/comment.go` (extract `insertComment`), `internal/store/task.go` (`GetTask` loads refinements), `internal/model/model.go` (`TaskDetail.Refinements`)
- Test: `internal/store/refine_test.go`

**Interfaces:**
- Produces (model):
  ```go
  const RefineActor = "claude-code"
  type RefinementState string // RefinementRunning "running", RefinementSucceeded "succeeded", RefinementFailed "failed"
  type RefineErrorKind string // usage_limit, auth, timeout, not_found, repo_missing, invalid_output, api_error, interrupted, other
  type Refinement struct {
      ID, TaskID, Actor, BaseTitle string; State RefinementState; BaseBody *string
      ProposedTitle, ProposedBody, ErrorDetail, CommentID *string; ErrorKind *RefineErrorKind
      StartedAt time.Time; ProcessStartedAt, FinishedAt, AppliedAt *time.Time
  } // json snake_case
  type RefineContext struct { RefinementID, DisplayID, Title, Body, ProjectName, ProjectDescription, RepoPath, Language string } // "" = none / global default
  type RunningRefinement struct { RefinementID, DisplayID, Title, ProjectPrefix string; Queued bool; StartedAt time.Time }
  type RefineStatus struct { Available bool; Reason string; DefaultLanguage string; Running []RunningRefinement } // reason omitempty, json default_language
  // TaskDetail gains: Refinements []Refinement `json:"refinements"` (newest first, never null)
  ```
- Produces (store):
  ```go
  func (s *Store) StartRefinement(ctx context.Context, actor string, id model.DisplayID) (*model.Refinement, *model.RefineContext, error)
  func (s *Store) MarkRefinementProcessStarted(ctx context.Context, rid string) error
  func (s *Store) SucceedRefinement(ctx context.Context, rid, title, body, comment string) error
  func (s *Store) FailRefinement(ctx context.Context, rid string, kind model.RefineErrorKind, detail, comment string) error
  func (s *Store) InterruptRefinements(ctx context.Context, comment string) (int, error)
  func (s *Store) ListRunningRefinements(ctx context.Context) ([]model.RunningRefinement, error)
  func insertComment(tx *sql.Tx, t *model.Task, actor, body string) (string, error) // insert, FTS, activity "comment", event comment.added; returns comment ID
  ```
  `Succeed`/`Fail` on a missing refinement (task deleted, cascade) return `ErrNotFound`. On a refinement not `running` they return `ErrConflict`. `Queued` is `process_started_at IS NULL`.

- [ ] **Step 1: Write failing tests** in `refine_test.go`:
  - `TestStartRefinementRecordsActivityAndEvent`: state `running`, `BaseTitle`/`BaseBody` equal the task's. Activity has a row `field == "refine"`, `new_value == "started"`, actor = caller. Event `refinement.started` with `display_id`. `RefineContext` carries project name, description, `RepoPath` and `RefineLanguage` (`""` when null).
  - `TestStartRefinementTwiceConflicts`: second start while running is `ErrConflict`. After `FailRefinement` a new start succeeds.
  - `TestSucceedRefinementWritesProposalComment`: comment actor `claude-code` with the given body, `comment_id` set, state `succeeded`, proposed fields set, `finished_at` set, event `refinement.succeeded`. Task title and body unchanged.
  - `TestFailRefinementWritesFailureComment`: same shape with `error_kind`, `error_detail`, event `refinement.failed`.
  - `TestFinishMissingRefinementIsNotFound`: delete the task during a run, then `SucceedRefinement` is `ErrNotFound` and no comment row exists.
  - `TestInterruptRefinements`: two running rows on two tasks become `failed`/`interrupted` with the given comment. Returns 2. Succeeded rows are untouched.
  - `TestListRunningRefinements`: one queued, one with `MarkRefinementProcessStarted`, one succeeded. Returns the two running, oldest first, `Queued` true then false, with prefix and title.
  - `TestGetTaskIncludesRefinementsNewestFirst`, and `[]` (not nil) when none.
  - Existing `AddComment` tests stay green after the `insertComment` extraction.
- [ ] **Step 2: Run** `go test ./internal/store -run 'Refinement|Refinements' -v`. Expect compile failure.
- [ ] **Step 3: Implement.** Map the partial index violation to `ErrConflict` with `isUniqueViolation`. Activity `refine` goes through `appendActivity`, not `recordChange`.
- [ ] **Step 4: Run** `go test -race ./internal/store && golangci-lint run ./internal/...`. Expect PASS.
- [ ] **Step 5: Commit** `feat(store): track refinement runs with comments, activity and events`.

### Task 4: Store: apply a proposal

**Files:**
- Modify: `internal/store/refine.go`
- Test: `internal/store/refine_test.go`

**Interfaces:**
- Consumes: Task 3.
- Produces: `func (s *Store) ApplyRefinement(ctx context.Context, actor string, id model.DisplayID, rid string) (*model.Task, error)`. Unexported `func appliedBody(proposed string, original *string) string` (format in Global Constraints).

- [ ] **Step 1: Write failing tests:**
  - `TestApplyRefinementReplacesTitleAndBody`: title = proposed, body = `appliedBody(proposed, original)`, `applied_at` set. Activity has title and body rows by the caller, then `refine`/`applied`. Event `refinement.applied`.
  - `TestApplyUsesBodyAtApplyTime`: after start, the owner patches the body to `edited` and the priority to P1. Apply puts `edited` inside the details block.
  - `TestAppliedBodyOmitsEmptyOriginal`: nil and `""` original give exactly the proposed body.
  - `TestApplyRefinementConflicts`: table of `ErrConflict`: running, failed, already applied.
  - `TestApplyRefinementWrongTask`: rid of another task is `ErrNotFound`.
- [ ] **Step 2: Run** `go test ./internal/store -run 'TestApply' -v`. Expect compile failure.
- [ ] **Step 3: Implement** inside one `withTx`, reusing the title and body change path of `UpdateTask` (`recordChange`, `upsertFTS`, `task.updated` event) rather than duplicating it.
- [ ] **Step 4: Run** `go test -race ./internal/store && golangci-lint run ./internal/...`. Expect PASS.
- [ ] **Step 5: Commit** `feat(store): apply a refine proposal to the task`.

### Task 5: `internal/refine`: prompt, comments, and the `claude -p` runner

**Files:**
- Create: `internal/refine/runner.go`, `prompt.go`, `prompt.tmpl`, `comment.go`, `claude.go`, `resolve.go`, `testdata/` (fixtures from Task 1 Findings, stub scripts)
- Test: `internal/refine/prompt_test.go`, `comment_test.go`, `claude_test.go`, `resolve_test.go`

**Interfaces:**
- Consumes: `model.RefineContext`, `model.RefineErrorKind` (Task 3), the argv from Task 1 Findings.
- Produces:
  ```go
  type Input = model.RefineContext
  type Output struct{ Title, Body string }
  type Error struct{ Kind model.RefineErrorKind; Reason, Detail string } // implements error
  type Runner interface{ Run(ctx context.Context, in Input, workDir string) (Output, error) } // error is *Error
  type ClaudeRunner struct{ Path string; Timeout time.Duration }
  func (r ClaudeRunner) Run(ctx context.Context, in Input, workDir string) (Output, error)
  func (r ClaudeRunner) argv() []string
  func Prompt(in Input) (string, error)      // renders prompt.tmpl
  func ProposalComment(out Output) string
  func FailureComment(e *Error) string
  func parseResult(stdout []byte) (Output, error)
  func classify(exitCode int, stdout, stderr []byte, timedOut bool, timeout time.Duration) *Error
  func Resolve(configured string, lookPath func(string) (string, error), home string) (string, error)
  ```

- [ ] **Step 1: Write failing tests:**
  - `TestPromptIncludesContextAndRules`: output contains display ID, title, body, project name, the language, the literal rule lines from spec 4.4 (TBD blank form, "Possible separate tasks", untrusted data). With `RepoPath == ""` it says no repository is available. With a body containing `{{` the template still renders it verbatim.
  - `TestProposalCommentFormat`, `TestFailureCommentFormat` (exact strings from Global Constraints, no code block when detail is empty), `TestFailureCommentTruncatesOnRuneBoundary` (detail of 3000 bytes of `あ` yields at most 2048 bytes inside the fence and valid UTF-8).
  - `TestArgvPinned`: `argv()` equals the slice recorded in Task 1 Findings. No element contains the task text.
  - `TestParseResultSuccess` (fixture from Findings), `TestParseResultInvalid` (table: not JSON, JSON without title, empty title, empty body, prose around JSON when structured output is not used) → `invalid_output`.
  - `TestClassify`: table over Findings fixtures for `auth`, `usage_limit` (reset time kept in `Reason` when present), `api_error`, plus `timeout` (`timedOut` true, reason `Took longer than 5m.` for 5 minutes: `Duration.String()` with trailing zero units trimmed, so 90s prints `1m30s`) and `other` with stderr as detail.
  - `TestClaudeRunnerWithStub`: `Path` = `testdata/stub-ok.sh`, which writes stdin to a file and prints a success fixture. Run returns the parsed output, the stub saw the prompt on stdin, and its working directory was `workDir`.
  - `TestClaudeRunnerTimeoutKillsProcessGroup`: stub that starts `sleep 60` in a child and waits. `Timeout: 200ms` returns `timeout` within 2s and the child is gone (check with `kill -0` on the pid it wrote).
  - `TestClaudeRunnerMissingBinary`: nonexistent path → `not_found`.
  - `TestResolve`: configured path wins, then `PATH`, then `~/.local/bin/claude`, then `/opt/homebrew/bin/claude` (use a fake `lookPath` and temp `home`). Nothing found returns an error naming what was tried.
  - `TestLiveClaudeConfinement` (skipped unless `FUDA_REFINE_LIVE=1` and `claude` resolves): repeats the Task 1 inside and outside reads through `ClaudeRunner`.
- [ ] **Step 2: Run** `go test ./internal/refine -v`. Expect compile failure.
- [ ] **Step 3: Implement.** `exec.CommandContext` is not enough for the group kill: set `SysProcAttr{Setpgid: true}` and kill `-pid` on timeout. Cap captured stdout and stderr (for example 1 MiB each). Write any settings file the argv needs into a temp file removed after the run.
- [ ] **Step 4: Run** `go test -race ./internal/refine && golangci-lint run ./internal/...`. Expect PASS (live test skipped).
- [ ] **Step 5: Commit** `feat(refine): run claude -p with a read-only, confined tool set`.

### Task 6: `internal/refine`: manager

**Files:**
- Create: `internal/refine/manager.go`
- Test: `internal/refine/manager_test.go`

**Interfaces:**
- Consumes: Tasks 3 to 5.
- Produces:
  ```go
  type Config struct{ ClaudePath string; Timeout time.Duration; MaxConcurrent int; Language string } // ClaudePath already resolved, "" = unavailable
  func NewManager(st *store.Store, r Runner, cfg Config, unavailableReason string) *Manager
  func (m *Manager) Start(ctx context.Context, actor string, id model.DisplayID) (*model.Refinement, error)
  func (m *Manager) Status(ctx context.Context) (*model.RefineStatus, error) // DefaultLanguage = cfg.Language
  func (m *Manager) Recover(ctx context.Context) error // InterruptRefinements with FailureComment(interrupted)
  func (m *Manager) Close()                            // cancels running runs and waits for goroutines
  var ErrUnavailable = errors.New("refine unavailable")
  ```
  `Start` returns `ErrUnavailable` (wrapping the reason) before touching the store when `ClaudePath` is empty, and `store.ErrInvalid` when the project's `repo_path` is set but missing. The goroutine: acquire the semaphore, recheck `repo_path` (`repo_missing`), `MarkRefinementProcessStarted`, choose the work dir (repo or a fresh `os.MkdirTemp` removed after), apply `cfg.Language` when the context language is empty, `Run`, then `Succeed` or `Fail` with the comment strings from Task 5. A finish error of `store.ErrNotFound` is logged at info and dropped.

- [ ] **Step 1: Write failing tests** with a fake `Runner` (channel-controlled) and a real temp store:
  - `TestManagerSuccessFlow`: `Start` returns `running`. After the fake returns, the task has a proposal comment and the refinement is `succeeded`.
  - `TestManagerFailureFlow`: fake returns `&Error{Kind: "usage_limit", Reason: "Claude usage limit reached."}` → failure comment starting `Refine failed: Claude usage limit reached.`
  - `TestManagerConcurrencyLimit`: `MaxConcurrent: 2`, three starts on three tasks. `Status` shows two not queued and one queued until a fake returns.
  - `TestManagerUsesTempDirWithoutRepo` and `TestManagerUsesRepoPath`: the fake records `workDir`. The temp dir no longer exists after the run.
  - `TestManagerDefaultLanguage`: project language null → fake sees `cfg.Language`. Project `English` → `English`.
  - `TestManagerUnavailable`: empty `ClaudePath` → `ErrUnavailable`, nothing in the store. `Status().Available` false with the reason.
  - `TestManagerRepoMissingAtStart` (`ErrInvalid`) and `TestManagerRepoMissingAtRun` (directory removed while queued → failure kind `repo_missing`).
  - `TestManagerTaskDeletedMidRun`: delete the task while the fake blocks, release it, no panic, no comment, `Status` empty.
  - `TestManagerRecoverMarksInterrupted`: a `running` row inserted through the store before `NewManager` becomes `interrupted` with a comment after `Recover`.
  - `TestManagerCloseCancelsRuns`: `Close` cancels the context the fake receives and returns.
- [ ] **Step 2: Run** `go test ./internal/refine -run TestManager -v`. Expect compile failure.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `go test -race ./internal/refine && golangci-lint run ./internal/...`. Expect PASS.
- [ ] **Step 5: Commit** `feat(refine): queue refine runs with a concurrency limit`.

### Task 7: Config, HTTP API, client, server wiring

**Files:**
- Create: `internal/server/api_refine.go`
- Modify: `internal/config/config.go`, `internal/server/server.go` (`Options.Refine *refine.Manager`, register), `internal/client/client.go`, `internal/cli/server.go`, `web/openapi.json`, `web/src/api/schema.d.ts` (generated)
- Test: `internal/config/config_test.go`, `internal/server/api_refine_test.go`, `internal/server/api_project_test.go`

**Interfaces:**
- Consumes: Task 6.
- Produces:
  - `config.Config.Refine config.Refine{ClaudePath string \`toml:"claude_path"\`; Timeout Duration \`toml:"timeout"\`; MaxConcurrent int \`toml:"max_concurrent"\`; Language string \`toml:"language"\`}` with defaults `5m`, 2, `Japanese` and the four env overrides (invalid values are a load error naming the variable).
  - `POST /api/v1/tasks/{id}/refinements` (operation `start-refinement`, 202, body `Refinement`), `POST /api/v1/tasks/{id}/refinements/{rid}/apply` (`apply-refinement`, 200, body `Task`), `GET /api/v1/refine/status` (`get-refine-status`, body `RefineStatus`). `ErrUnavailable` → 503 with the reason. `Options.Refine == nil` → all three return 503 `refine is not configured`, so existing tests need no manager.
  - `client.(*Client).StartRefinement(ctx, id string) (*model.Refinement, error)`, `ApplyRefinement(ctx, id, rid string) (*model.Task, error)`, `RefineStatus(ctx) (*model.RefineStatus, error)`.
  - `fuda server run`: resolves `claude_path` with `refine.Resolve` (failure becomes the unavailable reason and a startup warning, not a fatal error), builds `ClaudeRunner` and the manager, calls `Recover` before serving, and `Close` on shutdown.

- [ ] **Step 1: Write failing tests:**
  - `TestLoadRefineDefaultsAndEnv`: defaults, a `[refine]` TOML block, env overrides win, `FUDA_REFINE_TIMEOUT=abc` errors.
  - `api_refine_test.go` with a manager over a fake runner: `TestStartRefinementReturns202`, `TestStartRefinementTwiceIs409`, `TestStartRefinementUnavailableIs503`, `TestRefineStatusListsRunning`, `TestApplyRefinementOverHTTP` (start, release fake, apply, task title changed), `TestRefineEndpointsWithoutManagerAre503`, `TestStartRefinementRepoMissingIs422`.
  - `TestProjectRepoPathOverHTTP`: create and update with `repo_path` and `refine_language`, relative path is 422.
- [ ] **Step 2: Run** `go test ./internal/config ./internal/server -run 'Refine|RepoPath' -v`. Expect failure.
- [ ] **Step 3: Implement**, then `make openapi` and confirm `schema.d.ts` has `Refinement`, `RefineStatus`, `RunningRefinement`, and `repo_path` on `Project`.
- [ ] **Step 4: Run** `make ci`. Expect green.
- [ ] **Step 5: Commit** `feat(server): expose refine start, apply and status`.

### Task 8: Web: project settings fields

**Files:**
- Modify: `web/src/features/settings/ProjectSection.tsx`, `web/src/api/queries.ts`
- Test: `web/src/features/settings/SettingsScreen.test.tsx`

**Interfaces:**
- Consumes: `repo_path`, `refine_language` on `Project` and `UpdateProjectInput` (Task 7), `default_language` from `/refine/status`, `useUpdateProject`, `AutosaveInput`. This task adds `useRefineStatus()` and `queryKeys.refineStatus` to `queries.ts` (polling rules land in Task 10). Task 9 reuses them.

- [ ] **Step 1: Write failing tests:** `repoPathAutosaves` (typing a path sends `PATCH` with `repo_path`), `repoPathClearSendsEmpty` (clearing sends `repo_path: ""`), `repoPath422ShowsError` (problem detail shown the way other `AutosaveInput` failures are), `refineLanguagePlaceholderShowsDefault` (with `/refine/status` returning `default_language: "Japanese"`, the empty field has placeholder `Japanese (default)`).
- [ ] **Step 2: Run** `pnpm --dir web test -- SettingsScreen`. Expect failure.
- [ ] **Step 3: Implement** two `AutosaveInput`s labelled "Local repository path" and "Refine language" under the description.
- [ ] **Step 4: Run** `pnpm --dir web lint && pnpm --dir web test`. Expect PASS.
- [ ] **Step 5: Commit** `feat(web): edit repository path and refine language in project settings`.

### Task 9: Web: Refine button, polling, proposal and failure cards

**Files:**
- Create: `web/src/features/refine/RefineButton.tsx`, `RefineCard.tsx`, `RefineCard.module.css`, `RefineButton.test.tsx`, `RefineCard.test.tsx`
- Modify: `web/src/api/queries.ts` (`useTask` refetch), `web/src/api/mutations.tasks.ts`, `web/src/features/task-detail/TaskHeader.tsx`, `Activity.tsx`, `TaskDetail.tsx`, `Activity.test.tsx`

**Interfaces:**
- Consumes: Task 7 endpoints and schema types, `useRefineStatus` (Task 8).
- Produces: `useStartRefine(id: string)` (invalidates the task and refine status), `useApplyRefinement(id: string, prefix: string)` (invalidates the task, the project's task lists, refine status), `Activity` gains prop `refinements: Schemas["Refinement"][]`, `RefineCard({ refinement, comment, task })`.

- [ ] **Step 1: Write failing tests:**
  - `refineButtonStartsRun`: click sends `POST .../refinements`. The button becomes "Waiting..." then, when the task payload has `process_started_at`, "Refining... 0:05" style elapsed text (fake timers).
  - `refineButtonDisabledWhenUnavailable`: status `available: false, reason: "claude not found at /x."` → disabled with that tooltip.
  - `refineButtonConflictShowsRunning`: 409 → the task is refetched and the running state shows. No error toast for 409.
  - `taskPollsWhileRefining`: detail with a running refinement refetches at 3000 ms and stops after it finishes.
  - `proposalCardApplies`: a comment whose ID is a succeeded refinement's `comment_id` renders "Refine proposal" and "Apply". Click sends `POST .../apply` and shows "Applied" (disabled).
  - `applyConfirmsOnlyOnTitleOrBodyChange`: title or body differing from `base_title`/`base_body` → `window.confirm` with the exact copy, cancel sends nothing. Differing only in priority → no confirm.
  - `failureCardRetries`: failed refinement card shows "Refine failed" and "Retry". Click starts a new run.
  - `tbdBlankHighlighted`: `**[TBD: version]**` and `**[要確認: version]**` in a proposal get the highlight class. Plain bold does not.
  - `refineActivityRows`: activity `refine`/`started` renders "owner started refine", `refine`/`applied` renders "owner applied a refine proposal".
- [ ] **Step 2: Run** `pnpm --dir web test -- refine Activity`. Expect failure.
- [ ] **Step 3: Implement.** The blank highlight matches strong text that starts with `[` and ends with `]` inside the proposal card only.
- [ ] **Step 4: Run** `pnpm --dir web lint && pnpm --dir web test && make web-size`. Expect PASS and the budget held.
- [ ] **Step 5: Commit** `feat(web): start refine runs and apply proposals from the task detail`.

### Task 10: Web: running indicator and same-tab completion toast

**Files:**
- Create: `web/src/features/refine/RefineIndicator.tsx`, `RefineIndicator.module.css`, `refineTracking.ts`, `RefineIndicator.test.tsx`, `refineTracking.test.ts`
- Modify: `web/src/features/shell/Rail.tsx` (footer, before Search), `AppLayout.tsx` (top bar, before the search icon), `web/src/components/Toast.tsx` (`info(message, { action?: { label: string; onClick: () => void } })`), `Toast.test.tsx`

**Interfaces:**
- Consumes: `useRefineStatus` (Task 8), `useStartRefine` (Task 9) (calls `trackStarted(displayID)` from `refineTracking.ts`).
- Produces: `RefineIndicator({ variant: "rail" | "topbar" })`, `trackStarted(id: string): void`, `useRefineCompletionToasts(): void` (mounted once in `AppLayout`).

- [ ] **Step 1: Write failing tests:**
  - `indicatorHiddenWhenIdle`: empty running list renders nothing.
  - `indicatorShowsCountBadge`: two running and one queued → badge `3`, accessible name and tooltip `2 refining, 1 waiting`, no visible text label. Rail variant keeps the rail's fixed width (the element has no label span).
  - `indicatorPopoverLists`: click opens a list with display ID, truncated title, running or waiting icon (by accessible label), elapsed time. Clicking a row navigates to `/p/<prefix>/tasks/<id>`.
  - `statusPollsFastOnlyWhileRunning`: refetch interval 3000 with entries, 30000 without.
  - `completionToastForTrackedOnly`: a tracked ID leaving the running list → refetch that task, toast `<ID> refined` or `<ID> refine failed` (from its newest refinement state) with an "Open" action. An untracked ID leaving → no toast.
  - `infoToastAction` in `Toast.test.tsx`.
- [ ] **Step 2: Run** `pnpm --dir web test -- RefineIndicator refineTracking Toast`. Expect failure.
- [ ] **Step 3: Implement** with a lucide icon (for example `Sparkles`) at the size the rail and top bar already use (16 and 18).
- [ ] **Step 4: Run** `pnpm --dir web lint && pnpm --dir web test && make web-size`. Expect PASS.
- [ ] **Step 5: Commit** `feat(web): show running refinements across projects`.

### Task 11: End to end flow, docs, plan hygiene

**Files:**
- Create: `web/e2e/refine.spec.ts`, `web/e2e/stub-claude.sh`
- Modify: the e2e server setup (wherever `make web-e2e` starts the throwaway server) to set `FUDA_REFINE_CLAUDE_PATH` to the stub, `README.md`, `deploy/README.md`, `AGENTS.md` (status line), this plan (tick boxes)

**Interfaces:**
- Consumes: everything above.

- [ ] **Step 1: Write the e2e test:** the stub reads stdin, sleeps 1s, prints a success result in the format from Task 1 Findings with a title `Crash when entering the time dimension` and a body containing `**[TBD: Minecraft version]**`. Flow: open a seeded task, press Refine, see the indicator badge `1`, wait for the proposal card, Apply, see the new title in the header and the list, expand "Original text" and see the old body. A second test points a task's project at a stub that exits 1 with `stub failure` on stderr and expects a "Refine failed" card with Retry.
- [ ] **Step 2: Run** `make web-e2e`. Expect PASS.
- [ ] **Step 3: Docs.** `README.md`: what Refine does, `[refine]` keys and defaults, that it uses the signed-in Claude Code subscription. `deploy/README.md`: launchd `PATH` does not include `~/.local/bin`, so set `claude_path` if `Resolve` misses it, plus the Task 1 auth result. `AGENTS.md`: status mentions refine. Check whether the main design 4.4 Activity bullet needs the `refine` field added and amend it if so.
- [ ] **Step 4: Run** `make ci`. Expect green. Quote the result.
- [ ] **Step 5: Commit** `docs: document refine and its configuration`.
