# Worktree disk screen plan

Spec: `docs/superpowers/specs/2026-12-19-fuda-worktree-disk-design.md`.

- [ ] 1. `Manager.StopHost` and `POST /api/v1/agent-sessions/{sid}/stop` (tests: idle stops and keeps the worktree, non idle is 409).
- [ ] 2. `Worktrees.List`, `IgnoredSize`, and `Manager.WorktreeDisk` (tests: sizes, dirty, session match, unregistered dirs, sort).
- [ ] 3. `Manager.CleanWorktreeNow` and `RemoveWorktree` (tests: running refused, idle stopped then cleaned, no session cleaned, dirty refused, unregistered only when empty, path outside the listing refused).
- [ ] 4. HTTP: `GET /api/v1/worktrees`, `POST /api/v1/worktrees/clean`, `POST /api/v1/worktrees/remove`; regenerate `web/openapi.json` and `schema.d.ts`.
- [ ] 5. Web: `/disk` route, `DiskScreen`, Rail item, palette command, tests, e2e spec.
- [ ] 6. `docs/web-ui.md`: Disk section and the Page layout list.
