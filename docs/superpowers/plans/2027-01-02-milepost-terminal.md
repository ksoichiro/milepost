# milepost terminal: implementation plan

Spec: `docs/superpowers/specs/2027-01-02-milepost-terminal-design.md`. Tests come
first in each task.

- [x] 1. Store: migration `00083_terminals.sql`, `internal/model/terminal.go`,
  `internal/store/terminal.go`. Create with the cap, token as a hash, start, end,
  end on revoke, prune. `terminal_test.go`.
- [x] 2. Hub: `internal/terminal/hub.go`. Output by offset, events by number and
  epoch, subscribers, last contact and last viewer. `hub_test.go`.
- [x] 3. Host: `internal/terminal/host`. PTY, ring buffer, poll and output loops,
  hang-up. Client calls in `internal/client/terminal.go`. Hidden command
  `milepost terminal host`. Tests with a real PTY.
- [x] 4. Manager: open in a session or project, local and remote, end before the
  worktree is removed, sweep. `internal/agent/terminal.go`.
- [x] 5. Runner: kind `terminal.open`, protocol 5, token at claim, second host set,
  `make compat`.
- [x] 6. API: owner and host routes, authentication, `auth_routes` tables, SSE.
  `make openapi`.
- [x] 7. Web: panel at shell level, screen loaded on first use, phone keys,
  buttons in the Agent toolbar, Rail, project menu and palette, service worker
  rule. Component tests.
- [x] 8. End to end: local, phone, runner.
- [x] 9. Docs: `docs/web-ui.md`, `SECURITY.md`. Status lines of the specs.
