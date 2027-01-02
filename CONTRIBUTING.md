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
(`go-lint`, `go-test`, `web`, `e2e`, `skew`). Locally, the same checks are:

```sh
make ci        # Go lint and test, web lint and test, openapi-check
make web-e2e   # Playwright flows against a seeded throwaway server
make skew      # published older builds as runners of this server (needs a signed-in gh)
```

The jobs run on every pull request. A change that touches only documentation
(`docs/`, `*.md` at the repository root, `deploy/README.md`, the issue
templates, or the pull request template) starts no jobs and does not need the
local checks either. See "Pull requests and checks" in [AGENTS.md](AGENTS.md).

## Private terms

This repository is public, so details of the owner's real environment (host
names, ports and so on) must not get into it. Git hooks in `scripts/githooks`
compare your changes with a list of terms that is kept outside the repository.
Without a list they let everything pass, so as an outside contributor you can
skip this section.

Turn the hooks on once per clone. The setting also covers its worktrees. The
hooks need `python3` and Git 2.35 or later.

```sh
git config core.hooksPath scripts/githooks
```

Put the terms in `~/.config/milepost/private-terms`, one per line. Empty lines
and lines that start with `#` are ignored. To keep the list somewhere else:

```sh
git config milepost.privateTermsFile ~/path/to/private-terms
```

| Hook | What it checks |
| --- | --- |
| `pre-commit` | Added lines and the names of new files |
| `commit-msg` | The commit message |
| `pre-push` | The same things in every commit the remote does not have yet |

Upper and lower case are treated as the same. A term matches inside a longer
word too, except for a term of digits only, which has to stand alone. On a match
the hook stops and prints the file and line, and which line of the list
matched. It does not print the term. Remove the term and try again. When
`pre-push` stops, the term is in a commit you already made, so amend or rebase
that commit. Do not use `--no-verify`.

The hooks do not see binary files, branch and tag names, pull request titles and
bodies, or descriptions without a listed term, such as the memory size of a
machine. Check those yourself.

## Compatibility with older runners

The server is updated first. Runners, agent hosts, the CLI and the MCP server
follow later, so the server has to work with programs of its own runner protocol
(`RunnerProtocol` in `internal/model/runner.go`, N below) and of the one before.

`internal/compat/snapshots/` holds the schemas of what these programs exchange
with the server, one file per protocol: the API operations that `internal/client`
calls, and the payload and result of every kind of runner job. `go test
./internal/compat` compares today's definitions with both files. It fails for a
removed operation, field or accepted value, a new required request field, and a
changed type. It cannot see a changed meaning.

The `skew` job (`make skew`) finds some of that. It runs the last published build
of protocol N-1 and the first one of N as runners of the new server. Each
registers, does one AI job and takes one session from start to finish. The log
names a build that it skips because it cannot exist: none was published before
protocol 4, and in the change that raises the protocol there is none of N yet. Any
other build that is missing fails the job. Look for the rest in review.

When the test says that the snapshot is out of date, run `make compat` and commit
the file. When it reports a break, `make compat` refuses to write. Do not edit
the file by hand to get past it.

### When to raise the protocol

| Change | Raise it |
| --- | --- |
| New optional field in an answer or a job's payload, and the old behavior is fine without it | No |
| New field in a request | No, but the server must first say that it accepts it (as `accepts_load` does), because an older server refuses unknown fields |
| New header | No |
| New kind of job | Yes, with its `MinProtocol` |
| New value of an enum in a job's payload | Yes, and send it only to runners of the new protocol |
| New field the runner must understand to do the job right | Yes |
| Field removed or renamed, or its meaning changed | Yes, in two steps |

To raise it, add one to `RunnerProtocol` and run `make compat`. It writes the
file of the new protocol and deletes the one that is no longer supported. Never
raise it by more than one between two published builds: the runners in use would
get no jobs, and the `skew` job fails.

Several changes can share one raise as long as no build with the new number has
been published. Until then you may delete the file of the new protocol and write
it again. After that the file only grows.

A new kind of job also needs its Go types in `JobTypes` of the package that runs
it. The test fails until it has them.

### Removing or renaming a field

This takes two protocols:

1. In the change that raises the protocol to N, add the new form and keep serving
   the old one. Mark the old field with the struct tag `deprecated:"true"`, and
   make sure programs of protocol N no longer use it. `make compat` leaves it
   out of the snapshot of N. The mark has to come with the raise: programs of a
   protocol that is already in use rely on the field.
2. When the protocol is raised to N+1, remove the old form.

An operation needs no mark. Stop calling it from `internal/client` in the change
that raises to N, and remove it with N+1. A single value of an enum cannot be
marked. Replace the field that holds it.

### What never changes

Runners of any age update themselves through the heartbeat. Its address, method,
login and required fields, and the address of a job's result, stay as they are in
protocol 4 even when the protocol is raised. The heartbeat never gets another
required field. `internal/server/update_contract_test.go` holds this. If it ever
has to change, serve the old form beside the new one.

## Dependency updates

Dependabot opens weekly update pull requests for Go modules, GitHub Actions and
the web packages (`.github/dependabot.yml`). They are never merged
automatically. The owner merges each one after its CI jobs have passed.
