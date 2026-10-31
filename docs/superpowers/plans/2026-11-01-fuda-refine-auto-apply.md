# Refine Auto-Apply Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Apply successful refine proposals automatically and keep the task marked until the owner marks the result reviewed.

**Architecture:** `SucceedRefinement` applies the proposal in its own transaction when the project allows it, the proposal has no objection and the task was not edited during the run. `refinements` records `auto_applied` and `reviewed_at`; `refine_pending` covers both "waiting for Apply" and "auto-applied, not reviewed". The web UI's Open questions box carries the Mark reviewed button, enabled only when no blanks remain and the body is saved.

**Tech Stack:** Go 1.26, SQLite (modernc), goose, Huma v2, React 19 + TypeScript, Vitest, Playwright.

**Spec:** `docs/superpowers/specs/2026-11-01-fuda-refine-auto-apply-design.md`

## Global Constraints

- Migration file: `internal/store/migrations/00012_refine_auto_apply.sql`; never edit earlier migrations. Version 10 is the Go migration in `internal/store/migrate.go` and 11 is used by two other open branches. Before the final commit and again before merging, check `git ls-tree origin/main internal/store/migrations/` and `migrate.go` for a clash and renumber if needed.
- Auto-apply actor: `model.RefineActor` (`claude-code`).
- Project column default: `refine_auto_apply INTEGER NOT NULL DEFAULT 1`; refinement columns `auto_applied INTEGER NOT NULL DEFAULT 0`, `reviewed_at TEXT`.
- Endpoint: `POST /api/v1/tasks/{id}/refinements/{rid}/review`, operation ID `review-refinement`, 503 when refine is not configured.
- Copy (exact): button `Mark reviewed`; box title without blanks `Refine applied`; hint `Read the refined description, then mark it reviewed.`; folded card `Refine proposal (auto-applied)`; row marker `Refine waiting for review`; toast `<ID> refined and applied`; activity `<actor> reviewed a refine proposal`; settings checkbox `Apply refine proposals automatically`.
- The server never parses blanks. The "no blanks left" rule lives in the web UI only.
- Existing tests that exercise the manual Apply/Dismiss flow keep their assertions. They switch their project to `refine_auto_apply = false` in setup, because manual is no longer the default. Do not change what they assert.
- `make ci` must pass at the end of every task. Run `make openapi` after any API shape change (`make openapi-check` is part of `make ci`).

## Review Focus

1. Owner edits the title (not the body) while the run is going: the proposal must not auto-apply. Covered in Task 2 (`TestAutoApplySkippedWhenEdited`, title case).
2. Task with NULL body refined, base_body NULL, task still NULL: must auto-apply (NULL equals empty). Covered in Task 2 (`TestAutoApplyNullBody`).
3. A second refine run succeeds after an auto-applied unreviewed one: the old one must not keep the marker if the new one is reviewed or dismissed, and the box must follow the newest. Covered in Task 2 (`TestRefinePending` cases) and Task 5 (`OpenQuestions` newest-refinement test).
4. Mark reviewed clicked while autosave is pending: button disabled. Covered in Task 5.
5. Project created without `refine_auto_apply` in the request, and a snapshot without the field: both end up on. Covered in Task 1.

---

### Task 1: Project setting `refine_auto_apply` and the new columns

**Files:**
- Create: `internal/store/migrations/00012_refine_auto_apply.sql`
- Modify: `internal/model/model.go` (Project, CreateProjectInput, UpdateProjectInput), `internal/model/refine.go` (Refinement)
- Modify: `internal/store/project.go` (projectCols, scan, create, update), `internal/store/data.go` (export/import)
- Modify: `internal/store/refine.go` (refinementCols, scanRefinement)
- Test: `internal/store/project_test.go`, `internal/store/data_test.go`

**Interfaces:**
- Produces: `model.Project.RefineAutoApply bool` (`json:"refine_auto_apply"`); `CreateProjectInput.RefineAutoApply *bool` and `UpdateProjectInput.RefineAutoApply *bool` (`json:"refine_auto_apply,omitempty" required:"false"`); `model.Refinement.AutoApplied bool` (`json:"auto_applied"`), `model.Refinement.ReviewedAt *time.Time` (`json:"reviewed_at"`, same nullable style as `DismissedAt`).

- [ ] **Step 1: Write failing tests**
  - `TestProjectRefineAutoApplyDefaultsOn`: `CreateProject` without the field → `RefineAutoApply == true`; with `ptr(false)` → false.
  - `TestUpdateProjectRefineAutoApply`: update with `ptr(false)` → false; a later update with only `Name` set keeps false; `ptr(true)` → true.
  - In `data_test.go`, `TestImportWithoutRefineAutoApply`: export, delete `refine_auto_apply` from each project map (as the existing v1 test deletes `refine_language`), import → project has `RefineAutoApply == true`. And a round trip of a project with false keeps false.
- [ ] **Step 2: Run** `go test ./internal/store -run 'RefineAutoApply' -v` → FAIL (field undefined).
- [ ] **Step 3: Implement.** Migration adds the three columns (Down drops them). Add `refine_auto_apply` to `projectCols` and scan it as int→bool; INSERT uses `true` when the input is nil; UPDATE keeps the stored value when nil. Snapshot carries the field; on import a missing value means true (keep `SnapshotVersion` unless the import code needs a bump to tell missing from false, in which case use a `*bool` in the snapshot struct instead of bumping). Add `auto_applied, reviewed_at` to `refinementCols` and `scanRefinement`.
- [ ] **Step 4: Run** `go test ./internal/store -v` → PASS; `make openapi` to regenerate (project schema changed).
- [ ] **Step 5: Commit** `feat(store): add per-project refine auto-apply setting`

### Task 2: Auto-apply in `SucceedRefinement`, `ReviewRefinement`, new `refine_pending`

**Files:**
- Modify: `internal/store/refine.go`, `internal/store/task.go:31-33` (refine_pending expression)
- Test: `internal/store/refine_test.go`

**Interfaces:**
- Consumes: Task 1 columns and fields.
- Produces: `func (s *Store) ReviewRefinement(ctx context.Context, actor string, id model.DisplayID, rid string) (*model.Task, error)`; `SucceedRefinement` signature unchanged.

- [ ] **Step 1: Switch existing manual-flow tests to a manual project.** Add a test helper `manualProject(t, s, prefix)` that runs `UpdateProject(..., UpdateProjectInput{RefineAutoApply: ptr(false)})`. Call it in `refineSetup` and right after `mustProject` in `TestRefinePending`, so every existing test keeps its current meaning. Run `go test ./internal/store -run Refine` → PASS (no behavior change yet).
- [ ] **Step 2: Write failing tests**
  - `TestAutoApplyOnSuccess`: auto-apply project (plain `mustProject`), succeed → task title `Better title`, body `appliedBody("Better body", ptr("some body"))`; refinement `AppliedAt != nil`, `AutoApplied == true`, `ReviewedAt == nil`; last activity rows `title`, `body`, `refine`(`applied`) all by `claude-code`; events `refinement.succeeded` and `refinement.applied` each 1; `d.RefinePending == true`.
  - `TestAutoApplySkippedWithObjection`: succeed with `&model.Objection{Kind: model.ObjectionResolved, Reason: "x"}` → task unchanged, `AppliedAt == nil`, `AutoApplied == false`, pending true.
  - `TestAutoApplySkippedWhenEdited`: two subtests, edit title / edit body via `UpdateTask` between `StartRefinement` and `SucceedRefinement` → not applied, pending true.
  - `TestAutoApplySkippedWhenProjectOff`: `manualProject` → not applied.
  - `TestAutoApplyNullBody`: task created without body → applied, body is exactly `Better body`.
  - `TestReviewRefinement`: after auto-apply, `ReviewRefinement(ctx, "alice", id, rid)` → `ReviewedAt != nil`, returned task `RefinePending == false`, task `UpdatedAt` unchanged, activity `refine`/`reviewed` by alice, event `refinement.reviewed` 1.
  - `TestReviewRefinementConflicts`: second review → `ErrConflict`; review of a manually applied one → `ErrConflict`; of an unapplied one → `ErrConflict`; unknown rid → `ErrNotFound`; rid of another task → `ErrNotFound`.
  - `TestRefinePending` new cases (on an auto-apply project task, e.g. a second project `AUT` listed in the same `ListTasks` check): `auto-applied` → true; `auto-applied and reviewed` → false; `auto-applied then newer auto-applied reviewed` → false; `auto-applied then newer manual dismissed` → false (needs the newer run to be manual: give it an objection).
- [ ] **Step 3: Run** `go test ./internal/store -run 'AutoApply|ReviewRefinement|RefinePending' -v` → FAIL.
- [ ] **Step 4: Implement.** Factor the title/body write of `ApplyRefinement` into `applyProposalTx(tx *sql.Tx, actor string, t *model.Task, id model.DisplayID, rid, title, body string, auto bool) (*model.Task, error)` that updates the task, sets `applied_at`, `auto_applied`, `updated_at`, appends the `refine`/`applied` activity and the `refinement.applied` event. `ApplyRefinement` calls it with `auto=false`. `SucceedRefinement`, after `finishRefinement` in the same tx, loads the task, the refinement's `base_title`/`base_body` and the project's `refine_auto_apply`, and calls it with `model.RefineActor`, `auto=true` when spec 3 holds (compare bodies with NULL as ""). `ReviewRefinement` mirrors `DismissRefinement` per spec 4.2. New `refine_pending`: `COALESCE((SELECT r.dismissed_at IS NULL AND (r.applied_at IS NULL OR (r.auto_applied = 1 AND r.reviewed_at IS NULL))` over the same newest-succeeded subquery `, 0)`; update the comment above `taskCols`.
- [ ] **Step 5: Run** `go test -race ./internal/store ./internal/refine` → PASS. Then `go test ./...`: tests elsewhere that apply or dismiss after a real success (server tests) will fail until Task 3; note them, do not change them here.
- [ ] **Step 6: Commit** `feat(store): auto-apply refine proposals and record review`

### Task 3: Review endpoint and client

**Files:**
- Modify: `internal/server/api_refine.go`, `internal/client/client.go`
- Regenerate: OpenAPI file and `web/src/api/schema.d.ts` via `make openapi`
- Test: `internal/server/api_refine_test.go`

**Interfaces:**
- Consumes: `Store.ReviewRefinement` (Task 2).
- Produces: `func (c *Client) ReviewRefinement(ctx context.Context, id, rid string) (*model.Task, error)`; OpenAPI operation `review-refinement`.

- [ ] **Step 1: Keep existing HTTP tests on the manual flow.** `seedTask` gains a project created with `RefineAutoApply: ptr(false)` for tests that Apply or Dismiss (`TestDismissRefinementOverHTTP` and any apply test); run them → PASS again.
- [ ] **Step 2: Write failing tests**
  - `TestAutoApplyAndReviewOverHTTP`: auto-apply project, run with the gate runner, wait for succeeded → `d.Refinements[0].AutoApplied`, task title is the proposal, `RefinePending` true; `c.ReviewRefinement` → `RefinePending` false; second call → 409.
  - Add `"review"` to the not-configured 503 map in the existing table test (the one with `"dismiss": dismissErr`).
- [ ] **Step 3: Run** `go test ./internal/server -run 'Review|Refine' -v` → FAIL.
- [ ] **Step 4: Implement** the handler (copy of dismiss, calls `s.st.ReviewRefinement`, summary `Mark an auto-applied refine proposal reviewed`) and the client method (copy of `DismissRefinement`, path `/review`). Run `make openapi`.
- [ ] **Step 5: Run** `go test -race ./...` → PASS.
- [ ] **Step 6: Commit** `feat(server): add the review-refinement endpoint`

### Task 4: Web: settings checkbox, folded card, row label, activity, toast

**Files:**
- Modify: `web/src/features/settings/ProjectSection.tsx`, `web/src/features/refine/RefineCard.tsx`, `web/src/features/tasks/TaskRow.tsx`, `web/src/features/task-detail/Activity.tsx`, `web/src/features/refine/refineTracking.ts`, `web/src/test/handlers.ts` (fixtures gain `refine_auto_apply: true`, `auto_applied: false`, `reviewed_at: null`), `web/src/features/refine/fixtures.ts`
- Test: `ProjectSection` test (create next to the component if none), `RefineCard.test.tsx`, `TaskList.test.tsx`, `Activity.test.tsx`, `refineTracking.test.tsx`

**Interfaces:**
- Consumes: schema fields from Task 1/3 (`refine_auto_apply`, `auto_applied`, `reviewed_at`).

- [ ] **Step 1: Write failing tests**
  - Project settings: checkbox labeled `Apply refine proposals automatically`, checked from `refine_auto_apply`; toggling sends `{ refine_auto_apply: false }` in the project PATCH.
  - RefineCard: refinement with `applied_at` set and `auto_applied: true` renders a `<details>` summary `Refine proposal (auto-applied)`, button `Applied` disabled, no `Dismiss`.
  - TaskList: rows use the label `Refine waiting for review` (update the existing three assertions at `TaskList.test.tsx:103,104,124` to the new label: the spec renames it).
  - Activity: `refine`/`reviewed` by `owner` renders `owner reviewed a refine proposal`.
  - refineTracking: newest refinement succeeded with `auto_applied: true` → toast text `MOD-1 refined and applied`; succeeded without → `MOD-1 refined` (existing test stays).
- [ ] **Step 2: Run** `pnpm --dir web test --run` → the new tests FAIL.
- [ ] **Step 3: Implement.** Checkbox saved through the existing project autosave mutation with the help text from spec 4.4. In RefineCard, `folded` becomes `"auto-applied"` when `applied && refinement.auto_applied`. TaskRow `title`/`aria-label` string. Activity branch for `reviewed`. refineTracking outcome: `newest.state === "succeeded" ? (newest.auto_applied ? "refined and applied" : "refined") : "refine failed"`.
- [ ] **Step 4: Run** `pnpm --dir web test --run && pnpm --dir web lint` → PASS.
- [ ] **Step 5: Commit** `feat(web): show auto-applied refine proposals and the project setting`

### Task 5: Web: Mark reviewed in the Open questions box

**Files:**
- Modify: `web/src/api/mutations.tasks.ts` (add `useReviewRefinement`), `web/src/features/task-detail/OpenQuestions.tsx`, `web/src/features/task-detail/TaskBody.tsx`
- Test: `web/src/features/task-detail/OpenQuestions.test.tsx` (create), `TaskBody.test.tsx`

**Interfaces:**
- Consumes: `POST /api/v1/tasks/{id}/refinements/{rid}/review`.
- Produces: `useReviewRefinement(id: string, prefix: string)` shaped like `useDismissRefinement` (same invalidation); `OpenQuestions` props become `{ text: string; onChange(text: string): void; review?: { onReview(): void; saved: boolean; busy: boolean } }`, `review` present only while review pending. A helper `reviewPendingRefinement(task: TaskDetail): Refinement | undefined` (newest succeeded by `started_at` then `id`; returns it only if `auto_applied && reviewed_at === null`) lives in `OpenQuestions.tsx` or a small sibling module.

- [ ] **Step 1: Write failing tests**
  - Without `review` and no blanks → renders nothing (today's behavior).
  - With `review`, blanks present → title `Open questions (n)`, `Mark reviewed` disabled.
  - With `review`, no blanks → title `Refine applied`, hint `Read the refined description, then mark it reviewed.`, `Mark reviewed` enabled; click calls `onReview`.
  - With `review`, answering the last blank → hint `All open questions are answered.`, button enabled only once `saved` is true (rerender with `saved: true`).
  - `saved: false` or `busy: true` → disabled.
  - `reviewPendingRefinement`: newest succeeded auto-applied unreviewed → returned; an older auto-applied unreviewed with a newer reviewed one → undefined; manual applied → undefined.
  - TaskBody (with MSW handler for `/review`): task with a review-pending refinement and no blanks → clicking `Mark reviewed` posts to `/api/v1/tasks/MOD-1/refinements/<rid>/review`.
- [ ] **Step 2: Run** `pnpm --dir web test --run OpenQuestions TaskBody` → FAIL.
- [ ] **Step 3: Implement.** TaskBody computes `reviewPendingRefinement(task)`, passes `review` with `saved = status === "idle" || status === "saved"` and `busy = mutation.isPending`. OpenQuestions renders the box when blanks exist, or when `review` is set, or when answered-here as today; reuse the existing styles.
- [ ] **Step 4: Run** `pnpm --dir web test --run && pnpm --dir web lint` → PASS.
- [ ] **Step 5: Commit** `feat(web): mark auto-applied refine results reviewed`

### Task 6: End-to-end flows and docs

**Files:**
- Modify: `web/e2e/refine.spec.ts`, `AGENTS.md` (Status paragraph), `README.md` if it describes Apply as the only way (check)
- Test: `web/e2e/refine.spec.ts`

- [ ] **Step 1: Keep the Apply flow.** The existing "run, see the progress badge, apply the proposal" test creates its own project through the API with `refine_auto_apply: false` (a unique prefix per run, as tasks are unique today) and its task there; assertions unchanged.
- [ ] **Step 2: Add** `refine: auto-applied result, mark reviewed`: task in `MOD` (auto-apply on), click Refine, wait for the title textbox to have the stub's title, the row marker `Refine waiting for review` visible in the list, the `Refine applied` box (or `Open questions` if the stub emits blanks: answer them first), click `Mark reviewed`, the box disappears and the marker is gone.
- [ ] **Step 3: Run** `make web-e2e` → PASS.
- [ ] **Step 4: Docs.** AGENTS.md Status: one sentence naming this spec and plan, in the style of the other entries. README only if it states that refine needs Apply.
- [ ] **Step 5: Run** `make ci` → PASS, quote the result.
- [ ] **Step 6: Commit** `test(e2e): cover refine auto-apply and review` (docs in the same commit, or `docs:` separately)
