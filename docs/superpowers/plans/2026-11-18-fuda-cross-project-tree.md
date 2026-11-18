# fuda cross-project tree implementation plan

Spec: `docs/superpowers/specs/2026-11-18-fuda-cross-project-tree-design.md`.
One branch, test first in each task.

- [x] 1. Specs: new design, and the cross-project notes in the main,
  task dependencies and inbox designs.
- [x] 2. Store, parent and `related_to`: `resolveParent` and `linkNewTask`
  accept tasks of other projects (the agent session fallback keeps its
  same-project check). Tests in `internal/store` for create and update with a
  parent in another project, cycles across projects, and `related_to`.
- [x] 3. Store, `blocks`: `checkBlocks` keeps only the cycle check.
  `AutoStartCandidates` leaves out a task with an open prerequisite in another
  project and applies the branch rules to same-project prerequisites only.
  `Prerequisites` returns same-project prerequisites only, so the manual
  `base_branch` and the auto start base never name another repository.
  `unmergedPrerequisite` skips other projects. Tests for each.
- [x] 4. Store, move: `checkMovable` no longer refuses a parent, children or
  `blocks` links. Tests that the links survive the move.
- [x] 5. Export: snapshot restore validates the parent against every task of
  the snapshot. The Markdown export lists children across projects. Tests.
- [x] 6. API: `GET /api/v1/tasks/{id}/descendants` (store `Descendants`,
  depth first, rank order inside a parent). Regenerate `web/openapi.json` and
  the web schema. Tests in `internal/server`.
- [x] 7. Web: the Children section shows the descendant tree with counts by
  category and opens rows in their own project. The parent picker searches all
  projects. Component tests and an e2e flow.
