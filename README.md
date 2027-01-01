# milepost

milepost is a personal issue tracker that you share with your AI agents. You
triage tasks, usually once a day, and AI agents (Claude Code or Codex) do most
of the writing: they register follow-up work, record progress and pull
requests, and can be started on a task from the web UI. Refine rewrites a
vague task into one an agent can pick up, and lists what you still have to
decide.

It is for one person who uses Claude Code or Codex on a subscription and wants
a tracker of their own that the agents read and write too. It is not a team
tool: there are no user accounts, and every write carries the name of the
person or agent that made it.

![The milepost web UI: a task list grouped by priority, with a task open in the detail pane](docs/images/web-task-detail.png)

<img src="docs/images/web-task-list-phone.png" alt="The same task list at phone width" width="240">

The screenshots show the demo data from `make seed`.

You need:

- A Mac that stays on. milepost is one Go binary that owns a SQLite database
  and serves a JSON API, a web UI, a CLI client and an MCP server, and it runs
  there as a login agent.
- Tailscale, to reach the web UI from your other devices over HTTPS. The
  server itself listens on localhost only.
- The Claude Code or Codex CLI, signed in on that Mac, for Refine, agent
  sessions and Ask. Tasks, the CLI and the MCP tools work without it. It can also
  be on another machine, see [Runners](#runners).

## Requirements

There are no prebuilt binaries: build milepost from source. The build needs:

- Go 1.26.10 or later
- Node.js 24
- pnpm (the version in `web/package.json`, for example through Corepack)

`.mise.toml` pins Go and Node, so `mise install` sets both up.

## Quickstart

Build and start the server in one terminal:

```sh
make build
./bin/milepost server run
```

For a throwaway trial, start it with `MILEPOST_DATA_DIR=$(mktemp -d)` so nothing
lands in your real data directory.

Environment variables start with `MILEPOST_`.

In another terminal:

```sh
./bin/milepost project create DEMO --name Demo
./bin/milepost task create -p DEMO "First task"
./bin/milepost task list -p DEMO
```

Run `./bin/milepost --help` and `--help` on any subcommand for the rest. The API
documentation is served at `http://127.0.0.1:3832/api/docs`.

To use it every day, install it and let it run on its own:
[deploy/README.md](deploy/README.md) covers `make install`
(`~/.local/bin/milepost`), starting the server at login with launchd, nightly
backups, HTTPS through Tailscale Serve and the server token that agent
sessions need.

## Features and configuration

- **Refine**: the Refine button in the task detail asks Claude to rewrite a vague task into a clear title and body. It runs `claude -p` on the server's machine, so it needs no API key.
- **Agent sessions**: start a Claude Code or Codex session on a task in its own git worktree, with a pull request, previews and Web Push notifications when it needs you.
- **Ask**: a chat with an agent about a project's tasks, plus "Ask about milepost" for questions about milepost itself.

The config keys and the details of each feature are in the [configuration reference](docs/configuration.md) (`milepost docs configuration`).

## Runners

By default everything runs on one Mac. You can also split it: the server keeps
the tasks, and other machines of yours, called runners, run Refine, Ask and agent
sessions with their own repositories and sign-ins. The server machine then needs
neither the agent CLIs nor the repositories, and tasks stay usable while the
runners are asleep. Work for a runner that is offline waits until it is back.
The server can then be a small Linux machine, see
[Server on a Linux VPS](deploy/README.md#server-on-a-linux-vps).

A runner connects to the server over your tailnet and opens no port. Set one up
with [Runner on another machine](deploy/README.md#runner-on-another-machine), and
read [SECURITY.md](SECURITY.md) first, because a runner trusts the server
completely.

## Export

```sh
./bin/milepost data export --format json --out milepost.json
./bin/milepost data export --format markdown --out ./export/
```

The Markdown export writes one directory per project with a `README.md` and
one file per task. Repeat `--project PREFIX` to export only some projects.
Re-running it overwrites the generated files and leaves other files alone.

An export needs free disk space of about the size of the JSON file in the data
directory of the server while it runs. So does an import.

## Web UI

The server serves the web UI on the same port, so `http://127.0.0.1:3832/` is
the app (behind Tailscale Serve, your `https://<machine>.<tailnet>.ts.net`).
From other devices the scheme must be `https://`: Tailscale Serve exposes
HTTPS only, and the server itself listens on localhost, so `http://` or the
Tailscale IP with the port does not reach it. It is a PWA: use "Install" in
the browser or "Add to Home Screen" on a phone.
`make seed` fills an empty server with demo data (`MILEPOST_URL` picks the server).

Keyboard shortcuts (`j`/`k`, `Cmd/Ctrl+K`, `?` and the rest) are listed in the
[Web UI guide](docs/web-ui.md#keyboard-shortcuts).

In Tasks, "AI search" finds tasks by a condition in plain words: the Refine AI
turns it into a filter and, when the filter cannot say everything, picks the
tasks itself with a reason for each. A search can be saved as a chip next to
the saved filters.

What each screen is for (Tasks, Milestones, Labels, Schedules, Branches with
its Merged view, Ask, Refine, Settings, Preferences) is in the
[Web UI guide](docs/web-ui.md).

## Previews

`make preview` starts a separate milepost server, with its own data, for the current git worktree
and prints a URL on a shared proxy (`:8443/<name>/`), so you can try a branch
next to production. See the "Previews" section of
[deploy/README.md](deploy/README.md) for setup.

## For AI agents

Install the Claude Code plugin to connect agents over MCP, with usage
instructions and a session hook included:

```sh
claude plugin marketplace add ksoichiro/milepost
claude plugin install milepost@milepost
```

For Codex, add the same marketplace and install the plugin:

```sh
codex plugin marketplace add ksoichiro/milepost
codex plugin add milepost@milepost
```

Tasks that agents register are written so refine is not needed. Clear, low
priority work that needs no owner decision (a test, a doc fix, a small bug
with a known cause) is registered as Todo so agent auto start can pick it up.
Anything the owner must decide stays in Backlog with its open points in the
body.

Agents read a project's labels with the MCP tool `list_labels` (or `milepost label
list`) and add or remove them with `update_task` (`add_labels`,
`remove_labels`) or `milepost task update --add-label`/`--remove-label`. They use
only labels that exist; the owner creates labels on the Labels page or with
`milepost label create`.

Agents can also answer questions about milepost itself, such as how to set a
config key, without the repository: the MCP tool `get_usage_docs` and the
`milepost docs` command return the documents embedded in the running binary
(`milepost docs readme`, `milepost docs configuration`, `milepost docs deploy`,
`milepost docs webui`).

See [deploy/README.md](deploy/README.md) for requirements, the manual
`claude mcp add` alternative and migration. See [AGENTS.md](AGENTS.md) if you
are working on milepost itself.

## Documents

- [Configuration reference](docs/configuration.md): Refine, agent sessions and Ask, with their config keys.
- [Web UI guide](docs/web-ui.md): what each screen is for, and the keyboard shortcuts.
- [Deploy guide](deploy/README.md): install, launchd, backups, Tailscale Serve,
  the server token, previews, remote update and the agent plugins.
- [Design spec](docs/superpowers/specs/2026-10-24-fuda-design.md): the
  original design and the decisions behind it.

The design of each later feature is in
[docs/superpowers/specs/](docs/superpowers/specs/) and its implementation plan
in [docs/superpowers/plans/](docs/superpowers/plans/), with the same name.
Their file names keep the project's former name, fuda.

## License

MIT
