# fuda previews Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Let any number of worktrees each run a preview fuda server next to production, reachable at `https://<machine>.<tailnet>.ts.net:8443/<name>/`, started with one `make preview` and cleaned up when the worktree disappears.

**Architecture:** Two halves. Product side, fuda learns a run-time base path and an instance label: the server strips the base prefix in front of its existing router and injects both values into `index.html`, and one path-independent web build reads them from `<meta>` tags. Tooling side, a separate `cmd/fuda-preview` binary over a new `internal/preview` package keeps a file registry under `~/.local/share/fuda-preview/`, starts detached `bin/fuda server run` processes, and runs a reverse proxy on `127.0.0.1:3833` that Tailscale Serve exposes once on `:8443`.

**Tech Stack:** Go 1.26 and the existing stack (chi, Huma v2.39.1, cobra, `net/http/httputil`). Web stack and pins unchanged (see `docs/superpowers/plans/2026-10-24-fuda-web.md` header). No new dependency.

**Spec:** `docs/superpowers/specs/2026-10-25-fuda-preview-design.md` (all sections). It refines `docs/superpowers/specs/2026-10-24-fuda-design.md` 4.2 and `docs/superpowers/specs/2026-10-24-fuda-web-design.md` 4.10.

## Global Constraints

- Production stays byte-for-byte equivalent in behavior: base path `/`, no instance label, today's localStorage keys, today's URLs. Every existing Go, web unit, and e2e test passes unchanged.
- Base path setting: `base_path` (config.toml), `FUDA_BASE_PATH`, `--base-path`. Normalized form always starts and ends with `/`. Default `/`.
- Instance label setting: `instance_label`, `FUDA_INSTANCE_LABEL`, `--instance-label`. Default empty.
- `index.html` injection, inserted right after the first `<head>` (prepended if there is none): `<base href="{base}">`, `<meta name="fuda-base" content="{base}">`, and only when the label is non-empty `<meta name="fuda-instance" content="{html-escaped label}">`.
- Namespaced storage key: `name` when base is `/`, otherwise `` `${name}@${base}` `` (e.g. `fuda.preferences.v1@/wrathful-seal/`).
- Preview name: base name of `git rev-parse --show-toplevel`, lowercased, runs of `[^a-z0-9-]` replaced by `-`, leading and trailing `-` trimmed. Empty result is an error.
- Registry root: `$XDG_DATA_HOME/fuda-preview`, default `~/.local/share/fuda-preview`. Per name: `preview.json`, `data/`, `config/`, `server.log`. Optional root file `origin`.
- Public origin: `FUDA_PREVIEW_ORIGIN`, else the trimmed first line of `<root>/origin`, else none (print `http://127.0.0.1:<port>/<name>/` and a hint).
- Proxy listens on `127.0.0.1:3833`. Tailscale: `tailscale serve --bg --https=8443 http://127.0.0.1:3833`. Sweep interval 1 minute.
- Preview server env: `FUDA_LISTEN=127.0.0.1:<free port>`, `FUDA_DATA_DIR=<name>/data`, `FUDA_BASE_PATH=/<name>/`, `FUDA_INSTANCE_LABEL=<name>`, `XDG_CONFIG_HOME=<name>/config`, `FUDA_TOKEN` removed from the environment.
- `fuda-preview` never becomes a subcommand of `fuda`. Only `fuda server run` opens SQLite.
- English identifiers, comments, UI copy, commits (Conventional Commits, scopes `config`, `server`, `cli`, `web`, `preview`, `deploy`, `docs`). Files end with a newline. No em dashes or semicolons in docs prose.

## Review Focus

1. A deep link reloaded under a base path (`/pv/p/MOD/tasks/MOD-3`) must return the injected `index.html` and load its assets from `/pv/assets/` (Task 6, `basepath.spec.ts` `deepLinkReloads`).
2. A preview server asked for a path outside its base (`/api/v1/health`) must answer 404, never the API (Task 1, `TestBasePathRejectsOutsidePaths`).
3. `/pv` without the trailing slash and with a query must redirect to `/pv/?q` (Task 1, `TestBasePathRedirectsBareBase`).
4. Rerunning `make preview` while the old server runs must stop it, keep the data, and register the new pid (Task 8, `TestStartRestartKeepsData`).
5. A worktree deleted while its preview runs must have the process stopped and the directory removed by the next sweep, and a dead process must get the stopped page, not a 502 (Task 9, `TestSweepRemovesDeletedWorktree`, `TestProxyStoppedPage`).

---

## File structure

Product (Go):

- `internal/config/config.go`: `BasePath`, `InstanceLabel` fields, env vars, `NormalizeBasePath`.
- `internal/cli/server.go`: `--base-path`, `--instance-label` flags, pass to `server.Options`.
- `internal/server/server.go`: `Options.BasePath`, `Options.InstanceLabel`, base prefix handling, Huma `Servers`.
- `internal/server/static.go`: injected `index.html` handler.

Product (web):

- `web/src/lib/base.ts` (new): reads the meta tags, exposes base, label, `appUrl`, `storageKey`.
- `web/src/api/client.ts`, `web/src/router.ts`, `web/src/pwa.ts`, `web/src/lib/launchText.ts`, `web/src/features/preferences/PreferencesScreen.tsx`, `web/src/lib/preferences.ts`, `web/src/lib/lastVisited.ts`: use `base.ts`.
- `web/vite.config.ts`, `web/index.html`: path-independent build.
- `web/src/components/InstanceBadge.tsx` (new), `web/src/features/shell/AppLayout.tsx`, `web/src/main.tsx`: marker and title.
- `web/e2e/global-setup.ts`, `web/e2e/global-teardown.ts`, `web/e2e/basepath.spec.ts` (new).

Tooling:

- `internal/preview/name.go`, `registry.go`, `process.go`, `start.go`, `proxy.go` (+ tests).
- `cmd/fuda-preview/main.go`: cobra root with `start`, `stop`, `list`, `proxy`.
- `Makefile`: `preview`, `preview-stop`, `install-preview`.
- `deploy/launchd/com.ksoichiro.fuda-preview.plist`, `deploy/README.md`, `AGENTS.md`, `README.md`.

---

### Task 1: Base path in config and server routing

**Files:**
- Modify: `internal/config/config.go`, `internal/config/config_test.go`
- Modify: `internal/cli/server.go`
- Modify: `internal/server/server.go`
- Test: `internal/server/basepath_test.go` (new), `internal/client` test for a prefixed URL (`internal/client/client_test.go` or the existing server tests' `newTestServer` helper)

**Interfaces:**
- Produces: `config.Config.BasePath string`, `config.Config.InstanceLabel string`, `func config.NormalizeBasePath(s string) (string, error)`, `server.Options.BasePath string` (normalized, `""` means `/`), `server.Options.InstanceLabel string` (used in Task 2).

- [ ] **Step 1: Write failing config tests** in `config_test.go`:
  - `TestNormalizeBasePath` table: `""→"/"`, `"/"→"/"`, `"pv"→"/pv/"`, `"/pv"→"/pv/"`, `"/a/b/"→"/a/b/"`. Errors for `"/a//b/"`, `"/../"`, `"/./"`, `"/a b/"`, `"/a?b/"`. Allowed segment characters `[A-Za-z0-9._~-]`.
  - `TestLoadReadsBasePathAndLabelFromEnv`: `FUDA_BASE_PATH=pv`, `FUDA_INSTANCE_LABEL=pv` give `BasePath "/pv/"`, `InstanceLabel "pv"`. Default `Load()` gives `BasePath "/"`. Add both env names to the cleared list in the existing tests (`config_test.go:16`, `internal/cli/cli_test.go:44`).
  - `TestLoadRejectsInvalidBasePath`: `FUDA_BASE_PATH=/a//b` makes `Load` return an error naming `FUDA_BASE_PATH` or `base_path`.
- [ ] **Step 2: Run** `go test ./internal/config/` and see them fail.
- [ ] **Step 3: Implement** the fields (`toml:"base_path"`, `toml:"instance_label"`), env mapping, and normalization inside `Load` after env is applied. `Default()` sets `BasePath: "/"`.
- [ ] **Step 4: Write failing server tests** in `internal/server/basepath_test.go`, using `newTestServer` with `o.BasePath = "/pv/"`:
  - `TestBasePathServesAPI`: `GET /pv/api/v1/health` is 200, and `client.New(ts.URL+"/pv", "tester", "")` `Health` succeeds (proves the client keeps the prefix).
  - `TestBasePathRejectsOutsidePaths`: `GET /api/v1/health` and `GET /` are 404 with problem JSON.
  - `TestBasePathRedirectsBareBase`: `GET /pv?x=1` without following redirects is 308 with `Location: /pv/?x=1`.
  - `TestBasePathServesMCP`: the existing initialize helper (`postInitializeWithHost`) against `/pv/mcp` succeeds.
  - `TestBasePathDocsUsePrefix`: `GET /pv/api/docs` body contains `/pv/api/openapi`.
  - `TestRootBaseUnchanged`: with `BasePath` empty, `GET /api/v1/health` is 200 (guards production).
- [ ] **Step 5: Run** `go test ./internal/server/ -run BasePath` and see them fail.
- [ ] **Step 6: Implement** in `server.New`: when the base is not `/`, wrap `root` in a handler that redirects the bare base (base without trailing slash) with 308 keeping `RawQuery`, serves paths under the base through `http.StripPrefix(<base without trailing slash>, root)`, and answers everything else with `writeProblem(w, 404, "Not Found", "no such route")`. In `registerAPI`, when the base is not `/`, set `cfg.Servers = []*huma.Server{{URL: <base without trailing slash>}}` so Huma's docs page prefixes the spec URL. `OpenAPIJSON` keeps base `/`, so `make openapi-check` stays clean.
- [ ] **Step 7: Wire the CLI**: `server run` gains `--base-path` and `--instance-label` flags (override config when `Changed`, normalize the flag value with `NormalizeBasePath`), and `runServer` passes both to `server.Options`. Log `base_path` in the "fuda server started" line.
- [ ] **Step 8: Run** `go test -race ./internal/config/ ./internal/server/ ./internal/cli/ ./internal/client/` and see them pass. Run `make openapi-check`, expect no diff.
- [ ] **Step 9: Commit** `feat(server): serve under a configurable base path`

### Task 2: Inject base and label into index.html

**Files:**
- Modify: `internal/server/static.go`, `internal/server/server.go` (pass options to `notFoundHandler`)
- Test: `internal/server/static_test.go`

**Interfaces:**
- Consumes: `server.Options.BasePath`, `server.Options.InstanceLabel` (Task 1).
- Produces: the `index.html` contract in Global Constraints, read by Task 3 (`fuda-base`) and Task 5 (`fuda-instance`).

- [ ] **Step 1: Write failing tests** in `static_test.go` (extend `staticServer` to accept option funcs, set `indexBody` to `"<!doctype html><html><head><title>fuda</title></head></html>"` and update the assertions that compare against it to check `strings.Contains(body, "<title>fuda</title>")`):
  - `TestIndexInjectsRootBase`: default options, `GET /` body contains `<base href="/">` and `<meta name="fuda-base" content="/">`, and no `fuda-instance`. `Cache-Control: no-cache`.
  - `TestIndexInjectsBaseAndLabel`: `BasePath "/pv/"`, `InstanceLabel "a<b"`. For each of `/pv/`, `/pv/index.html`, `/pv/p/MOD/tasks/MOD-1`: 200, body contains `<base href="/pv/">`, `<meta name="fuda-base" content="/pv/">`, `<meta name="fuda-instance" content="a&lt;b">`, and the injection comes right after `<head>`.
  - `TestIndexWithoutHead`: an index file without `<head>` gets the tags prepended.
  - Existing asset, 404, and `sw.js` header tests also run with `BasePath "/pv/"` under `/pv/` (table over both bases).
- [ ] **Step 2: Run** `go test ./internal/server/ -run 'Index|Static'` and see the new ones fail.
- [ ] **Step 3: Implement** `func injectIndex(index []byte, base, label string) []byte` and an index handler that reads `index.html` from the static FS once at `New`, injects, and serves the bytes with `Content-Type: text/html; charset=utf-8` and `Cache-Control: no-cache`. `notFoundHandler` sends `/`, `/index.html`, and the SPA fallback to it instead of `http.FileServerFS`. Paths inside the handler are already stripped of the base (Task 1).
- [ ] **Step 4: Run** `go test -race ./internal/server/` and see it pass.
- [ ] **Step 5: Commit** `feat(server): inject base path and instance label into index.html`

### Task 3: Base-aware web app

**Files:**
- Create: `web/src/lib/base.ts`, `web/src/lib/base.test.ts`
- Modify: `web/src/api/client.ts`, `web/src/router.ts`, `web/src/lib/launchText.ts` (+ test), `web/src/features/preferences/PreferencesScreen.tsx`, `web/src/lib/preferences.ts` (+ test), `web/src/lib/lastVisited.ts` (+ test if present, else `lastVisited.test.ts` new)

**Interfaces:**
- Consumes: the `fuda-base` and `fuda-instance` meta tags (Task 2).
- Produces, from `web/src/lib/base.ts`:
  - `readBase(doc: Document): string` and `readInstanceLabel(doc: Document): string | null` (pure, for tests)
  - `export const basePath: string` (`readBase(document)`, always `/`-terminated, `/` when the tag is missing as in `pnpm dev` and vitest)
  - `export const instanceLabel: string | null`
  - `routerBasepath(base: string): string` (`/` stays `/`, `/pv/` becomes `/pv`)
  - `appUrl(path: string): string` returning `location.origin + basePath + path` with any leading `/` of `path` dropped
  - `storageKey(name: string, base?: string): string` per Global Constraints (default `basePath`)

- [ ] **Step 1: Write failing tests** in `base.test.ts`: `readBase` with no tag → `/`, with `content="/pv/"` → `/pv/`, with `content="/pv"` → `/pv/`. `readInstanceLabel` with no tag or empty content → `null`. `routerBasepath("/")`, `routerBasepath("/pv/")`. `storageKey("fuda.preferences.v1", "/")` is `fuda.preferences.v1` and with `"/pv/"` is `fuda.preferences.v1@/pv/`. `appUrl("/p/MOD")` under the default base is `${location.origin}/p/MOD`.
- [ ] **Step 2: Write failing tests** for consumers: `preferences.test.ts` and the last-visited test check that under base `/` the keys are exactly `fuda.preferences.v1`, `fuda.lastVisited.project`, `fuda.listState.<PREFIX>` (`rootBaseKeepsLegacyKeys`). `launchText.test.ts` still expects `${location.origin}/p/...` under base `/`.
- [ ] **Step 3: Run** `pnpm --dir web test` and see the new tests fail.
- [ ] **Step 4: Implement** `base.ts`, then: `client.ts` `baseUrl: new URL(basePath, window.location.href).href`. `router.ts` passes `basepath: routerBasepath(basePath)` to `createRouter`. `launchText.ts` and `PreferencesScreen.tsx` build URLs with `appUrl`. `preferences.ts` and `lastVisited.ts` wrap every key with `storageKey`, including the `storage` event comparison in `preferences.ts`.
- [ ] **Step 5: Run** `pnpm --dir web test` and `pnpm --dir web lint`, expect both to pass.
- [ ] **Step 6: Commit** `feat(web): derive API, routes, links, and storage keys from the base path`

### Task 4: Path-independent build and service worker

**Files:**
- Modify: `web/vite.config.ts`, `web/index.html`, `web/src/pwa.ts`, `web/src/pwa.test.ts`

**Interfaces:**
- Consumes: `basePath` from `web/src/lib/base.ts` (Task 3).
- Produces: `dist/` whose `index.html`, assets, manifest, icons, and `sw.js` resolve relative to `<base href>`. Verified end to end in Task 6.

- [ ] **Step 1: Write a failing test** in `pwa.test.ts`: `swUrl(base: string, origin: string): string` returns `https://h/sw.js` for `/` and `https://h/pv/sw.js` for `/pv/`.
- [ ] **Step 2: Run** `pnpm --dir web test src/pwa.test.ts` and see it fail.
- [ ] **Step 3: Implement** `swUrl` in `pwa.ts` and register with `sw.register(swUrl(basePath, location.origin))` (the default scope is then the base). In `vite.config.ts`: `base: "./"`. Manifest `start_url: "."`, `scope: "."`, icon `src` values without the leading `/`. Workbox `navigateFallback: "index.html"`, `navigateFallbackDenylist: [/\/api\//, /\/mcp(\/|$)/]`, and the runtime caching `urlPattern` checks `url.pathname.startsWith(new URL("api/v1/", self.location.href).pathname)` (the worker's own URL carries the base. Keep the function self-contained, it is serialized). In `index.html`, icon `href`s become `icons/icon-192.png`.
- [ ] **Step 4: Run** `make web` and check `internal/webui/dist/index.html` references `./assets/` and `./manifest.webmanifest`, `dist/manifest.webmanifest` has `"start_url":"."`, and `dist/sw.js` contains `"index.html"` for the fallback. Run `pnpm --dir web test`, `pnpm --dir web lint`, `make web-size` (at most 256000 bytes), and `make web-e2e` (existing flows at `/` still pass).
- [ ] **Step 5: Commit** `feat(web): build once for any base path`

### Task 5: Instance marker

**Files:**
- Create: `web/src/components/InstanceBadge.tsx`, `web/src/components/InstanceBadge.module.css`, `web/src/components/InstanceBadge.test.tsx`
- Modify: `web/src/features/shell/AppLayout.tsx`, `web/src/main.tsx`

**Interfaces:**
- Consumes: `instanceLabel` (Task 3).
- Produces: `InstanceBadge({ label }: { label: string | null })` rendering nothing for `null`, otherwise an element with `data-testid="instance-badge"` and the label text. `instanceTitle(label: string | null): string` returns `fuda` or `` `${label} · fuda` ``.

- [ ] **Step 1: Write failing tests**: `InstanceBadge` renders nothing for `null` and the label for `"pv"`. `instanceTitle(null) === "fuda"`, `instanceTitle("pv") === "pv · fuda"`.
- [ ] **Step 2: Run** and see them fail.
- [ ] **Step 3: Implement**: place `<InstanceBadge label={instanceLabel} />` next to each `<OfflineBadge />` in `AppLayout.tsx` (topbar for phone, status area for desktop), styled as a high-contrast pill so it reads as "not production". `main.tsx` sets `document.title = instanceTitle(instanceLabel)` before render.
- [ ] **Step 4: Run** `pnpm --dir web test` and `pnpm --dir web lint`, expect both to pass.
- [ ] **Step 5: Commit** `feat(web): mark non-production instances`

### Task 6: End-to-end flow under a base path

**Files:**
- Modify: `web/e2e/global-setup.ts`, `web/e2e/global-teardown.ts`
- Create: `web/e2e/basepath.spec.ts`

**Interfaces:**
- Consumes: Tasks 1 to 5.
- Produces: `process.env.FUDA_E2E_BASE_URL` (`http://127.0.0.1:<port>/pv/`) and `test-results/e2e-base-url.txt`, a second server started with `FUDA_BASE_PATH=/pv/` and `FUDA_INSTANCE_LABEL=pv`, seeded with `scripts/seed.sh <origin>/pv`, its pid in `test-results/e2e-server-base.pid`.

- [ ] **Step 1: Extend global setup and teardown** to start, seed, and stop the second server with the same failure handling as the first. Factor the spawn and wait into one helper used for both servers.
- [ ] **Step 2: Write** `basepath.spec.ts`:
  - `opensUnderBase`: `goto(base)` lands on a URL starting with `/pv/p/MOD`, the task list shows seeded tasks, `instance-badge` shows `pv`, title is `pv · fuda`.
  - `deepLinkReloads`: open a task detail by clicking, `page.reload()`, the detail is still shown and no request went to a path outside `/pv/` (collect `page.on("request")` URLs).
  - `serviceWorkerScopedToBase`: `await page.evaluate(async () => (await navigator.serviceWorker.ready).scope)` equals `${origin}/pv/`.
  - `storageNamespaced`: after visiting a project, `localStorage` has `fuda.lastVisited.project@/pv/` and not `fuda.lastVisited.project`.
- [ ] **Step 3: Run** `make web-e2e`. Expected: all existing flows and the four new ones pass. If a new one fails, fix the product code from Tasks 1 to 5 in this task, not the assertion.
- [ ] **Step 4: Commit** `test(web): cover the app under a base path end to end`

### Task 7: Preview names, registry, and processes

**Files:**
- Create: `internal/preview/name.go`, `internal/preview/registry.go`, `internal/preview/process.go` and their `_test.go`

**Interfaces:**
- Produces:
  - `func Name(worktreeRoot string) (string, error)`
  - `type Entry struct { Name string; Worktree string; Port int; PID int; StartedAt time.Time; Commit string }` with JSON tags `name, worktree, port, pid, started_at, commit`
  - `type Registry struct { Root string }`, `func DefaultRegistry() Registry`
  - methods `Dir(name) string`, `DataDir(name) string`, `ConfigDir(name) string`, `LogPath(name) string`, `Load(name) (Entry, error)` (`ErrNoPreview` when absent), `List() ([]Entry, error)` sorted by name, `Save(Entry) error` (atomic write via temp file and rename, dirs 0700, file 0600), `Remove(name) error`
  - `func Origin(reg Registry) string` per Global Constraints, `func PublicURL(reg Registry, e Entry) string`
  - `func Alive(pid int) bool` (`syscall.Kill(pid, 0)`), `func (e Entry) Running() bool` (Alive and a TCP dial to `127.0.0.1:<port>` within 300 ms), `func Stop(pid int, grace time.Duration) error` (SIGTERM, poll Alive, SIGKILL after `grace`, no error when already gone)

- [ ] **Step 1: Write failing tests**: `TestName` table (`/x/wrathful-seal → wrathful-seal`, `/x/Fuda → fuda`, `/x/feat_DnD.v2 → feat-dnd-v2`, `/x/--a-- → a`, `/x/___` → error). Registry round trip in `t.TempDir()`, `List` order, `Load` of a missing name is `ErrNoPreview`, file modes. `Origin` precedence (env over file, trimmed, none → `""`) and `PublicURL` for both cases. `Stop` on a `sleep 30` child started by the test (reap it with `cmd.Wait` in a goroutine) ends it within the grace period. `Running` is false for a dead pid and for a live pid with a closed port.
- [ ] **Step 2: Run** `go test ./internal/preview/` and see them fail.
- [ ] **Step 3: Implement** the three files. `DefaultRegistry` uses `XDG_DATA_HOME` with the `~/.local/share` fallback, like `config.defaultDataDir`.
- [ ] **Step 4: Run** `go test -race ./internal/preview/` and `make lint`, expect both to pass.
- [ ] **Step 5: Commit** `feat(preview): add preview names, registry, and process helpers`

### Task 8: Start, stop, list, and make targets

**Files:**
- Create: `internal/preview/start.go`, `internal/preview/start_test.go`, `cmd/fuda-preview/main.go`
- Modify: `Makefile`

**Interfaces:**
- Consumes: Task 7.
- Produces:
  - `type StartOptions struct { Registry Registry; Worktree string; Binary string; Commit string; Reset bool; Seed func(ctx context.Context, url string, env []string) error }`
  - `func Start(ctx context.Context, o StartOptions) (Entry, error)`
  - `func StopPreview(reg Registry, name string, purge bool) error`
  - `cmd/fuda-preview` commands `start [--reset]`, `stop [name] [--purge]`, `list`, `proxy [--listen 127.0.0.1:3833]` (proxy body in Task 9)

- [ ] **Step 1: Write failing tests** in `start_test.go`. Use the test binary as the fake server: `TestMain` checks `FUDA_PREVIEW_FAKE=1` and then serves `GET <FUDA_BASE_PATH>api/v1/health` on `FUDA_LISTEN` and writes its env to `<FUDA_DATA_DIR>/env.txt`. Tests pass `Binary: os.Args[0]` with `FUDA_PREVIEW_FAKE=1` set via `t.Setenv`.
  - `TestStartRegistersAndSeeds`: returns an entry with a live pid and the port answering, `preview.json` saved, `Seed` called once with `http://127.0.0.1:<port>/<name>` and an env containing `XDG_CONFIG_HOME=<ConfigDir>`. `env.txt` shows `FUDA_BASE_PATH=/<name>/`, `FUDA_INSTANCE_LABEL=<name>`, `XDG_CONFIG_HOME=<ConfigDir>`, and no `FUDA_TOKEN` even when the test sets one.
  - `TestStartRestartKeepsData`: a second `Start` stops the first pid, keeps a marker file in `DataDir`, does not call `Seed` again, and saves the new pid.
  - `TestStartResetSeedsAgain`: `Reset: true` removes the marker and calls `Seed`.
  - `TestStartRefusesNameHeldByOtherWorktree`: an existing entry for the same name whose `Worktree` is another existing directory makes `Start` fail with an error naming that directory. When that directory does not exist, `Start` takes the name over.
  - `TestStopPreviewPurge`: `StopPreview` ends the process and keeps the directory, `purge` also removes it.
- [ ] **Step 2: Run** `go test ./internal/preview/ -run 'Start|StopPreview'` and see them fail.
- [ ] **Step 3: Implement** `Start`: stop the previous pid if running, wipe `DataDir` on `Reset`, note whether `DataDir` was new, pick a free port (listen on `127.0.0.1:0`, close), spawn `Binary server run` with `SysProcAttr{Setsid: true}`, stdout and stderr appended to `LogPath`, env per Global Constraints, then `go cmd.Wait()` so a long-lived caller (tests) reaps it. Wait for health for up to 10 s (kill the process and return the log tail on timeout), seed when the data dir was new, save the entry.
- [ ] **Step 4: Implement** `cmd/fuda-preview/main.go`: `start` resolves the worktree with `git rev-parse --show-toplevel`, `Commit` with `git rev-parse --short HEAD`, `Binary` `<worktree>/bin/fuda` (error telling to run `make build` when missing), `Seed` runs `<worktree>/scripts/seed.sh <url>` in the worktree with the given env. It prints `PublicURL` alone on the last line, preceded by a hint line when no origin is configured. `stop` defaults to the current worktree's name. `list` prints name, state (`running`/`stopped`), worktree, and URL in columns.
- [ ] **Step 5: Add make targets**: `preview: build` runs `go run ./cmd/fuda-preview start $(PREVIEW_FLAGS)`, `preview-stop` runs `go run ./cmd/fuda-preview stop`, `install-preview` builds `$(go env GOPATH)/bin/fuda-preview`. Add them to `.PHONY`.
- [ ] **Step 6: Run** `go test -race ./...`, `make lint`, then `make preview` in this worktree with `XDG_DATA_HOME=$TMPDIR/xdg` and check the printed URL answers `curl -s <url>api/v1/health`. Stop it with `make preview-stop` under the same `XDG_DATA_HOME`.
- [ ] **Step 7: Commit** `feat(preview): start and stop preview servers per worktree`

### Task 9: Proxy, sweeper, and launchd

**Files:**
- Create: `internal/preview/proxy.go`, `internal/preview/proxy_test.go`, `deploy/launchd/com.ksoichiro.fuda-preview.plist`
- Modify: `cmd/fuda-preview/main.go`, `deploy/README.md`

**Interfaces:**
- Consumes: Tasks 7 and 8.
- Produces: `type Proxy struct { Registry Registry }`, `func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request)`, `func (p *Proxy) Sweep() []string` (names removed), `func (p *Proxy) RunSweeper(ctx context.Context, every time.Duration)`.

- [ ] **Step 1: Write failing tests** in `proxy_test.go` with a registry in `t.TempDir()` and `httptest` backends registered by port (parse the port from the backend URL, pid `os.Getpid()` so `Alive` holds):
  - `TestProxyForwardsKeepingPath`: `GET /a/api/v1/health?x=1` reaches backend A with path `/a/api/v1/health` and query `x=1`, and its body comes back.
  - `TestProxyRedirectsBareName`: `/a` is 308 to `/a/`.
  - `TestProxyUnknownName`: `/nope/` is 404 HTML naming `nope`.
  - `TestProxyStoppedPage`: an entry whose port is closed gets 503 HTML containing `make preview` and the worktree path.
  - `TestProxyListPage`: `/` lists every entry with a link to `/<name>/` and its state.
  - `TestSweepRemovesDeletedWorktree`: an entry whose worktree directory was removed and whose pid is a `sleep 30` child is stopped and its registry directory deleted, and `Sweep` returns its name. An entry with an existing worktree stays.
- [ ] **Step 2: Run** `go test ./internal/preview/ -run 'Proxy|Sweep'` and see them fail.
- [ ] **Step 3: Implement** with `httputil.ReverseProxy` and `Rewrite` (`SetURL` to `http://127.0.0.1:<port>`, which also sets the outbound Host to loopback so the preview's MCP DNS rebinding check passes, plus `SetXForwarded`). Load the entry on every request (no cache, the registry is tiny). HTML pages are plain `html/template` output, escape names and paths.
- [ ] **Step 4: Wire** `fuda-preview proxy`: listen on `--listen` (default `127.0.0.1:3833`), `RunSweeper` every minute, graceful shutdown on SIGINT and SIGTERM like `internal/cli/server.go`.
- [ ] **Step 5: Add** the launchd plist modeled on `com.ksoichiro.fuda.plist`: `exec "$HOME/go/bin/fuda-preview" proxy >> "$HOME/Library/Logs/fuda-preview.log" 2>&1`, `RunAtLoad`, `KeepAlive`. In `deploy/README.md` add a "Previews" section: `make install-preview`, load the plist, `tailscale serve --bg --https=8443 http://127.0.0.1:3833`, write the origin to `~/.local/share/fuda-preview/origin`, and how to open `https://<machine>.<tailnet>.ts.net:8443/`.
- [ ] **Step 6: Run** `go test -race ./...`, `make lint`, `plutil -lint deploy/launchd/com.ksoichiro.fuda-preview.plist`.
- [ ] **Step 7: Commit** `feat(preview): route previews through one proxy and sweep removed worktrees`

### Task 10: Agent docs, sandbox rule, and owner check

**Files:**
- Modify: `AGENTS.md`, `README.md`, `docs/superpowers/specs/2026-10-24-fuda-design.md` (one pointer line in 4.2 to the preview spec)
- Owner modifies: `.claude/settings.json` (agents cannot write it)

- [ ] **Step 1: Docs**: AGENTS.md "Commands" gains `make preview` and `make preview-stop`, and a rule under "Rules": when the owner should try a change, run `make preview` and paste the printed URL into the chat, rerun it after further changes, no need to stop it. README gets a short "Previews" paragraph pointing to `deploy/README.md`. AGENTS.md "Layout" gains `cmd/fuda-preview/` and `internal/preview/`.
- [ ] **Step 2: Sandbox rule**: look up the Claude Code setting that adds a sandbox write path (settings docs at code.claude.com), and give the owner the exact JSON to add to `.claude/settings.json` for `~/.local/share/fuda-preview`. The owner applies it.
- [ ] **Step 3: Run** `make ci` and quote the result.
- [ ] **Step 4: Commit** `docs: describe previews for agents and the owner`
- [ ] **Step 5: Owner check** (manual, after the owner installs the proxy and runs the Tailscale line): from an agent session, `make preview` prints a `:8443/<name>/` URL. On the phone, production and two previews open side by side, each preview shows its badge and keeps its own data and preferences, and production shows no badge and its data is untouched. End the agent session and confirm the preview still answers. Remove a test worktree and confirm it disappears from `:8443/` within two minutes.
