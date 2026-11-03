# fuda Paseo launch Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Start a Paseo agent on a fuda task from the web UI (MacBook and iPhone) in a new worktree of the project's repository, then move the task to in progress and record the agent ID as a comment.

**Architecture:** Projects already carry `repo_path` (added by refine, FUDA-9); the CLI gains a flag for it. A new `internal/paseo` package wraps the Paseo CLI behind a `Runner` interface (argv only, JSON parsing, no shell). The server adds four `/api/v1/paseo` and task endpoints that are enabled only when a server token is configured; the store records the start (comment plus status move) in one transaction after `paseo run` succeeded. The web UI adds a start dialog (bottom sheet on phones), a header button, `Shift+S`, and the Paseo status reason under the existing repository path field in project settings. `internal/paseo` mirrors `internal/refine` (runner interface, typed error, `Resolve` with fixed fallback locations, stub-script tests).

**Tech Stack:** Go 1.26, Huma v2, goose, modernc SQLite, cobra; React 19, TanStack Query, Radix Dialog, openapi-fetch, Vitest. Paseo CLI 0.13.0. No new dependency.

**Spec:** `docs/superpowers/specs/2026-10-25-fuda-paseo-launch-design.md` (all sections). It refines `docs/superpowers/specs/2026-10-24-fuda-design.md` sections 2 and 5 and `docs/superpowers/specs/2026-10-24-fuda-web-design.md` 4.6 and the task detail.

## Global Constraints

- Only `fuda server run` opens the database. The CLI and MCP get no start command (spec 2, non-goals).
- Rules live in `internal/store` inside `withTx`; handlers map `ErrNotFound` 404, `ErrConflict` 409, `ErrInvalid` 422 through `mapErr`. Run `make openapi` after any Huma input or output change; `make ci` runs `openapi-check`.
- Paseo is always called with an argv list through `exec.CommandContext`, never a shell. fuda never passes `--mode`.
- `paseo run` flags, exactly: `run --no-wait --json --cwd <repo_path> --new-workspace worktree --title=<display id> <task title> --label fuda_task=<display id> [--provider <p>] [--model <m>] [--thinking <t>] -- <prompt>`. Timeout 60 s. Other Paseo calls time out after 15 s.
- Config: table `[paseo]`, key `path`, env `FUDA_PASEO_PATH`. Resolve order: configured path (error if missing), `PATH`, `/Applications/Paseo.app/Contents/Resources/bin/paseo`.
- Paseo endpoints (`providers`, `paseo-start`, `open`) return 403 with detail `Starting agents requires a server token` when `Options.Token` is empty, and 503 with the resolve error as detail when no binary was resolved. `GET /api/v1/paseo/status` is never gated and returns `{"available": bool, "reason": string}` like `GET /api/v1/refine/status`; `reason` is the 403 or 503 detail, `""` when available.
- Paseo failures (non-zero exit or a JSON `error` object) map to 502 with Paseo's message for `paseo-start` and `open`, and to 503 for `providers`.
- Comment text, exactly: ``Started in Paseo: agent `<agent id>` (<provider> / <model> / <thinking>), new worktree of `<repo_path>`.`` with `default` for each unset value.
- The task is moved only from `backlog` or `todo` to the project's first `in_progress` status by rank. Starting is refused (422) for `done` and `canceled`.
- UI copy: button `Start in Paseo`, title `Start <ID> in Paseo`, toasts `Set the repository path in project settings`, `Finished tasks cannot be started`, `You are offline`, or the status `reason` verbatim. The header order is `Start in Paseo`, `Refine`, `Copy ID`, `Copy launch text`.
- English identifiers, comments, UI copy and commits (Conventional Commits, scopes `store`, `server`, `paseo`, `config`, `cli`, `web`, `docs`). Files end with a newline.

## Review Focus

1. Paseo succeeds but the store write fails: the response must be 500 with `agent_id` in the body, and the dialog must say the agent started instead of offering Start again (Task 4 `TestPaseoStartStoreFailureKeepsAgentID`, Task 6 `startedButNotRecordedShowsAgent`).
2. Two concurrent starts of one task: exactly one `Run` call, the other request gets 409 (Task 4 `TestPaseoStartConcurrentIs409`).
3. A prompt or title that starts with `-` or contains shell metacharacters reaches Paseo verbatim as one argument (Task 2 `TestRunPassesArgsVerbatim`).
4. A `repo_path` whose directory was removed after it was saved (the store checks only at save time): 422 at start time with no `EnsureProject` or `Run` call (Task 4 `TestPaseoStartMissingRepoDirIs422`).
5. The server has no token: the status endpoint says so, the button is hidden and `Shift+S` toasts the reason, and the start endpoint refuses even when called directly (Task 4 `TestPaseoEndpointsRequireToken`, Task 7 `shiftSWithoutTokenToastsReason`).

---

### Task 1: CLI flag for the repository path

**Files:**
- Modify: `internal/cli/project.go` (`update`, `show`)
- Test: `internal/cli/cli_test.go`

**Interfaces:**
- Consumes: existing `model.UpdateProjectInput.RepoPath *string` (`""` clears) and `model.Project.RepoPath *string` from refine.
- Produces: `fuda project update <PREFIX> --repo-path PATH`; `fuda project show` prints a `repo:` line when set.

- [ ] **Step 1: Write failing tests.** `TestProjectUpdateRepoPathFlag`: `project update MOD --repo-path <t.TempDir()>` then `project show MOD` prints that path; `--repo-path ""` clears it (no `repo:` line); `--repo-path relative` fails with the server's 422 message.
- [ ] **Step 2: Run** `go test -race ./internal/cli -run RepoPath`. Expected: FAIL (unknown flag).
- [ ] **Step 3: Implement** by setting `in.RepoPath` when the flag changed, like `--description`.
- [ ] **Step 4: Run** Step 2 again. Expected: PASS.
- [ ] **Step 5: Commit** `feat(cli): set a project's repository path`.

### Task 2: `internal/paseo` CLI wrapper

**Files:**
- Create: `internal/paseo/paseo.go`, `internal/paseo/paseo_test.go` (stub scripts are written into `t.TempDir()` by the tests)

**Interfaces:**
- Produces:

```go
type Model struct {
	ID              string   `json:"id"`
	Label           string   `json:"label"`
	Thinking        []string `json:"thinking"`
	DefaultThinking string   `json:"default_thinking"`
}
type Provider struct {
	ID          string  `json:"id"`
	Label       string  `json:"label"`
	DefaultMode string  `json:"default_mode"`
	Models      []Model `json:"models"`
}
type RunInput struct {
	Cwd, Title, Prompt          string
	Labels                      map[string]string
	Provider, Model, Thinking   string // empty means Paseo's default
}
type Runner interface {
	Providers(ctx context.Context) ([]Provider, error)
	EnsureProject(ctx context.Context, path string) error
	Run(ctx context.Context, in RunInput) (agentID string, err error)
	Open(ctx context.Context, agentID string) error
}
// Error is a failure reported by Paseo (non-zero exit or a JSON error object).
type Error struct{ Message string }
func (e *Error) Error() string
func NewCLI(bin string) *CLI // *CLI implements Runner
// Resolve mirrors refine.Resolve: configured (error if not a file), then
// lookPath("paseo"), then AppPath. The error text is the status reason.
func Resolve(configured string, lookPath func(string) (string, error)) (string, error)
const AppPath = "/Applications/Paseo.app/Contents/Resources/bin/paseo"
```

- [ ] **Step 1: Write failing tests.** Each test writes a `#!/bin/sh` stub into `t.TempDir()` that appends its argv (one per line, NUL-free) to a file and prints canned JSON. `TestProvidersKeepsAvailableAndMapsModels`: `provider ls --json` returns the Paseo 0.13.0 shape (`provider`, `label`, `status`, `defaultMode`) with one `available` and one `unavailable`; `provider models claude --json` returns `id`, `model`, `thinkingOptionIds`, `defaultThinkingOptionId`; result is one provider `claude` with label, default mode, and models mapped (`model` → `Label`, missing thinking → empty slice, not nil). `TestRunPassesArgsVerbatim`: prompt `-rf; $(echo x)` and title starting with `-` arrive as single argv entries, `--title=` form, `--` precedes the prompt, empty provider/model/thinking produce no flag, labels as `--label k=v` sorted by key. `TestRunReturnsAgentID`: stub prints `{"id":"abc"}`, result `abc`. `TestRunJSONErrorIsError`: stub prints `{"error":{"code":"X","message":"daemon down"}}` and exits 1; `errors.As(err, &*paseo.Error)` with `Message == "daemon down"`. `TestEnsureProjectCreatesOnlyWhenMissing`: `project ls --json` listing `path` `/a` → no `create` call for `/a`, one `project create /b` for `/b`. `TestOpenCallsAgentOpen`: argv `agent open abc`. `TestResolve` (table, like `internal/refine/resolve_test.go`): configured file wins; configured missing is an error naming it; empty configured uses `lookPath`; `lookPath` failing and no app file is an error that starts with `Paseo CLI not found`.
- [ ] **Step 2: Run** `go test -race ./internal/paseo`. Expected: FAIL (package missing).
- [ ] **Step 3: Implement** with `exec.CommandContext`, stdout and stderr captured separately, JSON decoded from stdout. Timeouts: `Run` 60 s, others 15 s (applied inside the methods with `context.WithTimeout`). Follow `internal/refine/claude.go` for process handling (`exec.CommandContext`, capped stderr, `ErrNotFound` mapping). Before writing the `Run` parser, check the real output shape: ask the operator to run `paseo run --no-wait --json --cwd $(mktemp -d) -- "say hi"` once, or confirm the agent object has `id` as `paseo ls --json` does (checked: it does). Keep the parser to `id` only.
- [ ] **Step 4: Run** Step 2 again. Expected: PASS.
- [ ] **Step 5: Commit** `feat(paseo): wrap the Paseo CLI`.

### Task 3: Store records a start

**Files:**
- Modify: `internal/store/comment.go` (extract `insertComment`), `internal/store/task.go` (extract `updateTaskTx`)
- Create: `internal/store/paseo.go`, `internal/store/paseo_test.go`

**Interfaces:**
- Produces: `func (s *Store) RecordAgentStart(ctx context.Context, actor string, id model.DisplayID, comment string) (*model.TaskDetail, error)`; `func (s *Store) StartableTask(ctx context.Context, id model.DisplayID) (*model.TaskDetail, *model.Project, error)` returning `ErrInvalid` (`finished tasks cannot be started`) for `done` and `canceled`, `ErrInvalid` (`project %s has no repository path`) when `RepoPath` is nil or `""`.
- Consumes: existing `Project.RepoPath *string`.

- [ ] **Step 1: Write failing tests.** `TestRecordAgentStartMovesBacklogAndTodo` (table: Backlog, Todo): status becomes `In Progress`, comment body equal to the input, both activity rows carry the actor. `TestRecordAgentStartKeepsInProgress`: a task already in a second `in_progress` status (create `Review`, category `in_progress`, ranked after `In Progress`) keeps `Review`; comment added. `TestRecordAgentStartPicksFirstInProgressByRank`: move `Review` above `In Progress`; a todo task goes to `Review`. `TestRecordAgentStartWithoutInProgressStatus`: delete `In Progress` (replace with Todo); comment added, status unchanged. `TestStartableTask` (table): done and canceled are `ErrInvalid`, nil `RepoPath` is `ErrInvalid`, otherwise returns the task and project.
- [ ] **Step 2: Run** `go test -race ./internal/store -run 'AgentStart|StartableTask'`. Expected: FAIL.
- [ ] **Step 3: Implement.** Extract the transaction bodies of `AddComment` and `UpdateTask` into `insertComment(tx, actor, t, body)` and `updateTaskTx(tx, actor, id, in)` without changing their behavior (existing tests stay green), then compose them inside one `withTx` in `RecordAgentStart`. The first `in_progress` status is the lowest `rank` in `statuses` for the project with that category.
- [ ] **Step 4: Run** `go test -race ./internal/store`. Expected: PASS (all store tests).
- [ ] **Step 5: Commit** `feat(store): record an agent start on a task`.

### Task 4: Server endpoints, config and wiring

**Files:**
- Create: `internal/server/api_paseo.go`, `internal/server/api_paseo_test.go`
- Modify: `internal/server/server.go` (`Options.Paseo paseo.Runner`, `Options.PaseoReason string` for the resolve error, `server` fields, `registerAPI`), `internal/config/config.go` (`Paseo Paseo` `toml:"paseo"` with `Path string` `toml:"path"`, env `FUDA_PASEO_PATH`), `internal/config/config_test.go`, `internal/cli/server.go` (`newPaseoRunner` next to `newRefineManager`: `paseo.Resolve(cfg.Paseo.Path, exec.LookPath)`, one `slog.Warn("paseo is unavailable", "reason", ...)` when it fails, pass `Options.Paseo` and `Options.PaseoReason`), `deploy/README.md`, `web/openapi.json`, `web/src/api/schema.d.ts`

**Interfaces:**
- Consumes: Task 2 `Runner`, `Error`, `Resolve`, `NewCLI`; Task 3 `StartableTask`, `RecordAgentStart`.
- Produces (HTTP, operation IDs in brackets):
  - `GET /api/v1/paseo/status` [`get-paseo-status`] → `{"available": bool, "reason": string}`
  - `GET /api/v1/paseo/providers` [`paseo-providers`] → `[]paseo.Provider`
  - `POST /api/v1/tasks/{id}/paseo-start` [`paseo-start`], body `{"prompt": string, "provider"?: string, "model"?: string, "thinking"?: string}` → `{"agent_id": string, "task": TaskDetail}`; on a store failure after the run, 500 with problem `detail` `agent started, but the task was not updated` and extension field `agent_id`
  - `POST /api/v1/paseo/agents/{agent_id}/open` [`paseo-open-agent`] → 204

- [ ] **Step 1: Write failing tests** with a fake `Runner` in the test file (records calls, configurable results, an optional `chan struct{}` to block `Run`). `TestPaseoStatus` (table): no token → unavailable, reason `Starting agents requires a server token`; token but nil runner with `PaseoReason` `Paseo CLI not found: x` → unavailable with that reason; both → available, reason `""`. `TestPaseoEndpointsRequireToken`: without a token, providers, start and open are 403 and the fake saw no call. `TestPaseoProvidersCached`: two GETs, one `Providers` call; a failing first call is not cached and is 503. `TestPaseoStartRecordsAndMoves`: a todo task in a project whose `repo_path` is `t.TempDir()`: response has `agent_id`, task status `In Progress`, the comment equals the Global Constraints text with `default` for unset fields, `EnsureProject` was called with the path before `Run`, `RunInput` has `Title` `<ID> <title>` and label `fuda_task=<ID>`. `TestPaseoStartMissingRepoDirIs422`: path that does not exist → 422, no `Run`. `TestPaseoStartFinishedIs422`. `TestPaseoStartBlankPromptIs422`. `TestPaseoStartPaseoErrorIs502`: `Run` returns `&paseo.Error{Message:"daemon down"}` → 502 with that detail, task unchanged, no comment. `TestPaseoStartStoreFailureKeepsAgentID`: make the store write fail (close the store after `Run` via the fake's hook) → 500 whose body includes `agent_id`. `TestPaseoStartConcurrentIs409`: first request blocked inside `Run`, second request for the same task → 409, one `Run` call; a request for another task is not blocked. `TestPaseoOpen`: 204 and `Open("abc")`. `TestConfigPaseoPath` (config): `[paseo] path` from the file, `FUDA_PASEO_PATH` overrides it.
- [ ] **Step 2: Run** `go test -race ./internal/server ./internal/config -run 'Paseo'`. Expected: FAIL.
- [ ] **Step 3: Implement.** The per-task lock is a `sync.Mutex`-guarded `map[string]struct{}` on `server`, released with `defer`. Directory check with `os.Stat(...).IsDir()` in the handler (filesystem, not a business rule). Provider cache: 10 minutes, `sync.Mutex`, success only. The 500-with-`agent_id` response is a custom `huma.StatusError` type whose JSON includes `agent_id`. `deploy/README.md`: a "Starting agents from fuda" section: the token is required, put it in `~/.config/fuda/config.toml` (mode 600, a real file kept out of dotfiles), the Paseo app binary is found without config and `[paseo] path` overrides it, restart with `make restart`.
- [ ] **Step 4: Regenerate** with `make openapi`, run `go test -race ./...`. Expected: PASS.
- [ ] **Step 5: Commit** `feat(server): start Paseo agents on tasks`.

### Task 5: Web data layer and preferences

**Files:**
- Modify: `web/src/api/types.ts`, `web/src/api/queries.ts`, `web/src/api/mutations.tasks.ts`, `web/src/lib/preferences.ts`
- Test: `web/src/api/queries.test.ts`, `web/src/api/mutations.test.tsx`, `web/src/lib/preferences.test.ts`

**Interfaces:**
- Consumes: Task 4 operations through `schema.d.ts`.
- Produces: `PaseoStatus = { available: boolean; reason: string }`; `usePaseoStatus(): UseQueryResult<PaseoStatus>` (modeled on `useRefineStatus`) (key `queryKeys.paseoStatus`, `staleTime` 60 s); `usePaseoProviders(enabled: boolean): UseQueryResult<PaseoProvider[]>` (key `queryKeys.paseoProviders`); `useStartPaseo(id: string)` mutation taking `PaseoStartInput` and resolving to `{ agent_id: string; task: TaskDetail }`, invalidating the task, its list and its comments on success **and** when the error carries `agent_id`; `useOpenPaseoAgent()` mutation taking `agentId: string`. `ApiError` gains `agentId?: string` read from the problem body. Preferences gain `paseoProvider: string | null`, `paseoModel: string | null`, `paseoThinking: string | null` (defaults `null`, parsed field by field like the rest).

- [ ] **Step 1: Write failing tests.** `preferences.test.ts` `paseoChoicesRoundTripAndBadValuesFallBack`. `queries.test.ts` `paseoStatusParses`. `mutations.test.tsx` `startPaseoInvalidatesTask`, `startPaseoErrorKeepsAgentId` (500 body with `agent_id` → `ApiError.agentId === "abc"` and the task query was invalidated).
- [ ] **Step 2: Run** `pnpm --dir web exec vitest run src/lib/preferences.test.ts src/api`. Expected: FAIL.
- [ ] **Step 3: Implement** following `useReportedMutation` and the existing query option style.
- [ ] **Step 4: Run** Step 2 again. Expected: PASS.
- [ ] **Step 5: Commit** `feat(web): add Paseo queries and start mutation`.

### Task 6: Start dialog

**Files:**
- Create: `web/src/features/paseo/StartPaseoDialog.tsx`, `web/src/features/paseo/StartPaseoDialog.module.css`, `web/src/features/paseo/StartPaseoDialog.test.tsx`, `web/src/features/paseo/choices.ts`, `web/src/features/paseo/choices.test.ts`

**Interfaces:**
- Consumes: Task 5 hooks and preferences; `renderLaunchTextFromPreferences`, `taskUrl` from `web/src/lib/launchText.ts`; `useViewport()`.
- Produces: `<StartPaseoDialog task={TaskDetail & { prefix: string }} repoPath={string} onClose={() => void} />`; `pickChoices(providers: PaseoProvider[], saved: { provider: string | null; model: string | null; thinking: string | null }): { provider: string; model: string; thinking: string }` (saved values when still offered, else first provider, its first model, that model's default thinking, `""` when the model has none).

- [ ] **Step 1: Write failing tests.** `choices.test.ts`: `keepsSavedWhenOffered`, `fallsBackWhenSavedMissing`, `emptyThinkingWhenModelHasNone`. `StartPaseoDialog.test.tsx`: `prefillsPromptFromTemplate` (template `{id} をやって` → `MOD-1 をやって`), `changingProviderResetsModelAndThinking`, `hidesThinkingWhenModelHasNone`, `cmdEnterStartsWithEditedPrompt` (request body has the edited prompt and the selected ids, preferences saved), `successShowsAgentAndOpenButton`, `phoneHidesOpenButton` (viewport `phone`, sheet layout, no `Open in Paseo Desktop`), `failureKeepsDialogAndShowsDetail` (502 detail shown, Start enabled again), `startedButNotRecordedShowsAgent` (500 with `agent_id` → text `Agent abc started, but the task was not updated`, no Start button), `networkErrorAsksToCheckPaseo` (fetch rejects → text `The agent may have started. Check Paseo before trying again.`), `providersErrorShowsReason` (providers 503 → detail shown, Start disabled).
- [ ] **Step 2: Run** `pnpm --dir web exec vitest run src/features/paseo`. Expected: FAIL.
- [ ] **Step 3: Implement** with Radix Dialog, modeled on `TokenPrompt` (desktop) and `NewTaskSheet` (phone). `Esc` closes. While pending, fields and Start are disabled and Start shows a spinner.
- [ ] **Step 4: Run** Step 2 again. Expected: PASS.
- [ ] **Step 5: Commit** `feat(web): add the Paseo start dialog`.

### Task 7: Entry points, settings field, docs

**Files:**
- Modify: `web/src/features/task-detail/TaskHeader.tsx`, `web/src/features/task-detail/TaskDetail.tsx` (`shift+s` binding), `web/src/features/tasks/TaskListPage.tsx` (`shift+s` for the selected row when no detail is open, next to the existing `y`), `web/src/components/ShortcutOverlay.tsx`, `web/src/features/settings/ProjectSection.tsx`, `docs/superpowers/specs/2026-10-24-fuda-design.md`, `docs/superpowers/specs/2026-10-24-fuda-web-design.md`, `README.md` (key table), `AGENTS.md` (status paragraph)
- Create: `web/src/features/paseo/startability.ts`, `web/src/features/paseo/startability.test.ts`
- Test: `web/src/features/task-detail/TaskDetail.test.tsx`, `web/src/features/tasks/TaskList.keyboard.test.tsx`, `web/src/features/settings/SettingsScreen.test.tsx`

**Interfaces:**
- Consumes: Task 5 `usePaseoStatus`, Task 6 `StartPaseoDialog`, existing `Project.repo_path`.
- Produces: `startBlockReason(status: PaseoStatus | undefined, project: Project, task: { status_category: StatusCategory }, online: boolean): string | null` returning, in this order, `You are offline`, `status.reason` when `status.available` is false, `Set the repository path in project settings` when `project.repo_path` is null or empty, `Finished tasks cannot be started`; `null` when the task can be started (also while `status` is still loading, like `RefineButton`).

- [ ] **Step 1: Write failing tests.** `startability.test.ts` table over each reason in priority order: offline, unavailable status, repo path, finished, loading status. `TaskDetail.test.tsx`: `startButtonOpensDialog`, `startButtonHiddenWithoutRepoPath`, `startButtonHiddenForDoneTask`, `shiftSOpensDialog`. `TaskList.keyboard.test.tsx`: `shiftSOpensDialogForSelectedRow`, `shiftSWithoutTokenToastsReason`. `SettingsScreen.test.tsx`: `repoPathShowsPaseoReason` (status unavailable with reason `Starting agents requires a server token` → that text under the "Local repository path" field; nothing when available).
- [ ] **Step 2: Run** `pnpm --dir web exec vitest run src/features`. Expected: FAIL.
- [ ] **Step 3: Implement.** The button goes before `RefineButton`. `ProjectSection` already has the "Local repository path" field; add only the reason line under it. Docs: remove "Automatic launching of agent sessions from the tracker." from the main design non-goals; point section 5 item 4 "agent launching" and web design 4.6 to the Paseo launch design; add `Shift+S` to the README key table; no `AGENTS.md` status paragraph (Status no longer lists features).
- [ ] **Step 4: Run** `make ci` and `make web-size`. Expected: both pass; quote the result.
- [ ] **Step 5: Commit** `feat(web): start Paseo agents from the task detail and list`.
