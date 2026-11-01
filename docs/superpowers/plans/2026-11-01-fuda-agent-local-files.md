# Agent local files Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Copy a project's git-ignored local files (default `CLAUDE.local.md` and `.claude/settings.local.json`) from the main checkout into each new agent worktree.

**Architecture:** A per-project JSON list `agent_local_files` lives in the `projects` table. A new `Worktrees.CopyLocalFiles` method in `internal/agent` does the guarded copy. The manager calls it after `Create` (start) and after `Recreate` (resume of a removed worktree) and records skips as `host/warning` events.

**Tech Stack:** Go 1.26, SQLite (goose), Huma v2, cobra, React 19 + TypeScript.

**Spec:** `docs/superpowers/specs/2026-11-01-fuda-agent-local-files-design.md`

## Global Constraints

- Default list: `["CLAUDE.local.md", ".claude/settings.local.json"]`. Existing projects get it from the migration.
- Empty list means copy nothing. At most 50 patterns. Patterns are trimmed and de-duplicated.
- Invalid pattern (`ErrInvalid`, 422): empty, absolute, a `..` segment, containing `**`, rejected by `filepath.Match`.
- Only regular files are copied. Never overwrite an existing destination. Never copy a path git does not ignore (`git check-ignore -q`). Never follow a symlink or a path that resolves outside the repository root.
- A skip or error is a warning string, never a failed start or resume.
- Resume of a worktree that still exists copies nothing.
- Business rules live in `internal/store`. Test first. Commits are Conventional Commits in English, one per task, and never mention fuda task IDs. Files end with a newline.
- Migration number 00018 assumes `main` still ends at 00017. Renumber if it moved (see `internal/store/migrate_test.go` duplicate check).
- Run `make ci` before the final claim and quote the result.

## Review Focus

- A file git does not ignore is not copied and leaves no file in the worktree (Task 2).
- A tracked `CLAUDE.local.md` already in the worktree is left byte for byte (Task 2).
- A symlink as the match, and a symlinked directory that points outside the repository, are skipped (Task 2).
- Import of a snapshot without the key gets the default list, and `[]` survives export and import (Task 1).
- A session whose worktree is kept on resume gets no copy, and a recreated one does (Task 3).

---

### Task 1: Project field, migration, validation, export/import

**Files:**
- Create: `internal/store/migrations/00018_agent_local_files.sql`
- Modify: `internal/model/model.go`, `internal/model/input.go`, `internal/store/project.go`, `internal/store/data.go`
- Test: `internal/store/project_test.go`, `internal/store/data_test.go`, `internal/server/api_project_test.go`

**Interfaces:**
- Produces: `model.Project.AgentLocalFiles []string` (`json:"agent_local_files"`, never null), `model.DefaultAgentLocalFiles []string`, `model.CreateProjectInput.AgentLocalFiles *[]string`, `model.UpdateProjectInput.AgentLocalFiles *[]string` (nil keeps), `func model.NormalizeAgentLocalFiles(in []string) ([]string, error)` (trim, drop duplicates, validate, `error` wraps nothing special and the store maps it to `ErrInvalid`).

- [ ] **Step 1: Write failing tests.** In `project_test.go`: `TestProjectAgentLocalFilesDefault` (create without the field returns the two defaults), `TestProjectAgentLocalFilesReplaceAndClear` (update with `["a.md"]`, then with `[]` returns `[]` not nil, update without the field keeps it), `TestProjectAgentLocalFilesInvalid` (table: `""`, `"  "`, `"/etc/x"`, `"../x"`, `"a/../b"`, `"**/x"`, `"[a"`, 51 patterns, each `ErrInvalid`), `TestProjectAgentLocalFilesTrimsAndDedups` (`[" a "," a"]` becomes `["a"]`). In `data_test.go`: `TestExportImportKeepsAgentLocalFiles` (custom list and `[]` round trip) and `TestImportWithoutAgentLocalFilesGetsDefault` (JSON snapshot lacking the key, same style as the existing `refine_auto_apply` default test). In `api_project_test.go`: create and update through HTTP return the field.
- [ ] **Step 2: Run** `go test ./internal/store ./internal/server -run 'AgentLocalFiles'` and see them fail.
- [ ] **Step 3: Add the migration:** `ALTER TABLE projects ADD COLUMN agent_local_files TEXT NOT NULL DEFAULT '["CLAUDE.local.md",".claude/settings.local.json"]'`, with a Down that drops the column.
- [ ] **Step 4: Implement** `NormalizeAgentLocalFiles` in a new `internal/model/agentlocalfiles.go`, then thread the field through `projectCols`/scan (JSON decode, `[]` when empty), create and update in `internal/store/project.go` (validate before the transaction on create, after merging inside it on update), and the project row export/import in `internal/store/data.go`. Add `UnmarshalJSON` default in `ProjectSnapshot` (`model.go`) beside the `RefineAutoApply` one: set `AgentLocalFiles` to a copy of the defaults before decoding so a missing key keeps them.
- [ ] **Step 5: Run** `go test ./internal/model ./internal/store ./internal/server` and see them pass.
- [ ] **Step 6: Regenerate the API files** with `make openapi` and check `git status` shows only `web/openapi.json` and `web/src/api/schema.d.ts` changed besides the Go files.
- [ ] **Step 7: Commit** `feat(store): add agent_local_files project setting`.

### Task 2: Guarded copy into a worktree

**Files:**
- Create: `internal/agent/localfiles.go`
- Test: `internal/agent/localfiles_test.go` (reuse the temp repository helpers of `worktree_test.go`)

**Interfaces:**
- Produces: `func (w Worktrees) CopyLocalFiles(ctx context.Context, repo, wtPath string, patterns []string) []string` returning warning messages, each naming the relative path and the reason.

- [ ] **Step 1: Write failing tests** against real temp git repositories with `.gitignore` containing `CLAUDE.local.md` and `.claude/settings.local.json`: `TestCopyLocalFilesCopiesDefaults` (both files appear with equal content and permission bits, no warnings), `TestCopyLocalFilesMissingIsSilent`, `TestCopyLocalFilesEmptyListCopiesNothing`, `TestCopyLocalFilesGlobInSubdir` (`.claude/*.local.json`), `TestCopyLocalFilesSkipsTracked` (a tracked file with different content than the main checkout's modified copy stays as checked out, no warning), `TestCopyLocalFilesSkipsUnignored` (pattern `notes.txt` not in `.gitignore`: absent in the worktree, one warning containing "not ignored"), `TestCopyLocalFilesSkipsSymlink` (match is a symlink to a file inside the repo and one outside: both skipped with warnings), `TestCopyLocalFilesSkipsEscapingDirectory` (`link/secret.md` where `link` is a symlink to a directory outside the repo), `TestCopyLocalFilesIgnoresDirectoryMatch`.
- [ ] **Step 2: Run** `go test ./internal/agent -run CopyLocalFiles` and see them fail.
- [ ] **Step 3: Implement** `CopyLocalFiles` in `localfiles.go` following spec 3.3 in this order per match: Lstat (regular file only, symlink is a warning), `EvalSymlinks` containment check against the resolved repo root (use the existing `canonical` helper), skip silently when the destination exists, `w.git(ctx, wtPath, "check-ignore", "-q", "--", rel)` where exit status 1 means not ignored (the existing `git` wrapper returns an error for any non-zero exit, so treat an error whose text ends with no stderr as not ignored and anything else as a warning), then `MkdirAll` 0o755 and a copy with the source mode. Use `filepath.Glob` with the pattern joined to the repo root and `filepath.Rel` for the relative path.
- [ ] **Step 4: Run** `go test -race ./internal/agent` and see all pass.
- [ ] **Step 5: Commit** `feat(agent): copy git-ignored local files into worktrees`.

### Task 3: Manager wiring

**Files:**
- Modify: `internal/store/agent.go`, `internal/agent/manager.go`
- Test: `internal/store/agent_test.go`, `internal/agent/manager_test.go` (or the file where start and resume tests live)

**Interfaces:**
- Consumes: `Worktrees.CopyLocalFiles` (Task 2), `model.Project.AgentLocalFiles` (Task 1).
- Produces: `func (s *Store) AgentSessionLocalFiles(ctx context.Context, sessionID string) ([]string, error)` (project's list for the session's task; `ErrNotFound` for an unknown session).

- [ ] **Step 1: Write failing tests.** Store: `TestAgentSessionLocalFiles` (default, custom, unknown session). Manager: `TestStartCopiesLocalFiles` (repo with ignored `CLAUDE.local.md`: file exists in the session worktree), `TestStartRecordsWarningForSkippedFile` (a configured pattern matching an unignored file: session still starts, one `host/warning` event whose payload `message` names the file, stored before the host's first event), `TestResumeKeptWorktreeCopiesNothing` (delete the copied file in the worktree, resume, file still absent), `TestResumeRecreatedWorktreeCopies` (remove the worktree as finish does, resume, file present again).
- [ ] **Step 2: Run** the new tests and see them fail.
- [ ] **Step 3: Implement** `AgentSessionLocalFiles` beside `AgentSessionRepo` in `internal/store/agent.go`. In `Manager.Start` (`manager.go` near the `Worktrees.Create` call) copy using `p.AgentLocalFiles` right after `Create`, and after `CreateAgentSession` succeeds and before `Spawn`, append one `host/warning` event per warning with `AppendHostEvent` (payload `{"message": w}`), logging with `slog.Error` if appending fails. In the resume path (near `Worktrees.Recreate`), call `AgentSessionLocalFiles` and copy only when the worktree was recreated, then append the warnings next to the existing `host/worktree` event.
- [ ] **Step 4: Run** `go test -race ./internal/store ./internal/agent` and see them pass.
- [ ] **Step 5: Commit** `feat(agent): copy local files on start and recreate`.

### Task 4: CLI

**Files:**
- Modify: `internal/cli/project.go`
- Test: `internal/cli/project_test.go` (follow the existing update tests)

**Interfaces:**
- Consumes: `model.CreateProjectInput.AgentLocalFiles`, `model.UpdateProjectInput.AgentLocalFiles`.

- [ ] **Step 1: Write failing tests:** `TestProjectUpdateAgentLocalFile` (two `--agent-local-file` flags send both patterns), `TestProjectUpdateClearAgentLocalFiles` (`--clear-agent-local-files` sends `[]`), `TestProjectUpdateWithoutFlagLeavesField` (request has no `agent_local_files`), `TestProjectCreateAgentLocalFile`, `TestProjectShowPrintsAgentLocalFiles` (a line `agent local files: a, b`, or `none`).
- [ ] **Step 2: Run** `go test ./internal/cli -run AgentLocalFile` and see them fail.
- [ ] **Step 3: Implement** repeatable `--agent-local-file` (string slice) on `create` and `update`, and `--clear-agent-local-files` (bool) on `update`, mutually exclusive with the former. Only a changed flag sets the pointer. Add the line to `show` text output next to the other project fields.
- [ ] **Step 4: Run** `go test ./internal/cli` and see it pass.
- [ ] **Step 5: Commit** `feat(cli): set agent local files on projects`.

### Task 5: Web UI and docs

**Files:**
- Modify: `web/src/features/settings/ProjectSection.tsx`, `web/src/test/handlers.ts`, `AGENTS.md`
- Test: `web/src/features/settings/SettingsScreen.test.tsx`

**Interfaces:**
- Consumes: `agent_local_files` on the project API type (regenerated in Task 1).

- [ ] **Step 1: Write failing tests:** `shows the agent local files one per line` (project with two patterns renders a textarea whose value is the two lines), `saves one pattern per line` (edit and blur or submit as the neighbouring fields do, PATCH body has `agent_local_files: ["a","b"]`, blank lines dropped), `saves an empty list when cleared` (PATCH body `agent_local_files: []`). Add the field to the project fixtures in `handlers.ts`.
- [ ] **Step 2: Run** `pnpm --dir web test -- SettingsScreen` and see them fail.
- [ ] **Step 3: Implement** an "Agent local files" field in `ProjectSection.tsx` with the same save pattern as the neighbouring text fields, a hint saying the files are copied from the repository into each new agent worktree and must be git-ignored, and `?? []` for servers that predate the field.
- [ ] **Step 4: Update `AGENTS.md`:** add a status paragraph for this feature pointing at the spec and this plan, in the style of the existing ones.
- [ ] **Step 5: Run** `make ci` and see it pass; quote the result.
- [ ] **Step 6: Commit** `feat(web): edit agent local files in project settings`.
