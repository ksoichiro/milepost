# CLAUDE.md

@AGENTS.md

## Claude Code specifics

- Implement the plan with `superpowers:subagent-driven-development` or
  `superpowers:executing-plans`; both read
  `docs/superpowers/plans/2026-10-24-fuda-web.md` and tick its checkboxes.
- Before claiming a task is done, run `make ci` and quote the result
  (`superpowers:verification-before-completion`). While CI is off, also run
  `make web-e2e` (see "Pull requests and checks while CI is off" in `AGENTS.md`). A
  documentation-only branch skips both; `AGENTS.md` defines what counts and
  what to report instead.
- Design changes go through the spec first
  (`docs/superpowers/specs/2026-10-24-fuda-design.md`), then the plan,
  then the code. For a screen, command or operation, the spec says how the
  owner uses it (see "Rules" in `AGENTS.md`).
- Project permissions for `go`, `make`, `golangci-lint`, and `pnpm` are in
  `.claude/settings.json`; add new allow rules there, not in personal
  settings, when they are needed by every agent working on this repo.
