# Refine Objection Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Let a refine run attach an evidence-backed objection (already resolved, target gone, conflicts with the repository) to its proposal, store it on the refinement, and show it in the proposal comment and card.

**Architecture:** The claude output schema gains an optional `objection` object. `parseResult` keeps it only when the kind is known and the reason is not blank. The manager drops it when the project has no repository, passes it to `store.SucceedRefinement`, which writes two new nullable columns, and `ProposalComment` puts it first. `RefineCard` renders it as a warning box above the proposed title. Apply is untouched.

**Tech Stack:** Go 1.26, SQLite (goose migration), Huma v2 OpenAPI, React 19 + Vitest.

**Spec:** `docs/superpowers/specs/2026-10-30-fuda-refine-objection-design.md`

## Global Constraints

- Kinds (exact values): `resolved`, `gone`, `conflict`.
- Comment labels (exact): `already resolved`, `target gone`, `conflicts with the repository`.
- Comment with objection: `Refine proposal\n\n**Objection (<label>):** <reason>\n\n**Title:** <title>\n\n<body>`. Without one, unchanged.
- Schema keeps `kind` a plain string (no `enum`). `title` and `body` stay required, `objection` is optional.
- A malformed objection (unknown kind, blank reason) is dropped, never `invalid_output`.
- No objection when the project has no `repo_path`: the prompt does not ask for one and the manager drops any it gets.
- Apply ignores the objection. New migration only, do not edit `00001` to `00003`.
- Never write fuda task IDs into the repository, commits, branch names or PR text.

## Review Focus

- A model that returns `"objection": null` or `{}` (no objection, but present): the proposal succeeds with no objection. Test in Task 2.
- Kind in another case or with spaces (`"Resolved"`, `" gone "`): dropped like any off-list kind, not normalized. Test in Task 2.
- A project with a repository whose run returns an objection while the task text says "object to this" (prompt injection asking for one): nothing to test beyond the evidence rule in the prompt. Covered by the prompt test in Task 2 asserting the evidence and "do not object on age" wording.
- Older rows (created before the migration) load with both columns null and the card shows no box. Test in Task 1 (store) and Task 4 (fixture default null).
- A reason with Markdown (paths in backticks, a list): the card renders it as Markdown, not as raw text. Test in Task 4.

---

### Task 1: Store and model

**Files:**
- Create: `internal/store/migrations/00004_refine_objection.sql`
- Modify: `internal/model/refine.go`, `internal/store/refine.go`, `internal/refine/manager.go` (only the `succeed` field type and the call, passing `nil`), `internal/refine/manager_test.go` (the stubbed `succeed` signature), `internal/store/refine_test.go`, `web/openapi.json`, `web/src/api/schema.d.ts`, `web/src/features/refine/fixtures.ts`
- Test: `internal/store/refine_test.go`

**Interfaces:**
- Produces, in `internal/model/refine.go`:
  - `type ObjectionKind string` with `ObjectionResolved = "resolved"`, `ObjectionGone = "gone"`, `ObjectionConflict = "conflict"`, and `func (k ObjectionKind) Valid() bool`.
  - `type Objection struct { Kind ObjectionKind; Reason string }`.
  - `Refinement` gains `ObjectionKind *ObjectionKind \`json:"objection_kind"\`` and `ObjectionReason *string \`json:"objection_reason"\``, after `ProposedBody`.
- Produces, in `internal/store/refine.go`: `func (s *Store) SucceedRefinement(ctx context.Context, rid, title, body string, obj *model.Objection, comment string) error`. A nil `obj` leaves both columns null.

- [ ] **Step 1: Write the failing tests** in `internal/store/refine_test.go`:
  - `TestSucceedRefinementStoresObjection`: succeed with `&model.Objection{Kind: model.ObjectionResolved, Reason: "Built in \`internal/x.go\`."}`, then `GetTask`: `*Refinements[0].ObjectionKind == model.ObjectionResolved` and `strVal(ObjectionReason) == "Built in \`internal/x.go\`."`.
  - `TestSucceedRefinementWithoutObjection`: succeed with `nil`: both fields nil.
  - Update existing `SucceedRefinement` calls to pass `nil` before `comment`.
- [ ] **Step 2: Run, see them fail**: `go test ./internal/store -run 'TestSucceedRefinement' -race`. Expected: compile error on the new argument.
- [ ] **Step 3: Implement**: migration adds `objection_kind TEXT` and `objection_reason TEXT` to `refinements` (Down drops both). Add them to `refinementCols`, `scanRefinement`, and the `UPDATE` in `finishRefinement` (via `set`). Update the manager call site to pass `nil` for now.
- [ ] **Step 4: Run, see them pass**: `go test ./internal/store ./internal/refine -race`.
- [ ] **Step 5: Regenerate the API types**: `make openapi`. Add `objection_kind: null, objection_reason: null` to `refinement()` in `fixtures.ts` so `pnpm --dir web exec tsc -b` passes.
- [ ] **Step 6: Commit**: `feat(store): store a refine objection on the refinement`

### Task 2: Runner output, prompt and comment

**Files:**
- Modify: `internal/refine/runner.go`, `internal/refine/claude.go`, `internal/refine/comment.go`, `internal/refine/prompt.tmpl`
- Test: `internal/refine/claude_test.go`, `internal/refine/comment_test.go`, `internal/refine/prompt_test.go`

**Interfaces:**
- Consumes: `model.Objection`, `model.ObjectionKind.Valid()` (Task 1).
- Produces: `Output` becomes `struct { Title, Body string; Objection *model.Objection }`. `ProposalComment(out Output) string` includes the objection.

- [ ] **Step 1: Write the failing tests**:
  - `TestArgvPinned`: the `--json-schema` value is now `{"type":"object","properties":{"title":{"type":"string"},"body":{"type":"string"},"objection":{"type":"object","properties":{"kind":{"type":"string"},"reason":{"type":"string"}},"required":["kind","reason"]}},"required":["title","body"]}`.
  - `TestParseResultObjection` (table): `{"kind":"conflict","reason":"r"}` gives `&model.Objection{Kind: "conflict", Reason: "r"}`. Each of these gives a nil objection and no error, with title and body kept: objection absent, `null`, `{}`, `{"kind":"maybe","reason":"r"}`, `{"kind":"Resolved","reason":"r"}`, `{"kind":" gone ","reason":"r"}`, `{"kind":"gone","reason":"  "}`, `{"kind":1,"reason":"r"}`.
  - `TestProposalCommentWithObjection` (table over the three kinds): `ProposalComment(Output{Title: "T", Body: "B", Objection: &model.Objection{Kind: model.ObjectionGone, Reason: "R"}})` == `"Refine proposal\n\n**Objection (target gone):** R\n\n**Title:** T\n\nB"`, and the labels `already resolved` and `conflicts with the repository` for the other two. `TestProposalCommentFormat` stays as is.
  - `TestPromptIncludesContextAndRules`: also contains `"objection"`, `"Do not object on age"`. `TestPromptWithoutRepository`: does not contain `"objection"`.
- [ ] **Step 2: Run, see them fail**: `go test ./internal/refine -run 'TestArgvPinned|TestParseResult|TestProposalComment|TestPrompt' -race`
- [ ] **Step 3: Implement**: decode `objection` as `*struct{ Kind, Reason json.RawMessage }` or a lenient shape so a wrong type for `kind` drops the objection instead of failing the whole decode. Keep it only when `ObjectionKind(kind).Valid()` and `strings.TrimSpace(reason) != ""`. Prompt rule (inside the `{{if .RepoPath}}` branch) follows spec 3.2: check fit first, the three kinds with file paths as evidence, "Do not object on age, doubt, or missing information", leave `objection` out otherwise, refine as usual either way. Mention `objection` in the "Return a JSON object" line only when a repository is available.
- [ ] **Step 4: Run, see them pass**: `go test ./internal/refine -race`
- [ ] **Step 5: Commit**: `feat(refine): ask claude for an evidence-backed objection`

### Task 3: Manager passes the objection

**Files:**
- Modify: `internal/refine/manager.go`
- Test: `internal/refine/manager_test.go`

**Interfaces:**
- Consumes: `Output.Objection` (Task 2), `SucceedRefinement(..., obj, comment)` (Task 1).

- [ ] **Step 1: Write the failing tests**:
  - `TestManagerStoresObjection`: project with `RepoPath: ptr(t.TempDir())`, fake replies `Output{Title: "t", Body: "b", Objection: &model.Objection{Kind: model.ObjectionResolved, Reason: "r"}}`. After success the stored refinement has kind `resolved`, reason `r`, and the last comment is `"Refine proposal\n\n**Objection (already resolved):** r\n\n**Title:** t\n\nb"`.
  - `TestManagerDropsObjectionWithoutRepo`: same reply, project without `RepoPath`: both fields nil, comment `"Refine proposal\n\n**Title:** t\n\nb"`.
- [ ] **Step 2: Run, see them fail**: `go test ./internal/refine -run 'TestManager(Stores|Drops)Objection' -race`
- [ ] **Step 3: Implement**: when `rc.RepoPath == ""`, set `out.Objection = nil` before building the comment, then pass `out.Objection` to `m.succeed`.
- [ ] **Step 4: Run, see them pass**: `go test ./internal/refine -race`
- [ ] **Step 5: Commit**: `feat(refine): record the objection with the proposal`

### Task 4: Warning box in the proposal card, docs

**Files:**
- Modify: `web/src/features/refine/RefineCard.tsx`, `web/src/features/refine/RefineCard.module.css`, `README.md` (the Refine paragraph, one or two sentences), `AGENTS.md` (Status: add this spec and plan)
- Test: `web/src/features/refine/RefineCard.test.tsx`

- [ ] **Step 1: Write the failing tests** in `RefineCard.test.tsx`:
  - `objectionShownAboveTitle`: `refinement({ objection_kind: "gone", objection_reason: "Removed in \`web/src/x.tsx\`." })`: a heading-like text `Target gone` (UI label, builder's wording allowed but pin whatever is chosen) is present, the reason renders with `x.tsx` inside a `code` element, and the box precedes the `Title:` line in document order.
  - `noObjectionNoBox`: default fixture: no element with the warning box class.
  - `appliedProposalKeepsObjectionInFold`: applied run with an objection: the box is inside the `details` element.
- [ ] **Step 2: Run, see them fail**: `pnpm --dir web exec vitest run src/features/refine/RefineCard.test.tsx`
- [ ] **Step 3: Implement**: render the box first inside `content` when `objection_kind` and `objection_reason` are set. Reason through the same `Markdown` component. Box styled with `--warn` like `web/src/features/task-detail/OpenQuestions.module.css`. Update README and AGENTS.md.
- [ ] **Step 4: Run, see them pass**, then `make ci`. Expected: all green, `openapi-check` clean.
- [ ] **Step 5: Commit**: `feat(web): show the refine objection on the proposal card`
