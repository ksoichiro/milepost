# fuda

fuda is a personal, agent-first issue tracker. It is one Go binary that owns a
SQLite database and serves a JSON API, a CLI client and an MCP server. One
person triages tasks and AI agents do most of the writing. It is meant to run
on an always-on Mac behind Tailscale.

Status: slices 1 and 2 are done (API, CLI, MCP and the web UI).

## Quickstart

Build and start the server in one terminal:

```sh
make build
./bin/fuda server run
```

For a throwaway trial, start it with `FUDA_DATA_DIR=$(mktemp -d)` so nothing
lands in your real data directory.

In another terminal:

```sh
./bin/fuda project create DEMO --name Demo
./bin/fuda task create -p DEMO "First task"
./bin/fuda task list -p DEMO
```

Run `./bin/fuda --help` and `--help` on any subcommand for the rest. The API
documentation is served at `http://127.0.0.1:3832/api/docs`.

## Export

```sh
./bin/fuda data export --format json --out fuda.json
./bin/fuda data export --format markdown --out ./export/
```

The Markdown export writes one directory per project with a `README.md` and
one file per task. Repeat `--project PREFIX` to export only some projects.
Re-running it overwrites the generated files and leaves other files alone.

## Web UI

The server serves the web UI on the same port, so `http://127.0.0.1:3832/` is
the app (behind Tailscale Serve, your `https://<machine>.<tailnet>.ts.net`).
From other devices the scheme must be `https://`: Tailscale Serve exposes
HTTPS only, and the server itself listens on localhost, so `http://` or the
Tailscale IP with the port does not reach it. It is a PWA: use "Install" in
the browser or "Add to Home Screen" on a phone.
`make seed` fills an empty server with demo data (`FUDA_URL` picks the server).

| Key | Action |
| --- | --- |
| `j` / `k` | Next / previous task |
| `Enter` / `Esc` | Open / close the detail |
| `c` | Create a task in the current group |
| `p`, `s`, `t`, `m`, `e` | Edit priority, status, type, milestone, title |
| `h` | Show or hide finished tasks |
| `/` | Focus the filter |
| `y` / `Shift+Y` | Copy the task ID / launch text |
| Drag a row | Reorder, or drop into another group to change its priority, status, or milestone |

## Previews

`make preview` starts a separate fuda server, with its own data, for the current git worktree
and prints a URL on a shared proxy (`:8443/<name>/`), so you can try a branch
next to production. See the "Previews" section of
[deploy/README.md](deploy/README.md) for setup.

## For AI agents

See [deploy/README.md](deploy/README.md) to connect Claude Code over MCP and
for the instruction block to paste into other repositories. See
[AGENTS.md](AGENTS.md) if you are working on fuda itself.

## Documents

- [Design spec](docs/superpowers/specs/2026-10-24-fuda-design.md)
- [Slice 1 plan](docs/superpowers/plans/2026-10-24-fuda-core.md)
- [Web UI design](docs/superpowers/specs/2026-10-24-fuda-web-design.md)
- [Slice 2 plan](docs/superpowers/plans/2026-10-24-fuda-web.md)
- [Polish design](docs/superpowers/specs/2026-10-25-fuda-polish-design.md)
- [Slice 3 plan](docs/superpowers/plans/2026-10-25-fuda-polish.md)

## License

MIT
