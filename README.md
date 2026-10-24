# fuda

fuda is a personal, agent-first issue tracker. It is one Go binary that owns a
SQLite database and serves a JSON API, a CLI client and an MCP server. One
person triages tasks and AI agents do most of the writing. It is meant to run
on an always-on Mac behind Tailscale.

Status: slice 1 is done (API, CLI and MCP). The web UI comes next.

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

## For AI agents

See [deploy/README.md](deploy/README.md) to connect Claude Code over MCP and
for the instruction block to paste into other repositories. See
[AGENTS.md](AGENTS.md) if you are working on fuda itself.

## Documents

- [Design spec](docs/superpowers/specs/2026-10-24-fuda-design.md)
- [Slice 1 plan](docs/superpowers/plans/2026-10-24-fuda-core.md)

## License

MIT
