# Bulk agent start plan

Spec: `docs/superpowers/specs/2026-12-07-fuda-bulk-agent-start-design.md`.

- [x] Web: move the backend, model, effort and mode state of `StartAgentDialog`
  into a shared hook (`useAgentChoices`), with the existing dialog tests as the
  guard.
- [x] Web: `BulkStartDialog` (list, K of M, waiting count, per-task prompt, one
  start per task, named failures) with tests, and `planBulkStart` for the free
  slots.
- [x] Web: "Start agents" in `BulkBar`, `Shift+A` with two or more ticked rows in
  `TaskListPage`, the block reasons of a single start. Tests for both.
- [x] Docs: "Bulk edit" and the AI search part of `docs/web-ui.md`, and the
  `Shift+A` row of the README key list.
- [x] e2e: one flow in `web/e2e` that ticks two rows and starts agents.
