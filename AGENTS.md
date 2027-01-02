# AGENTS.md

Orientation for AI coding agents (Claude Code, Codex, others) working on
milepost. Keep this file short; details live in the linked documents.

## What milepost is

milepost is a personal, agent-first issue tracker: one Go binary that owns a
SQLite database and serves a JSON API, an embedded web UI, a CLI client,
and an MCP server. One human triages tasks in the morning; AI agents are
the main writers during the day. The server runs on an always-on machine (Mac
or Linux) behind Tailscale, and other machines can be registered as runners that
run the AI jobs and agent sessions for it (`milepost runner run`). It is
published as open source under the MIT license, so identifiers, comments, and
docs are in English.

## Read first

1. `docs/superpowers/specs/2026-10-24-fuda-design.md`: the design. What is
   being built and the decisions already made (sections 4.x). If the
   spec and the code disagree, the spec is right. If the spec should
   change, change the spec before the code.
2. `docs/superpowers/specs/2026-10-24-fuda-web-design.md`: the web UI
   design (slice 2). It refines sections 4.9 and 4.10 of the main design
   and wins where they differ.
3. `docs/superpowers/plans/2026-10-24-fuda-web.md`: the implementation
   plan for slice 2 (web UI). Tasks are checkboxes; work them in order,
   one commit per task. Slice 3 was built from
   `docs/superpowers/plans/2026-10-25-fuda-polish.md` and slice 1 from
   `docs/superpowers/plans/2026-10-24-fuda-core.md`, both kept for history.

## Status

Slices 1 to 3 (API, CLI, MCP, export; web UI; drag and drop, Markdown export)
are merged into `main`. There is no next slice: new work starts from a milepost
task. The "later" items in spec section 5 that are not built yet (webhook
delivery, semantic search, additional relation kinds) live
as backlog tasks in milepost, not in a plan here.

Every feature after that has a spec at
`docs/superpowers/specs/<date>-fuda-<name>-design.md` and a plan with the same
name in `docs/superpowers/plans/`. `ls docs/superpowers/specs/` lists them, and
`git log` and milepost show their state. Touch this file for a feature only when a
rule or the structure changes (Stack, Layout, Commands, Rules). Do not add a
paragraph per feature to Status: parallel PRs that do conflict on every merge.

## Stack

- Go 1.26.10 or later (pinned in `.mise.toml`), module `github.com/ksoichiro/milepost`.
- SQLite via `modernc.org/sqlite` (pure Go), goose migrations, chi +
  Huma v2 (OpenAPI generated from handlers), official MCP Go SDK, cobra.
- Web UI: React 19 + TypeScript + Vite in `web/`, embedded in the binary.

Exact versions are listed in the plan header. Do not downgrade them.

## Layout

```
cmd/milepost/    main
cmd/milepost-preview/ per-worktree preview servers and their proxy
internal/cli/    cobra commands (HTTP client only, never opens the DB)
internal/client/ typed HTTP client shared by CLI, MCP and tests
internal/server/ HTTP API (Huma), MCP endpoint, static files
internal/store/  SQLite, migrations, all business rules in transactions
internal/model/  domain types and request structs
internal/query/  filter language parser
internal/rank/   fractional-index ordering keys
internal/mcp/    MCP tools and resources (built over internal/client)
internal/preview/ preview state, ports, proxy and sweep
internal/agent/ agent sessions: manager, host process, stream parser, worktrees, gh
internal/push/ Web Push: VAPID, payload, quiet hours and sender
internal/binaries/ claude and codex detection (path, version) shared by Refine and agents
internal/datarestore/ database restore from a backup (offline, used by milepost data restore)
internal/updater/ remote update: state files, update steps, rollback, smoke test
internal/compat/ schemas of each runner protocol and the test that finds breaking changes
plugins/         Claude Code plugin (MCP server, hook, skill)
.claude-plugin/  plugin marketplace manifest
deploy/          launchd plist, tailscale serve notes
docs/            specs and plans
```

## Commands

```
make build   # bin/milepost (runs make web first)
make web     # build the web UI into internal/webui/dist
make test    # go test -race ./... with coverage, fails below the floor
make web-test # vitest with coverage, fails below the floors
make coverage-html # coverage.html from the profile of the last make test
make lint    # golangci-lint run
make seed    # demo data into an empty server (MILEPOST_URL, default :3832)
make web-e2e # build, then Playwright flows against a seeded throwaway server
make skew    # published older builds as runners of this server (network, gh)
make web-size # gzipped entry bundle budget (200000 bytes)
make compat  # update the schema snapshot of the current runner protocol
make preview # start or refresh this worktree's preview server, print its URL
make preview-stop # stop this worktree's preview server
make ci      # Go lint + test, web lint + test, openapi-check; same as GitHub Actions
pnpm --dir web dev                 # Vite on 127.0.0.1:5173, proxies /api and /mcp to :3832
./bin/milepost server run          # local server on 127.0.0.1:3832
MILEPOST_DATA_DIR=$(mktemp -d) ./bin/milepost server run   # throwaway database
```

`make ci`, `make test`, `make web-test`, and `make web-e2e` wait up to
10 minutes when the number of running test processes reaches the limit. The
default limit is 2; set `MILEPOST_TEST_MAX_RUNS` in the environment or on the make
command line to change it. Set `MILEPOST_SKIP_LOAD_CHECK=1` to bypass the guard.
Direct `go test` invocations are counted but do not invoke the guard themselves.
The process snapshot is advisory: simultaneous starts can pass the check together.

### Coverage

`make test` prints the Go statement coverage and `make web-test` prints the
Vitest coverage summary. Each fails, and so does `make ci`, when coverage is
below its floor. The floors are the measured values rounded down:

- Go: one number in `scripts/go-coverage-floor`. `scripts/check-go-coverage.py`
  computes the total from `coverage.out` and leaves out `cmd/`,
  `internal/cmd/`, and `internal/agent/stubclaude/`, which run as separate
  processes the profile never sees.
- web: `test.coverage.thresholds` in `web/vitest.config.ts` (statements,
  branches, functions, lines). The HTML report goes to `web/coverage/`.

Only raise a floor. When coverage goes up by a whole point, raise it to the
new value rounded down in the same commit (`make test` prints a hint for Go).
When a change lowers coverage below a floor, add tests. Never lower a floor
to get green: ask the owner instead.

## Rules

- Test first. Each plan task names its tests; write them, see them fail,
  implement, see them pass, commit. Never disable or weaken a failing
  test to get green; stop and report instead.
- Only `milepost server run` opens the SQLite file for normal work. Everything
  else talks HTTP. There are two exceptions. `milepost data restore` is an
  offline maintenance command that replaces the file while the server is
  stopped. The off-site backup (`scripts/offsite.py`, which runs
  Litestream) opens the file next to the running server to copy it, and never
  changes milepost's data. Do not add a second code path to the database.
- Business rules live in `internal/store` inside transactions; HTTP
  handlers only map requests and errors. `store.ErrNotFound`,
  `ErrConflict`, `ErrInvalid` map to 404, 409, 422.
- Task types are labels with no behavior. Status semantics come from the
  fixed `category`, never from the status name. Instructions that depend on
  the kind of work come from work kinds: server-wide label definitions that a
  project opts into (`docs/superpowers/specs/2026-11-13-fuda-work-kinds-design.md`),
  never from the task type.
- Runners, agent hosts, the CLI and the MCP server may be one runner protocol
  behind the server. Before you change something they exchange with it, read
  "Compatibility with older runners" in `CONTRIBUTING.md`. It says when to raise
  `RunnerProtocol` and how to remove a field. Never edit a file in
  `internal/compat/snapshots/` by hand to make the test pass.
- Every write carries an actor (`X-Milepost-Actor`). When you call the API as
  an agent, send your own name (for example `claude-code`).
- This repository is public. Never write details of the owner's real
  environment into it (files, commit messages, pull requests): the hosting
  provider, machine models and specs, host names, addresses, ports, or the
  exact size of the production data. Write the condition a design depends on
  instead ("Linux with about 1 GB of memory"), and use placeholders such as
  `my-vps` in examples.
- Commits: English, Conventional Commits (`feat(store): ...`,
  `fix(cli): ...`, `docs: ...`). Files end with a newline. Comments
  explain why, not what.
- Details of the owner's real environment (hosting provider, specs, host names,
  ports) are recorded in the owner's private repository, never in files, commit
  messages, or pull request titles and bodies here. The hooks in
  `scripts/githooks` stop listed terms (see "Private terms" in
  `CONTRIBUTING.md`). Never bypass them with `--no-verify`: remove the term, or
  ask the owner. They cannot see pull requests or unlisted descriptions, so
  check those yourself.
- On darwin/arm64, run race tests with Go 1.26.10 or later. Earlier 1.26
  patch releases can crash a forked child before `exec`.
- The owner's visual check comes after the merge, never before it. Only the
  owner's look is deferred: always run verify-change yourself, even when you
  expect its result line to be `skip`. Run it
  before you report a change to a screen, the API or the CLI as done, even
  though the owner will look again after the merge. The merge
  gate is the CI jobs (see "Pull requests and checks") and the verify-change
  result. Do not hold a pull request open to wait for the owner to look at it. A change that
  still needs the owner's eyes (`Verification: skip`, for example the installed
  PWA on a real phone, Web Push, IME or production data) stays In Progress after the merge,
  and the owner closes it once they have checked it, after `make deploy` when
  the check needs production. Do not move it to Done yourself.
- When the owner should try a change, run `make preview` in your worktree
  (`make preview TASK=<task ID>` when you work on a milepost task, so the
  preview shows the ID next to the worktree name; later runs keep it)
  and paste the printed URL into the chat twice: as a Markdown link and in
  a code block. Some chat clients cut a bare URL at the `:8443`
  port, which leaves it unclickable. Rerun it after further changes,
  there is no need to stop it: once the worktree is removed (an agent
  session finishing, say), the proxy removes its preview within a minute. Run it like the other make targets (outside
  the sandbox in Claude Code) so the server outlives the session and can
  write `~/.local/share/milepost-preview`. See `deploy/README.md` ("Previews").
- A design that adds or changes a screen, command or operation has a "How the
  owner uses it" section in its spec: when and why they use it, where they
  open it (Rail, palette, a button), each step and what it does and does not
  do, and what to do when done. Check it by reading as someone who has never
  seen the screen. The plan task for such a change also updates the matching
  section of `docs/web-ui.md`. A feature that works but is not clear to use
  is not done.
- Do not start the next plan task, commit, or push without being asked,
  unless the operator has explicitly delegated a run of tasks.

## Pull requests and checks

Work goes through one pull request per task, with `link_pull_request` to record
it on the milepost task. The jobs in `.github/workflows/ci.yml` (`go-lint`,
`go-test`, `web`, `e2e`, `skew`) run on every pull request and on pushes to `main`.
They are the quality gate for code.

- Locally, run only the tests for what you changed (`go test` of the packages
  you touched, `pnpm --dir web exec vitest run <files>`, the e2e spec of the
  flow you changed). Leave the full `make ci` and `make web-e2e` to the jobs:
  run them locally only to reproduce a job failure. Push, then look at the jobs
  before you merge (`gh pr checks`) and quote their result in the report.
  Merge only when all five have passed. They are not required
  checks in the branch protection (see the comment at the top of `ci.yml`), so
  GitHub does not stop the merge for you. Do not weaken this. When a job fails
  for a reason outside your change, register it as a task instead of merging
  past it.
- Exception: a documentation-only branch starts no jobs.
  Judge it by the whole diff against `main` (`git diff --name-only main...HEAD`),
  not the last commit. It counts as documentation-only when every changed file
  is under `docs/`, a `*.md` file at the repository root, `deploy/README.md`,
  `.github/ISSUE_TEMPLATE/`, or `.github/PULL_REQUEST_TEMPLATE.md`. Everything
  else (`plugins/milepost/**`, which is embedded in the binary,
  `.github/workflows/**`, `web/openapi.json`, `scripts/**`, plists) starts the
  jobs and needs them to pass. When you skip, say "documentation-only change,
  no checks run" in the report and list the changed files instead. The other
  rules (trailing newline, English, `docs:` commits) still apply. The
  definition lives in `model.DocPatterns` (`internal/model/changeclass.go`),
  which the gated auto-merge also uses. A Go test keeps `paths-ignore` in
  `.github/workflows/ci.yml` equal to it, so change both together and update
  the list above.
- Do not merge a branch that changes the files that tell agents what to do
  (`CLAUDE.md`, `AGENTS.md`, `.claude/**`, `**/SKILL.md`, `**/hooks/**`,
  `.codex/**`, or the project's "Agent instruction paths"). Ask the owner and
  stop. The `milepost agent guard` hook denies the merge, and "Merge" in the web UI
  asks for a confirmation.
- Dependabot keeps opening weekly update PRs. The CI jobs run on them too.
  Merge one only after its jobs have passed, or close it.
  Auto-merge never takes them: a pull request not created by the account gh is
  signed in as is left to the owner (gate 9 of the gated auto-merge design), and
  `milepost agent guard` stops an agent's `gh pr merge` of one.

## Decisions not to reopen

These were settled in the design conversation; see the spec for the
reasoning.

- Single process owns SQLite; CLI and MCP are HTTP clients.
- Priority label (P0 to P3) and manual rank are separate concepts.
- Parent/child tree is separate from the undirected `related` link.
- The task list is flat (one row per task); children appear in the
  detail view.
- Tracker IDs are never written into the repositories milepost tracks; agents
  record commit SHAs as comments and PRs with `link_pull_request` on the
  task instead.
- TLS is terminated by `tailscale serve`; the server binds to localhost.
