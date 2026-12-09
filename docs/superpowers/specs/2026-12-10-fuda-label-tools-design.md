# fuda label tools for agents and the CLI

Status: decided 2026-12-10. Extends `2026-11-03-fuda-labels-design.md`, whose
first release left MCP tools and CLI commands out.

## Intent

Agents sometimes judge that a task needs a label, for example that the owner
must check a change on a real device. Until now they could filter by label but
not set one. The MCP tools and the `fuda` CLI get the same label operations,
with the same meaning, so an agent can use either.

## Decisions

- Agents use only labels that already exist in the task's project. An unknown
  name is 422, as before, and nothing is created on the fly. The owner keeps
  the label vocabulary: a typo by an agent must not become a new label, and a
  label that names a work kind changes the instructions agents get.
- The API gains `add_labels` and `remove_labels` on
  `PATCH /api/v1/tasks/{id}`. They change the named labels and keep the rest,
  inside the update transaction, so two writers adding different labels do not
  undo each other. This is why the add and remove semantics live in the API and
  not in the clients (a read and a replacing write would race).
  - `labels` (replace) cannot be combined with either: 422.
  - A name both added and removed is 422.
  - Every name must exist, also in `remove_labels`, so a typo is an error
    rather than a silent no-op. Removing a label the task does not carry is
    fine.
  - The activity row is the usual `labels` row with the old and new sets.
- `POST /api/v1/projects/{prefix}/tasks` takes `labels: [names]`, resolved
  before the insert, so a refused create does not use up a task number.
- MCP:
  - `list_labels` (`project`): name, description and open/done counts, like
    `list_milestones`. It reads only, so Ask chats run it without a card.
  - `create_task` takes `labels`.
  - `update_task` takes `add_labels`, `remove_labels`, `labels` (replace) and
    `clear_labels`. `labels` with `clear_labels` is refused by the tool.
  - `get_task` prints `- Labels: a, b` among the fields. The `update_task`
    result prints the labels after the task line. `list_tasks` and
    `search_tasks` lines stay as they are to keep them short.
  - The 422 for an unknown name tells the agent to call `list_labels` and that
    agents cannot create labels.
  - There are no MCP tools to create, edit or delete labels.
- CLI:
  - `fuda label list -p PREFIX`, `fuda label create -p PREFIX <name>
    [--color] [--description]`, `fuda label update <ID> [--name] [--color]
    [--description]`, `fuda label delete <ID> --yes`, following `fuda
    milestone`. The CLI is the owner's tool too, so it can create labels.
  - `fuda task create --label NAME` (repeatable).
  - `fuda task update --add-label`, `--remove-label` (both repeatable),
    `--label` (replace, repeatable) and `--no-labels`. `--label` and
    `--no-labels` cannot be combined with each other or with the add and
    remove flags, like `--priority` and `--no-priority`.
  - `fuda task show` prints a `Labels:` line and `fuda task list` a `LABELS`
    column.
  - The 422 for an unknown name points at `fuda label list -p PREFIX`.

## How the owner uses it

The owner does not use a new screen. Labels set by an agent appear on the task
row and in the task detail as before, with the agent as the actor of the
`labels` activity row. When an agent reports that it needs a label that does not
exist, the owner creates it on the Labels page (or with `fuda label create`),
and the agent can use it from then on. To see what an agent may use, the owner
looks at the Labels page: that list is the whole vocabulary.

Which label an agent adds in which situation (for example for a real device
check) is a separate decision, made in the instructions that tell agents to
add it.
