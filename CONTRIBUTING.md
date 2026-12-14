# Contributing to milepost

Thanks for your interest. milepost is a personal tool that one person builds
and runs for their own work. Issues and pull requests are welcome, but the
project follows the owner's needs first, so a change that works well may still
be declined if it does not fit how the tool is meant to be used.

By taking part you agree to follow the [Code of Conduct](CODE_OF_CONDUCT.md).
Report security problems as described in [SECURITY.md](SECURITY.md), not in a
public issue.

## Issues

Open an issue for a bug or a proposal. Use the templates: a bug report needs
the steps to reproduce it, what you expected, and what happened.

## Pull requests

For anything larger than a small fix, open an issue first so we can agree on
the approach before you write the code. Keep one change per pull request.

The working rules live in [AGENTS.md](AGENTS.md), which both human and AI
contributors follow. If this file and `AGENTS.md` disagree, `AGENTS.md` wins.
The main points:

- **Design first for larger changes.** The design lives in
  `docs/superpowers/specs/`. A change to the design goes into the spec before
  the code.
- **Test first.** Write the test, see it fail, implement, see it pass. Never
  disable or weaken a failing test to get green.
- **Coverage floors only go up.** Go's floor is in `scripts/go-coverage-floor`
  and the web floors are in `web/vitest.config.ts`. When your change lowers
  coverage below a floor, add tests.
- **Commits** are in English and use
  [Conventional Commits](https://www.conventionalcommits.org/):
  `feat(store): ...`, `fix(cli): ...`, `docs: ...`.
- **Code comments** are in English and explain why, not what.
- **Files end with a newline.**

## Toolchain

- Go 1.26.10 or later (pinned in `.mise.toml`).
- Node 24 and pnpm for the web UI in `web/`.

`make build` builds `bin/milepost` with the web UI embedded. See "Commands" in
[AGENTS.md](AGENTS.md) for the other targets.

## Checks

The pull request has to pass the jobs in `.github/workflows/ci.yml`
(`go-lint`, `go-test`, `web`, `e2e`). Locally, the same checks are:

```sh
make ci        # Go lint and test, web lint and test, openapi-check
make web-e2e   # Playwright flows against a seeded throwaway server
```

While GitHub Actions does not run on pull requests, run both locally and paste
their results into the pull request. A change that touches only documentation
(`docs/`, `*.md` at the repository root, `deploy/README.md`, the issue
templates, or the pull request template) does not need
them. See "Pull requests and checks while CI is off" in [AGENTS.md](AGENTS.md).

## Dependency updates

Dependabot opens weekly update pull requests for Go modules, GitHub Actions and
the web packages (`.github/dependabot.yml`). They are never merged
automatically. The owner runs the checks above on each one before merging it.
