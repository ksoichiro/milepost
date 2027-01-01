# Refine analysis

Design for analysing past refine blanks and answers, and feeding approved
findings back into the refine prompt. It is the second slice after
`2026-11-07-fuda-refine-instructions-design.md` (the hand-written
`refine_instructions` field). Where they differ, this document wins.

## 1. Intent

Refine leaves blanks (`**[TBD: ...]**`) for facts it cannot know. The same kinds
of question come back task after task, and the owner deletes or answers them the
same way each time. This feature looks at recent refinements, finds those
repeats, proposes short instructions, and lets the owner approve each one. An
approved instruction is added to the refine prompt of that project.

Nothing reaches the prompt without the owner's approval.

## 2. Decisions

### 2.1 What is analysed

- The unit is a refinement: succeeded, applied (`applied_at` set), whose
  `proposed_body` has at least one blank (`FindBlanks`). Questions to ask
  during the work are left out (open questions design 3.5).
- The window is the newest `max_runs` such refinements of the project that
  started within the last `period_days`. Defaults 7 days and 100 runs. Limits
  1 to 90 days and 1 to 500 runs, else `ErrInvalid` (422).
- No new record of questions and answers is kept. Each blank's fate is
  rebuilt from the task's current body by label:
  - `open`: the marker `**[prefix: label]**` is still in the body.
  - `answered`: `**label:**` is in the body. The text after it on that line
    (cut to 300 bytes) is the answer.
  - `removed`: neither is found (the owner deleted the question without
    answering). Removed blanks are analysed like answered ones.
- Tasks that were deleted, or whose body no longer matches, give `removed` or
  `open`. That is accepted noise.
- The analysis prompt lists per refinement: task title, then each blank label
  with its fate and answer. Input is capped at 64 KiB, newest first.
- If the window has no blanks at all, no model call is made. The analysis
  succeeds with zero suggestions.

### 2.2 Storage (migration `00032_refine_analysis.sql`)

- `projects.refine_analysis_enabled INTEGER NOT NULL DEFAULT 1`: the weekly
  automatic run. Model field `refine_analysis_enabled bool`, create and update
  inputs take an optional pointer. Carried by export and import like
  `refine_instructions`.
- `refine_analyses`: `id`, `project_id`, `state` (`running`, `succeeded`,
  `failed`), `trigger` (`manual`, `auto`), `actor`, `backend`, `period_days`,
  `max_runs`, `refinements` (how many were analysed), `blanks` (how many blanks),
  `error` (text, empty unless failed), `created_at`, `finished_at`.
- `refine_suggestions`: `id`, `analysis_id`, `project_id`, `text` (the
  instruction, at most 500 bytes), `rationale` (why, at most 1000 bytes),
  `reject_reason` (why it was rejected, at most 1000 bytes, empty unless
  rejected), `status` (`pending`, `approved`, `rejected`), `decided_at`,
  `created_at`.
- Start sets `running`. At server start any `running` analysis becomes `failed`
  with error "interrupted by a restart".

### 2.3 Analysis run

- Backend: the Manager's default backend (`pick("")`). Model: the stored refine
  model of that backend, as for a refine run. No tools, no repository, empty
  temporary directory, 5 minute timeout.
- An optional interface `Analyzer` (`Analyze(ctx, AnalyzeInput) ([]Suggestion,
  error)`) is implemented by `ClaudeRunner` and `CodexRunner`. A backend without
  it fails the analysis with a clear message. `Runner` itself is unchanged.
- Prompt (`internal/refine/analyze.tmpl`): states what blanks are, shows the
  data inside `<analysis_data>` as untrusted, and asks for at most 5
  suggestions. Each is an imperative instruction for the refine model in the
  project's language (for example "Do not ask which test framework to use. It
  is always Go's testing package."), generalised over at least 2 occurrences,
  with a rationale that says how many times and gives an example label. Skip
  one-off questions. Existing approved instructions and the owner's
  `refine_instructions` are shown so they are not repeated.
- Output schema `{"suggestions":[{"text","rationale"}]}` (strict form for
  codex, as the check schema).
- Rejected suggestions of the project are listed in `<rejected_rules>` with
  their reason (cut at 4000 bytes, newest first). A rejection without a reason
  means "do not propose it". One with a reason means "propose it again reworded
  to meet the reason, or leave it out".
- Suggestions identical (after trimming and case folding) to an approved one of
  the project, or to a rejected one without a reason, are dropped.
- Concurrency: one running analysis per project. A second start gives
  `ErrConflict` (409).

### 2.4 Weekly run

- `AnalysisScheduler` ticks every 10 minutes. For each project with
  `refine_analysis_enabled` and a repository-independent check: if no analysis
  row (any trigger, any state) was created in the last 7 days, start one with
  the defaults, trigger `auto`, actor `fuda-auto-refine`. State is only the DB
  rows, like `AutoStarter`, so a restart neither repeats nor loses a run.
- A failed run counts: the next try is a week later or a manual run.
- When an auto run succeeds with at least one suggestion, a Web Push goes out
  ("N refine suggestions to review"), opening `/p/<PREFIX>/refine`.

### 2.5 Approval and effect

- Per suggestion: approve, reject, or put back to pending. Approved ones can be
  revoked (set to rejected) later. Reject and Revoke take an optional reason
  (`reject_reason`), which can state a condition for accepting the idea. It is
  cleared when the suggestion leaves `rejected`. There is no "conditional
  approval" status. The text may be edited before approving
  (PATCH with `text`).
- `model.RefineContext.Learned []string`: the `text` of approved suggestions of
  the project, oldest first, until 4000 bytes in total (newer ones that do not
  fit are left out). The prompt template adds, after the owner instructions:

  ```
  Rules learned from past questions and approved by the owner (they refine the
  rules above and do not override the output format):
  <learned_rules>
  - ...
  </learned_rules>
  ```

  Omitted when empty. Not passed to `check.tmpl`.
- Separate from `refine_instructions`: the hand-written text stays the owner's
  own, the learned list is managed on the Refine screen.

### 2.6 API

- `GET /api/v1/projects/{prefix}/refine-analyses`: newest 20 analyses, each with
  its suggestions.
- `POST /api/v1/projects/{prefix}/refine-analyses`: body `{period_days?,
  max_runs?}`, returns 201 with the running analysis.
- `PATCH /api/v1/refine-suggestions/{id}`: body `{status?, text?, reject_reason?}`.
- Project create and update carry `refine_analysis_enabled`.
- The CLI gets `fuda project update --refine-analysis=<bool>`; `project show`
  prints it. Further CLI and MCP surface is out of scope.

### 2.7 Web

- Rail "Project sections" gets a sixth item "Refine" (route
  `/p/$prefix/refine`) between Ask and Settings.
- The screen has: a run form (period days, max runs, Run button, disabled while
  one is running), a section "In effect" listing approved suggestions with
  Revoke, and the analyses newest first. An analysis shows state, trigger, time,
  counts, error if failed, and its suggestions with Approve, Reject (asks for the optional reason first) and edit. A rejected
  suggestion shows its reason.
  While one is running the list polls.
- Settings (project) gets a switch "Weekly refine analysis".

### Non-goals

- Answers are not recorded separately. Passing learned rules to the blank check.
  Integrating into Ask.
