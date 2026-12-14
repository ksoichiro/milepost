# Work kinds: per-kind instructions for refine and agents

## 1. Problem

Some tasks are not implementation work, for example "review this pull
request". The owner can only write instructions per
project (Refine instructions, Launch template), so every agent session starts
as if it had a new feature to build, and refine rewrites every body into an
implementation plan.

More such kinds will come, so adding `review` to the fixed refine labels is not
enough. The owner needs to define kinds and choose which projects use them.

## 2. Decisions

### 2.1 The key is a label, not the task type

- The task type (Goal, Feature, Task, Step) is a level in the hierarchy, not a
  kind of work, and task types have no behavior (`AGENTS.md`). That stays.
- Labels already name kinds of work (`feat`, `bug`, see
  `2026-11-07-fuda-refine-labels-design.md`). A work kind is a label name with
  instructions attached.

### 2.2 Definitions are server-wide, projects opt in

- Table `work_kinds` (migration `00051_work_kinds.sql`): `id`, `name`,
  `color`, `description`, `refine_instructions`, `agent_instructions`,
  `created_at`, `updated_at`. Names are unique ignoring case.
- A name is required, at most 50 bytes, and must not be one of the fixed refine
  labels (`model.RefineLabels`), compared ignoring case: those already mean
  something to refine. The color is empty or `#rrggbb`, like a label's. The
  description is at most 200 bytes. Each instruction is at most 4000 bytes
  (`model.MaxRefineInstructions`), trimmed.
- `projects.work_kinds` holds the names of the kinds the project uses, as a
  JSON array (`[]` by default), in the order the owner checked them.
  `model.Project.WorkKinds` (`work_kinds`, always present) carries it, and
  create and update take it as an optional list. An unknown name is 422.
- `skip_auto_start` (migration `00068`, boolean, default false) keeps tasks with
  the kind's label out of auto start in projects that use the kind. It does not
  change refine, Start agent or bulk start.
- Renaming a kind renames it in every project's list in the same transaction.
  Deleting a kind removes it from every list. Neither touches the projects'
  labels: a label that already exists keeps its name, and the next refine
  that picks the renamed kind creates a label with the new name.
- A kind the project does not use does nothing there. A label with the same
  name set by hand brings no instructions.
- No per-project override. Project-specific notes stay in the project's Refine
  instructions and Launch template.

### 2.3 Presets

- `model.WorkKindPresets` holds built-in kinds:
  - `review`: review someone else's pull request as the reviewer. The agent
    changes no code and reports its findings in the conversation and as a task
    comment. It posts nothing on GitHub unless the owner asks: a review there
    speaks for the owner in public.
  - `review-fix`: respond to review comments received on an existing pull
    request, pushing to its branch.
  - `decision`: the goal is a decision. The agent changes no files, opens no
    pull request, settles the choice in conversation and records it in task
    comments and the summary (`2026-12-13-fuda-decision-tasks-design.md`).
- The API lists presets next to the kinds. Adding a preset creates an ordinary
  kind from its fields; afterwards it is edited like any other. Adding a preset
  whose name exists is a 409 like any duplicate name.

### 2.4 Refine

- `model.RefineContext.WorkKinds` lists the project's kinds in the project's
  order: name, description, refine instructions, and `OnTask` when the task
  already has a label with that name (ignoring case).
- The kind label rule lists them after the fixed labels, as
  `name (description)`, so refine can pick one on the first run of a new task.
- After the project's `<owner_instructions>` (before learned rules) the prompt
  adds a section with one `<work_kind label="...">` block per kind that has
  refine instructions. Refine follows a block when it picks that label, and
  always when the task already has it (`on_task="true"`). The section is left
  out when no kind has instructions.
- The parser keeps any label name. The store accepts it when it is a fixed
  label or one of the project's kinds, and drops it otherwise, as before.
  Applying a proposal with a kind's label creates the label in the project with
  the kind's color and description when it does not exist.

### 2.5 Agents

- The first prompt of Start agent and of automatic starts is the rendered
  Launch template, then, for each of the project's kinds in the project's order
  whose label the task has and whose agent instructions are not empty, a blank
  line and the instructions. The Launch template keeps its placeholders; no new
  one is added, so the default template carries the instructions too.
- The Start agent dialog shows the full text, so the owner can still edit it.
  The web and `internal/autostart` build it the same way, as they already do
  for the template.
- Automatic starts read the kinds with the candidate, so the prompt matches the
  labels when the session starts.

### 2.6 Where it is edited

- Preferences gets a "Work kinds" section: add, edit, delete, and add from a
  preset.
- Project settings get a "Work kinds" checklist of the defined kinds.
- CLI: `fuda work-kind list|add|update|delete` (`add --preset review` adds a
  preset), `fuda project update --work-kinds review,...` (an empty value
  clears), and `fuda project show` prints the list.
- API: `GET /api/v1/work-kinds` returns `{work_kinds, presets}`,
  `POST /api/v1/work-kinds`, `PATCH /api/v1/work-kinds/{id}`,
  `DELETE /api/v1/work-kinds/{id}`.

### 2.7 Export and import

- `Snapshot.WorkKinds` carries the definitions and each project carries
  `work_kinds`. A snapshot without the keys imports with no kinds. A project
  naming a kind the snapshot lacks is rejected. A snapshot without
  `skip_auto_start` imports it as false.

## 3. Out of scope

- Changing how an agent session starts (for example a worktree on the pull
  request's branch). The instructions steer the agent instead.
- Overriding a kind's instructions per project.
- MCP tools for work kinds.
