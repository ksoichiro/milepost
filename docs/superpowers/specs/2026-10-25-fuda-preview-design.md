# fuda previews: per-worktree verification servers next to production

Date: 2026-10-25. Refines section 4.2 (Deployment, TLS and remote access)
of `2026-10-24-fuda-design.md` and section 4.10 of the web design where
they touch the base path and the service worker.

## 1. Intent

Production fuda and the builds being verified currently share one port
(`127.0.0.1:3832`) and one URL (`https://<machine>.<tailnet>.ts.net/`).
That works only while nothing else runs. Soon the owner will keep using
production fuda all day while agents finish work in worktrees, and the
owner wants to open a branch's build from the phone or the laptop, try
it, and decide whether the work is done.

The painful case is the owner verifying by hand, not agents running
tests. Agents already have isolated Playwright servers (`web/e2e`). The
owner gets the URL from the agent in chat, so the URL does not have to
be memorable. It has to open reliably and must never be mistaken for
production.

Verification often happens before a pull request exists, so previews
are keyed by worktree, not by PR number.

## 2. Goals, non-goals, anti-goals

### Goals

- Any number of worktrees can each run a preview server while production
  keeps running, on the same machine.
- One command in a worktree (`make preview`) builds the branch, starts
  its server with its own data, and prints the URL to hand to the owner.
- Every preview is reachable over the tailnet with HTTPS (service worker
  and PWA need a secure context) at
  `https://<machine>.<tailnet>.ts.net:8443/<name>/`.
- Tailscale is configured once. Adding or removing a preview never
  touches Tailscale.
- A preview survives the agent session that started it and stays until
  its worktree is deleted. It is then cleaned up without anyone asking.
- Production configuration, data, port, and URL stay exactly as they
  are.

### Non-goals

- Restarting previews automatically after a reboot. Rerunning
  `make preview` in the worktree brings one back with its data.
- Copying production data into a preview. Previews start from the demo
  seed. An import option can come later.
- Previews of the Vite dev server (HMR). A preview runs the built binary.
- Posting the URL to GitHub or anywhere outside the chat.
- Running previews on another machine. (Superseded by
  [remote runner](2026-12-27-milepost-remote-runner-design.md), section 7.6: each
  runner machine serves its own previews at its own Tailscale address.)

### Anti-goals

- A preview that reads or writes the production database, or shares its
  service worker, caches, or localStorage with production.
- Production behavior that depends on whether previews exist.
- A port per preview exposed through Tailscale, or a manual Tailscale
  step per preview.

## 3. Constraints

- Tailscale Serve terminates TLS and proxies to localhost. It cannot
  route `/<name>/` to a different process per name without a separate
  `tailscale serve --set-path` call for each, which is excluded above.
- The web UI, router, manifest, service worker, and icons all assume
  the app lives at `/` today (`web/vite.config.ts`, `web/src/pwa.ts`,
  `web/src/api/client.ts`, `internal/server/static.go`).
- Two previews share one origin (`:8443`), so they share localStorage
  and CacheStorage with each other. They must not step on each other.
- Only `fuda server run` opens a SQLite file (AGENTS.md). A preview is
  just another `fuda server run` with its own data directory, so this
  rule holds.
- fuda may be published as open source. Preview tooling is for
  developing fuda and must stay out of the `fuda` command.

## 4. Decisions

### 4.1 Topology

```
phone / laptop
  │ https://<machine>.<tailnet>.ts.net/        → tailscale serve :443  → 127.0.0.1:3832  production (unchanged)
  │ https://<machine>.<tailnet>.ts.net:8443/…  → tailscale serve :8443 → 127.0.0.1:3833  fuda-preview proxy
                                                                           ├─ /<name-a>/ → 127.0.0.1:<port-a>  fuda server run (worktree a)
                                                                           └─ /<name-b>/ → 127.0.0.1:<port-b>  fuda server run (worktree b)
```

- Production keeps `:443` and base path `/`. Previews get a separate
  origin (`:8443`), so production's service worker, CacheStorage, and
  localStorage never see a preview. This is the reason for the second
  port. Nothing in the production build has to know about previews.
- A single proxy process (`fuda-preview proxy`) listens on
  `127.0.0.1:3833` and is registered once with
  `tailscale serve --bg --https=8443 http://127.0.0.1:3833`.
- Each preview is a normal `fuda server run` on a localhost port chosen
  by `fuda-preview start`, with base path `/<name>/`. Preview ports are
  never exposed to Tailscale.
- Agent hosts outlive the server, and a restart picks a new port. So
  `fuda-preview start` sets `FUDA_AGENT_HOST_URL` to the proxy URL
  (`http://127.0.0.1:3833/<name>`), and hosts keep reaching the new server
  through the proxy instead of the old port.

### 4.2 Base path in fuda (product feature)

fuda gains a base path setting: `base_path` in `config.toml`,
`FUDA_BASE_PATH` in the environment, `--base-path` on `server run`.
Default `/`, so production is unchanged. This is a product feature, not
preview tooling. It also lets anyone run fuda under a reverse proxy
subpath.

With base path `/x/`:

- The server serves everything under `/x/`: the API at `/x/api/...`,
  MCP at `/x/mcp`, docs at `/x/api/docs`, static files and the SPA
  fallback under `/x/`. Requests outside `/x/` get 404. The proxy
  forwards the path unchanged (no prefix stripping), so a preview can
  also be opened directly at `http://127.0.0.1:<port>/x/`.
- One web build works under any base path, chosen at run time. The
  build must not bake in a path. The server injects the base path into
  `index.html` when serving it (for example a `<base href>`, plus
  whatever the app reads at startup). Assets, the manifest, icons, and
  `sw.js` are referenced relative to that base.
- The web app derives everything from the base: API base URL, router
  `basepath`, service worker registration URL and scope (`/x/`),
  manifest `start_url` and `scope`, the workbox `navigateFallback` and
  its denylist, and the runtime-caching URL pattern for `/x/api/v1/`.
- localStorage keys are namespaced by base path, except that base `/`
  keeps today's keys (`milepost.preferences.v1`, `milepost.lastVisited.*`,
  `milepost.listState.*`) so production users lose nothing. Two previews on
  `:8443` therefore keep separate preferences and last-visited state.
- The CLI and the internal client already prefix every request with the
  configured URL, so `FUDA_URL=http://127.0.0.1:<port>/x` works. Tests
  must prove it.

### 4.3 Names

- The preview name is the base name of the worktree root directory
  (`git rev-parse --show-toplevel`), lowercased, with every run of
  characters outside `[a-z0-9-]` replaced by `-`, trimmed of leading and
  trailing `-`. The owner chose the directory name over the branch name:
  it is short and matches the name Paseo shows for the worktree.
- Example: the worktree `~/.paseo/worktrees/<id>/wrathful-seal` (branch
  `design-separate-verification-env`) gets
  `https://<machine>.<tailnet>.ts.net:8443/wrathful-seal/`. The main
  checkout `~/src/.../fuda` gets `/fuda/`.
- If two worktrees map to the same name, `start` refuses and says which
  worktree holds it.

### 4.4 Registry and data

All preview state lives under one directory,
`$XDG_DATA_HOME/milepost-preview/` (default
`~/.local/share/milepost-preview/`), one subdirectory per name. While only
the directory of the old name `fuda-preview/` exists, it stays in use, so
previews started before the rename keep showing until the owner moves it:

```
origin           optional, one line: the public origin (see 4.7)
<name>/
  preview.json   name, worktree path, port, pid, started_at, commit, task
  data/          FUDA_DATA_DIR of that preview
  config/        empty XDG_CONFIG_HOME for that preview (see 4.5)
  server.log
```

The proxy reads this directory. There is no other shared state, and no
preview state lives inside the worktree, so a worktree can be deleted
with `git worktree remove` without leaving a running server behind (see
4.6).

### 4.5 Commands

A separate program, `cmd/fuda-preview`, not part of the `fuda` binary.

- `fuda-preview start` (run from a worktree, `make preview` wraps it
  together with `make build`):
  1. Resolves the name and the worktree root.
  2. Stops this name's previous server if one is running. Data is kept,
     so rerunning after a change keeps what the owner entered.
     `--reset` deletes the data first.
  3. Starts the worktree's `bin/fuda server run` detached from the
     calling session (new session, stdio to `server.log`), with
     `FUDA_LISTEN=127.0.0.1:<free port>`, `FUDA_DATA_DIR=<name>/data`,
     `FUDA_BASE_PATH=/<name>/`, `FUDA_INSTANCE_LABEL=<name>`, and no
     token. `XDG_CONFIG_HOME` points at the empty `<name>/config/` so the
     production `config.toml` (token, listen address, data dir) never
     applies to a preview. Empty environment variables cannot override
     values from that file.
  4. Waits for the health endpoint, then runs `scripts/seed.sh` against
     it when the data directory was new.
  5. Writes `preview.json` and prints the URL on its own line, built
     from the configured public origin (see 4.7). If the origin is not
     configured it prints the localhost URL and says how to set it.
- `fuda-preview stop [name]`: stops the server and keeps its data.
  `--purge` also deletes the directory. `make preview-stop` wraps it.
- `fuda-preview list`: name, task (`-` when none), running or stopped,
  worktree, URL.
- `fuda-preview proxy`: the long-running router (4.6).

### 4.6 Proxy

- Routes `/<name>/...` to the port in `<name>/preview.json`, keeping
  the path. `/<name>` without the trailing slash redirects to
  `/<name>/`.
- When the preview is registered but its process is gone (after a
  reboot, say), answers with a short HTML page: "preview `<name>` is
  stopped, run `make preview` in `<worktree>`". Not a bare 502.
  A device that already installed that preview's service worker gets
  the cached app shell instead and shows the app's usual offline state.
  That is accepted. The list page at `/` is outside every preview's
  scope and always shows the real state. (Decided after the builder
  check, no extra app logic for this case.)
- `/` lists the registered previews with their worktree, commit, state,
  and a link. This page is the fallback when a chat link is lost.
- Every minute it removes previews whose worktree no longer exists: stop
  the process if alive, then delete the directory. A worktree counts as
  gone once its `.git` is gone, not only its directory, because a tool
  may write into the old path after the worktree is removed (a
  session-end hook logging under its cwd) and leave a bare directory
  behind. `start` uses the same test when another worktree holds the
  name. (Found when a Paseo archive left such a directory and the
  preview stayed.)
- Runs under launchd like production. The repository ships
  `deploy/launchd/com.ksoichiro.fuda-preview.plist` and the
  `tailscale serve --https=8443` line in `deploy/README.md`.
- The proxy is installed from `main` (`go install ./cmd/fuda-preview`).
  `start` may run from an older or newer branch, so `preview.json`
  stays a small, additive format.

### 4.7 Telling production and previews apart

- The public origin for previews is set once, either in the
  environment (`FUDA_PREVIEW_ORIGIN`, e.g.
  `https://<machine>.<tailnet>.ts.net:8443`) or in the `origin` file of
  the state directory. The environment wins.
- fuda gains an instance label setting (`instance_label`,
  `FUDA_INSTANCE_LABEL`, empty by default). When set, the web UI shows
  it in the rail and the document title. `fuda-preview start` sets it to
  the preview name, so a preview tab on the phone cannot pass for
  production. It is separate from the base path because a user who runs
  fuda for real under a subpath should not see a preview marker.
  (Builder check: derived from the base path in the first draft.)

### 4.8 Task ID

The owner thinks of work by its fuda task ID, not by the worktree name,
so a preview can carry the ID of the task it was started for.

- `fuda-preview start --task <ID>` (`make preview TASK=<ID>`) records it
  as `task` in `preview.json`. The ID must look like a fuda display ID
  (`[A-Z][A-Z0-9]{1,9}-<number>`). It comes from the agent, which knows
  the task from its session. The branch name is not used, because the
  branch is pushed and tracker IDs stay out of the repository.
- Without `--task`, `start` keeps the task of the previous entry for the
  same worktree, so a rerun after a change does not lose it.
  `--task ""` clears it.
- Where a task is set, it is shown next to the name as
  `<task> · <name>`: the instance label (rail badge and document
  title), the proxy's list page, and its stopped page. Without a task
  everything shows the name alone, as before.

### 4.9 Sandbox

Agents run `make preview` outside Claude Code's sandbox, as every go and
make command in this repository already must. The started server therefore
inherits no sandbox, needs no write rule for the state directory (4.4), and
outlives the agent session. If `make` ever runs sandboxed, a write rule for
the state directory is needed then.

### 4.10 Agent workflow

AGENTS.md documents: run `make preview` in the worktree when the owner
should try the change (with `TASK=<ID>` when the work is a fuda task), and paste the printed URL into the chat. Rerun it
after further changes. No need to stop it afterwards: archiving the
workspace in Paseo removes the worktree, and the proxy then removes the
preview within a minute (4.6).

## 5. Verification

- Go tests: base path routing (API, MCP, static, SPA fallback, 404
  outside the base), `index.html` injection, client and CLI against a
  prefixed URL, name sanitization, registry read and write, proxy
  routing, stopped page, cleanup of a deleted worktree.
- Web unit tests: base derived at startup, namespaced storage keys with
  base `/` keeping today's keys.
- Playwright: the existing flows keep running at `/`, and at least one
  flow runs against a server started with a non-root base path,
  including service worker registration.
- Manual, by the owner: production and two previews open side by side
  on the phone, each keeps its own data and preferences, production is
  unaffected.

## 6. Left to the builder

- How the base path reaches the app (`<base href>`, a global, a meta
  tag) and how the service worker learns its scope at run time.
- Whether the Vite build uses `base: "./"` or another way to keep one
  build path-independent.
- How `start` picks a free port and detaches the process on macOS.
- Whether previews share the `fuda-api` runtime cache name or get one
  per scope. Entries are keyed by full URL, so sharing is safe, only
  the entry limit is shared.
- Exact wording and layout of the proxy's list and stopped pages.
