# Refine Model Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Let the owner pick the Claude model refine runs on, server-wide, from `config.toml`, `FUDA_REFINE_MODEL`, or the web UI (checked by a real `claude` call before it is stored).

**Architecture:** The model value format lives in `internal/model`. `config.Load` reads `[refine] model`. The store keeps the web UI value in a new `settings` table. The refine manager resolves the effective model (stored, else config) at each run and passes it to the runner, which appends `--model`. A probe on the runner backs `PATCH /api/v1/settings`. Preferences gains a "Server" section.

**Tech Stack:** Go 1.26, modernc.org/sqlite + goose, Huma v2, React 19 + TanStack Query + openapi-fetch, Vitest + MSW.

**Spec:** `docs/superpowers/specs/2026-10-27-fuda-refine-model-design.md`

## Global Constraints

- Model value: trimmed, 1 to 100 characters from `[A-Za-z0-9._:\[\]-]`, must not start with `-`.
- With no model set anywhere, the refine argv is exactly the current pinned list (no `--model`).
- Precedence: stored setting, then `FUDA_REFINE_MODEL`, then `[refine] model`, then none.
- Run failure reason (exact): `Claude cannot use model "<value>". Change Refine model in Preferences, or refine.model in config.toml.`
- Probe failure reason (exact): `Claude cannot use model "<value>". Check the name, or try an alias such as sonnet or opus.`
- Unknown-model detection: `is_error` true and `result` contains `issue with the selected model`. Kind stays `api_error`.
- Probe: prompt `Reply with OK.`, timeout 60s, temp working dir, refine confinement flags, `--tools ""`, outside the `max_concurrent` limit (designer's call, spec 4.5 left it open).
- Settings are not exported or imported. No activity entry. No CLI command, no MCP tool.
- Never write fuda task IDs into the repository. Commits: Conventional Commits, English, files end with a newline.

## Review Focus

1. A value with surrounding spaces (`" opus "`) from the UI or config: stored and passed as `opus`. Test in Task 1 (normalize) and Task 2 (store).
2. A value starting with `-` (`--dangerously-skip-permissions`): refused by config load, store and PATCH, never reaches argv. Tests in Tasks 1, 2, 5.
3. Changing the stored model while a run is queued: the queued run picks up the value current when its process starts, a running one keeps its own. Test in Task 4 (`TestManagerModelResolvedPerRun`).
4. Saving a model while refine is unavailable: 503 with the reason, nothing stored. Clearing still works. Test in Task 5.
5. A probe that fails for auth or usage limit (not the model): 422 with the existing refine reason, nothing stored. Test in Task 3 (`TestCheckModelClassifies`) and Task 4.

---

### Task 1: Model value format and the `refine.model` config key

**Files:**
- Create: `internal/model/refinemodel.go`, `internal/model/refinemodel_test.go`
- Modify: `internal/config/config.go`, `internal/config/config_test.go`, `README.md` (the `[refine]` table)

**Interfaces:**
- Produces: `func NormalizeRefineModel(s string) (string, error)` in package `model`. Returns the trimmed value. `""` (after trim) returns `("", nil)`. An invalid value returns an error whose message is `invalid model "<trimmed>": use letters, digits and . _ : [ ] -, at most 100 characters, not starting with -`.
- Produces: `config.Refine.Model string` (`toml:"model"`), env `FUDA_REFINE_MODEL`.

- [ ] **Step 1: Write the failing tests**

`TestNormalizeRefineModel` (table): `"opus"→"opus"`, `" sonnet "→"sonnet"`, `"claude-sonnet-5-5"→same`, `"sonnet[1m]"→same`, `""→""`, `"  "→""`; errors for `"-x"`, `"--dangerously-skip-permissions"`, `"opus 5"`, `"a/b"`, a 101-character string. A 100-character string passes.

In `config_test.go`: `TestLoadRefineModel` asserts the default is `""`, a file `[refine]\nmodel = "sonnet"` gives `"sonnet"`, and `FUDA_REFINE_MODEL=opus` overrides the file. `TestLoadRefineModelInvalidIsError` asserts `model = "-x"` in the file fails and the message contains `refine.model` and `FUDA_REFINE_MODEL`.

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./internal/model/ ./internal/config/ -run 'RefineModel' -v`
Expected: FAIL (undefined `NormalizeRefineModel`, unknown key `refine.model`).

- [ ] **Step 3: Implement**

Add the function and the field. Add `"FUDA_REFINE_MODEL": &c.Refine.Model` to the env map. After the env pass, normalize `c.Refine.Model` and fail with `refine model (config key refine.model or FUDA_REFINE_MODEL): <err>`, next to the existing timeout and max_concurrent checks. Add a README row: `model` | `FUDA_REFINE_MODEL` | none (Claude Code default) | alias such as `sonnet` or a model ID. The value set in Preferences wins.

- [ ] **Step 4: Run to verify they pass**

Run: `go test ./internal/model/ ./internal/config/ -v`
Expected: PASS

- [ ] **Step 5: Commit**

`feat(config): read the refine model from config and environment`

---

### Task 2: Store the refine model setting

**Files:**
- Create: `internal/store/migrations/00003_settings.sql`, `internal/store/settings.go`, `internal/store/settings_test.go`

**Interfaces:**
- Consumes: `model.NormalizeRefineModel` (Task 1).
- Produces:
  - `func (s *Store) RefineModel(ctx context.Context) (string, error)`: stored value or `""`.
  - `func (s *Store) SetRefineModel(ctx context.Context, actor, value string) error`: normalizes; `""` deletes the row; invalid wraps `ErrInvalid` with the normalize message; otherwise upserts key `refine_model` with `updated_by = actor`, `updated_at` = now (same timestamp format as other tables).

- [ ] **Step 1: Write the failing tests**

`TestRefineModelUnsetIsEmpty`, `TestSetRefineModelRoundTrip` (set `" opus "`, read `"opus"`, set `"sonnet"`, read `"sonnet"`, and the row's `updated_by` is the actor via `s.DB()`), `TestSetRefineModelEmptyDeletes` (row count 0 afterwards), `TestSetRefineModelInvalid` (`"-x"` gives `errors.Is(err, ErrInvalid)`, previous value kept), `TestExportOmitsSettings` (after a set, `Export` JSON has no `refine_model`).

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./internal/store/ -run 'RefineModel|ExportOmitsSettings' -v`
Expected: FAIL (undefined methods).

- [ ] **Step 3: Implement**

Migration creates the `settings` table exactly as in spec 4.3 (with `-- +goose Down` dropping it). Writes go through `withTx`, reads through `readTx`.

- [ ] **Step 4: Run to verify they pass**

Run: `go test ./internal/store/ -v`
Expected: PASS

- [ ] **Step 5: Commit**

`feat(store): keep the refine model as a server setting`

---

### Task 3: Runner passes `--model`, recognizes an unknown model, and probes

**Files:**
- Modify: `internal/model/refine.go` (`RefineContext.Model string`, `json:"model"`), `internal/refine/claude.go`, `internal/refine/runner.go`, `internal/refine/claude_test.go`, `internal/refine/manager_test.go` (`fakeRunner` gains `CheckModel`), `internal/server/api_refine_test.go` (`gateRunner` gains `CheckModel`)
- Create: `internal/refine/testdata/unknown-model.json`, `internal/refine/testdata/stub-probe.sh`

**Interfaces:**
- Produces:
  - `Input.Model` (via `RefineContext.Model`): `""` means no `--model`.
  - `Runner` interface gains `CheckModel(ctx context.Context, model string) error`; the error is always an `*Error`.
  - `func (r ClaudeRunner) argv(model string) []string`: the pinned list, plus `"--model", model` at the end when `model != ""`.
  - `func (r ClaudeRunner) probeArgv(model string) []string`: `-p --output-format json --restricted --safe-mode --tools "" --strict-mcp-config --mcp-config {"mcpServers":{}} --permission-mode dontAsk --permission-prompts none --no-session-persistence --disable-slash-commands --model <model>`.
  - `classify` gains a `model string` parameter and returns the run failure reason from Global Constraints for an unknown model, checked after the auth case and before the limit case.

- [ ] **Step 1: Record the fixture**

Run outside the sandbox from `$TMPDIR`: `echo 'Reply with OK.' | ~/.local/bin/claude -p --model no-such-model-xyz --output-format json --no-session-persistence --safe-mode > internal/refine/testdata/unknown-model.json` (exit 1 is expected). Check it holds `"is_error":true` and `issue with the selected model`. If the owner's binary is unavailable to the implementer, stop and ask the operator to record it.

- [ ] **Step 2: Write the failing tests**

- `TestArgvPinned` calls `argv("")` and keeps today's list unchanged. New `TestArgvWithModel`: `argv("opus")` equals the pinned list plus `"--model", "opus"`.
- `TestProbeArgv`: the exact list above for `"sonnet"`, and it contains no `Read`.
- `TestClassify` gains a case: `unknown-model.json`, exit 1, model `no-such-model-xyz` gives kind `api_error` and the exact run reason.
- `TestCheckModelOK`: a stub `stub-probe.sh` that writes its args to `$STUB_DIR/args.txt`, stdin to `$STUB_DIR/stdin.txt`, and prints `{"is_error":false,"result":"OK"}`. Assert nil error, args end with `--model sonnet`, stdin is `Reply with OK.`.
- `TestCheckModelClassifies` (table, stub prints a fixture and exits 1): `unknown-model.json` gives `api_error` with the exact probe reason; `not-logged-in.json` gives `auth`; `usage-limit.json` gives `usage_limit`.
- `TestClaudeRunnerWithStub` passes `Model: "opus"` in the input and asserts the stub saw `--model opus` (extend `stub-ok.sh` to write `"$@"` to `$STUB_DIR/args.txt`).

- [ ] **Step 3: Run to verify they fail**

Run: `go test ./internal/refine/ -run 'Argv|Classify|CheckModel|WithStub' -v`
Expected: FAIL (wrong argv arity, undefined `CheckModel`).

- [ ] **Step 4: Implement**

Pull the process start, wait, timeout and kill logic out of `Run` into one helper both `Run` and `CheckModel` use, so the probe gets the same process-group kill. `CheckModel` uses `os.MkdirTemp("", "fuda-probe-")` (removed afterwards) and a 60s timeout constant. When the output is an unknown-model result, it returns the probe reason. Otherwise it returns what `classify` returns. `Run` passes `in.Model`. Update the two fakes so the packages compile (`fakeRunner.CheckModel` returns a configurable `error` field, `nil` by default).

- [ ] **Step 5: Run to verify they pass**

Run: `go test -race ./internal/refine/ ./internal/server/`
Expected: PASS

- [ ] **Step 6: Commit**

`feat(refine): pass the chosen model to claude and probe a model`

---

### Task 4: Manager resolves the model per run and saves the setting

**Files:**
- Modify: `internal/model/refine.go`, `internal/refine/manager.go`, `internal/refine/manager_test.go`, `internal/cli/server.go`

**Interfaces:**
- Consumes: `Store.RefineModel`, `Store.SetRefineModel` (Task 2), `Runner.CheckModel`, `Input.Model` (Task 3), `config.Refine.Model` (Task 1).
- Produces:
  - `refine.Config.Model string` (the config/env value). `newRefineManager` passes `rc.Model`.
  - `model.Settings{RefineModel *string json:"refine_model"; RefineModelDefault *string json:"refine_model_default"}`. Nil means unset.
  - `model.UpdateSettingsInput{RefineModel string json:"refine_model" required:"true"}`.
  - `model.RefineStatus.Model *string json:"model"`: the effective model, nil when none.
  - `func (m *Manager) Settings(ctx context.Context) (*model.Settings, error)`
  - `func (m *Manager) UpdateSettings(ctx context.Context, actor string, in model.UpdateSettingsInput) (*model.Settings, error)`: normalize (invalid wraps `store.ErrInvalid`). Empty: delete, no probe. Non-empty: when unavailable return `m.unavailableError()`. Otherwise `runner.CheckModel`, and a failure returns `fmt.Errorf("%w: %s", store.ErrInvalid, e.Reason)` with nothing stored. On success store the value. Return `Settings`.

- [ ] **Step 1: Write the failing tests**

- `TestManagerPassesStoredModel`: config model `sonnet`, stored `opus`. The runner's `in.Model` is `opus`. After `SetRefineModel(ctx, a, "")` the next run sees `sonnet`. With neither set, `""`.
- `TestManagerModelResolvedPerRun`: `MaxConcurrent: 1`. Start run A (blocked in the fake), start run B (queued), store `opus`, release A. B's `in.Model` is `opus` and A's is the value from before.
- `TestManagerUpdateSettingsProbes`: the fake records the `CheckModel` argument (`"opus"` after trimming `" opus "`). `Settings` then reports `RefineModel` `opus` and `RefineModelDefault` from config.
- `TestManagerUpdateSettingsProbeFails`: the fake returns `&Error{Kind: api_error, Reason: "R"}`. The error `errors.Is(store.ErrInvalid)` and its message contains `R`. The stored value is unchanged.
- `TestManagerUpdateSettingsInvalid`: `"-x"` gives `ErrInvalid` and `CheckModel` is not called.
- `TestManagerUpdateSettingsUnavailable`: empty `ClaudePath`. `"opus"` gives `ErrUnavailable`, and `""` succeeds.
- `TestManagerStatusReportsModel`: `Status().Model` follows stored over config, nil when neither.

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./internal/refine/ -run 'Model|Settings' -v`
Expected: FAIL (undefined fields and methods).

- [ ] **Step 3: Implement**

`run` reads the effective model right before `m.runner.Run`, next to the language default. A store read error fails the run like the other store errors there.

- [ ] **Step 4: Run to verify they pass**

Run: `go test -race ./internal/refine/ ./internal/cli/`
Expected: PASS

- [ ] **Step 5: Commit**

`feat(refine): resolve the refine model per run and save it with a probe`

---

### Task 5: Settings API and client

**Files:**
- Create: `internal/server/api_settings.go`, `internal/server/api_settings_test.go`
- Modify: `internal/server/server.go` (register), `internal/client/client.go`, `web/openapi.json` and `web/src/api/schema.d.ts` (generated by `make openapi`)

**Interfaces:**
- Consumes: `Manager.Settings`, `Manager.UpdateSettings` (Task 4).
- Produces:
  - `GET /api/v1/settings` (operation `get-settings`, tag `settings`) and `PATCH /api/v1/settings` (operation `update-settings`, `X-Fuda-Actor` header) returning `model.Settings`. Without a manager both answer 503 via `errRefineNotConfigured`. Errors go through `mapRefineErr`.
  - `func (c *Client) Settings(ctx) (*model.Settings, error)` and `func (c *Client) UpdateSettings(ctx, in model.UpdateSettingsInput) (*model.Settings, error)`.

- [ ] **Step 1: Write the failing tests**

Using the existing `newRefineServer` and `gateRunner` (give `gateRunner` a configurable `CheckModel` error): `TestSettingsRoundTrip` (PATCH `opus`, GET returns it, refine status `model` is `opus`), `TestUpdateSettingsProbeFailureIs422` (message contains the runner reason), `TestUpdateSettingsLeadingDashIs422`, `TestUpdateSettingsUnavailableIs503` (clearing with `""` still answers 200), and the existing `TestRefineEndpointsWithoutManagerAre503` gains both settings routes.

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./internal/server/ -run 'Settings' -v`
Expected: FAIL (404 / undefined client methods).

- [ ] **Step 3: Implement, then regenerate the schema**

Run: `make openapi`

- [ ] **Step 4: Run to verify they pass**

Run: `go test -race ./internal/server/ ./internal/client/ && make openapi-check`
Expected: PASS, and `openapi-check` reports no diff after the generated files are staged.

- [ ] **Step 5: Commit**

`feat(server): read and save server settings over the API`

---

### Task 6: "Server" section in Preferences

**Files:**
- Create: `web/src/features/preferences/ServerSection.tsx`, `web/src/features/preferences/ServerSection.test.tsx`
- Modify: `web/src/features/preferences/PreferencesScreen.tsx` (render `<ServerSection />` last), `PreferencesScreen.module.css` if needed, `web/src/api/queries.ts` (`queryKeys.settings`, `useSettings()`), `web/src/api/mutations.ts` (`useUpdateSettings()`), `web/src/test/handlers.ts` (default GET/PATCH settings handlers, `model: null` in the refine status)

**Interfaces:**
- Consumes: `get-settings`, `update-settings`, `RefineStatus.model` (Task 5).
- Produces: `useSettings()`, `useUpdateSettings()`. The mutation shows no toast (the section shows the error itself) and on success invalidates `queryKeys.settings` and `queryKeys.refineStatus`.

Exact copy:
- Heading `Server`. Hint under it: `Stored on the server and shared by every device.`
- Label `Refine model`. Placeholder `<refine_model_default> (default)`, or `Claude Code default` when that is null.
- Field hint: `An alias such as sonnet or opus, or a model ID such as claude-sonnet-5-5.`
- Button `Save`, busy label `Checking…` (disabled while busy).
- When `useRefineStatus().data.available` is false: input and button disabled, the status `reason` shown as the hint.

- [ ] **Step 1: Write the failing tests**

`ServerSection.test.tsx` with MSW:
- shows the stored value, and the placeholder `sonnet (default)` when the default is `sonnet`, or `Claude Code default` when it is null;
- typing `opus` and pressing Save sends `PATCH {"refine_model":"opus"}`, shows `Checking…` while the response is pending, then the field shows `opus`;
- a 422 response with detail `Claude cannot use model "x". Check the name, or try an alias such as sonnet or opus.` shows that text, keeps `x` in the input, and shows no toast;
- clearing the input and saving sends `{"refine_model":""}`;
- unavailable status disables the input and the button and shows the reason;
- Enter in the input submits like Save (the field is a `<form>`).

- [ ] **Step 2: Run to verify they fail**

Run: `pnpm --dir web test -- ServerSection`
Expected: FAIL (module not found).

- [ ] **Step 3: Implement**

The input keeps local draft state, initialized from the stored value whenever the query data changes and no save is pending.

- [ ] **Step 4: Run to verify they pass**

Run: `pnpm --dir web test && pnpm --dir web lint`
Expected: PASS

- [ ] **Step 5: Commit**

`feat(web): edit the refine model in Preferences`

---

### Task 7: Docs and full check

**Files:**
- Modify: `docs/superpowers/specs/2026-10-25-fuda-refine-design.md` (after the "global language lives in the config file" paragraph add: `The refine model is set in the web UI as well, see 2026-10-27-fuda-refine-model-design.md.`), `AGENTS.md` (status paragraph: one sentence naming this spec and plan)

- [ ] **Step 1: Edit the two docs**

- [ ] **Step 2: Run the full check**

Run: `make ci`
Expected: exit 0. Quote the tail of the output in the report.

- [ ] **Step 3: Check against the real binary**

Run `make preview` (outside the sandbox), open Preferences, save `sonnet` (succeeds in a few seconds), save `no-such-model-xyz` (the probe message appears), clear it, then refine a task and confirm the proposal arrives. Report the preview URL to the owner as a Markdown link and in a code block.

- [ ] **Step 4: Commit**

`docs: point the refine docs at the refine model design`
