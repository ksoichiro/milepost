# fuda labels

Status: decided 2026-11-03. Refines section 4.4 (domain model) and 4.5
(search) of `2026-10-24-fuda-design.md`.

## Intent

Labels cut across the parent/child tree and the other single-valued fields
(type, status, priority, milestone). A task can carry any number of them, and
a label lists the tasks that carry it, as in JIRA or Linear.

## Decisions

- Labels belong to one project. The same name may exist in two projects.
- A task carries any number of labels of its own project.
- A label has a name, a color (`#rrggbb`, or empty for the default color) and a
  description. Names are unique per project, case-insensitively.
- Deleting a label removes it from its tasks. Each such task gets a `labels`
  activity row and a new `updated_at`.
- Labels are created inline from the task's label picker, and can also be
  renamed, recolored, described and deleted on a Labels page.
- Filter key `label:` (`label:bug`, `label:"needs design"`, `-label:bug`).
  Terms of the key are OR-ed, a negated term excludes, like the other keys.
- The first release covered the REST API and the web UI. MCP tools and CLI
  commands for labels came later, in `2026-12-10-fuda-label-tools-design.md`.
  Agents could already filter with `label:` in `list_tasks` and
  `search_tasks`, because the filter language is shared.
- Clicking a label opens the existing task list with `label:<name>` in the
  search box. There is no dedicated screen for the tasks of a label.

## Data

```
labels(id, project_id, name, color, description, created_at, updated_at,
       UNIQUE(project_id, name))
task_labels(task_id -> tasks ON DELETE CASCADE,
            label_id -> labels ON DELETE CASCADE, PRIMARY KEY(task_id, label_id))
```

Names are not ranked. Lists order by name, case-insensitively.

## API

- `GET /api/v1/projects/{prefix}/labels`: labels with `open_task_count` and
  `done_task_count` (canceled tasks count toward neither, like milestones).
- `POST /api/v1/projects/{prefix}/labels`: `{name, color?, description?}`.
  409 on a duplicate name, 422 on an empty name or a bad color.
- `PATCH /api/v1/labels/{id}`: `{name?, color?, description?}`.
- `DELETE /api/v1/labels/{id}`: 204.
- Tasks carry `labels: [{id, name, color}]` ordered by name on list, detail,
  create, update and export responses.
- `PATCH /api/v1/tasks/{id}` takes `labels: [names]`, which replaces the
  task's labels, or `add_labels` and `remove_labels` (see
  `2026-12-10-fuda-label-tools-design.md`). Names resolve case-insensitively within the task's project and
  an unknown name is 422. The activity field is `labels`, with the old and new
  names joined by `, `.
- Events: `label.created`, `label.updated`, `label.deleted` (id and name).
- Export carries `labels` per project and `labels` per task. Import accepts
  snapshots without them, so the snapshot version stays 3.

## Web UI

- Task rows show the labels as small colored chips after the title.
- The task detail has a Labels field in the selectors row. It opens a picker
  that toggles existing labels and creates a new one from the typed text
  (Enter), then attaches it.
- A Labels page at `/p/$prefix/labels` (Rail entry under Milestones) lists the
  labels with counts, and edits, recolors and deletes them. Its rows link to
  the task list filtered by `label:<name>`.
- Clicking a chip on a row or in the detail opens that same filtered list.
