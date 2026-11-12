# Refine kind labels

Refine picks one kind label for the task, and applying the proposal adds it.
The owner can then scan the list for bugs and other kinds when reordering.

## Label set

A fixed set based on Conventional Commits types, defined in
`model.RefineLabels`. `fix` is named `bug` because that is how a task reads.
`build`, `ci` and `style` fold into `chore`.

| Label | Commit type | Meaning |
| --- | --- | --- |
| bug | fix | Fixes a defect |
| feat | feat | New feature or capability |
| docs | docs | Documentation only |
| refactor | refactor | Restructuring without behavior change |
| perf | perf | Performance improvement |
| test | test | Adding or fixing tests |
| chore | chore, build, ci, style | Maintenance that fits no other kind |

Each entry has a fixed color and description, used when the label is created.

## Decisions

- Projects get no labels up front. A label is created in the project when a
  proposal naming it is applied, so projects that never refine stay clean.
- The model returns at most one label in `label`. A name outside the set is
  dropped when the output is parsed and the proposal is kept, like a sloppy
  objection. Matching ignores case.
- The proposed label is stored in `refinements.proposed_label` and exposed as
  `proposed_label` on `Refinement`. The proposal comment (`**Label:** bug`) and
  `RefineCard` show it before Apply.
- Manual Apply and auto-apply both go through `applyProposalTx`. It reuses a
  label with the same name (case-insensitive), otherwise creates it, then sets
  the task's labels to the current ones plus the proposed one. Labels already
  on the task are never removed, including a different kind label set by hand.
  Both kinds can then sit side by side. The change is logged as a `labels`
  activity entry through `setTaskLabels`.
- The task type `Feature` (hierarchy) and the `feat` label (change kind) are
  separate concepts and coexist. Refine does not change the task type.

## Work kinds

A project can add labels to this set by opting into work kinds
(`2026-11-13-fuda-work-kinds-design.md`). Their names never repeat a fixed
label.
