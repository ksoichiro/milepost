# CLAUDE.md

@AGENTS.md

## Claude Code specifics

- Implement the plan with `superpowers:subagent-driven-development` or
  `superpowers:executing-plans`; both read
  `docs/superpowers/plans/2026-10-24-fuda-web.md` and tick its checkboxes.
- Before claiming a task is done, quote the result of the CI jobs on the pull
  request (`superpowers:verification-before-completion`). Locally, run only the
  tests for what you changed; `make ci` and `make web-e2e` run in CI (see "Pull
  requests and checks" in `AGENTS.md`). A documentation-only branch starts no
  jobs; `AGENTS.md` defines what counts and what to report instead.
- Design changes go through the spec first
  (`docs/superpowers/specs/2026-10-24-fuda-design.md`), then the plan,
  then the code. For a screen, command or operation, the spec says how the
  owner uses it (see "Rules" in `AGENTS.md`).
- Project permissions for `go`, `make`, `golangci-lint`, and `pnpm` are in
  `.claude/settings.json`; add new allow rules there, not in personal
  settings, when they are needed by every agent working on this repo.
