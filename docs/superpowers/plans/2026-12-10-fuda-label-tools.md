# Label tools plan

Spec: `docs/superpowers/specs/2026-12-10-fuda-label-tools-design.md`.

- [x] 1. Model and store: `add_labels` and `remove_labels` on task update,
  `labels` on task create, with tests (add, remove, conflicts, unknown names,
  refused create keeps the number).
- [x] 2. Client: label list, create, update and delete. `web/openapi.json` and
  `schema.d.ts`.
- [x] 3. MCP: `list_labels`, label inputs of `create_task` and `update_task`,
  the `Labels` line of `get_task`, the unknown label hint, the tool lists in
  `internal/agent/host/env.go`.
- [x] 4. CLI: `fuda label` commands, label flags of `task create` and
  `task update`, labels in `task show` and `task list`.
- [x] 5. Docs: fuda-workflow skill, `README.md`, `docs/web-ui.md`, labels spec.
- [ ] 6. `make ci`, `make web-e2e`, verify-change, PR.
