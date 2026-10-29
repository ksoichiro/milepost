# fuda agent plugin Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Ship fuda's agent instructions with fuda: always-on rules in the MCP server's `instructions`, a `fuda agent context` command run by a Claude Code SessionStart hook, and a Claude Code plugin (MCP connection, hook, workflow skill) installable from this repository.

**Architecture:** The MCP server advertises a fixed English rules text. A new CLI command resolves the current repository's main checkout with git, matches it against project `repo_path` over HTTP and prints the project and language. A plugin directory in the repo bundles `.mcp.json`, `hooks/hooks.json` and one skill; a root marketplace file points at it.

**Tech Stack:** Go 1.26, cobra, `github.com/modelcontextprotocol/go-sdk` v1.8.0 (`mcp.ServerOptions.Instructions`), Claude Code plugin format.

**Spec:** `docs/superpowers/specs/2026-10-29-fuda-agent-plugin-design.md`

## Global Constraints

- Code, comments, docs, skill and instructions text in English. Files end with a newline.
- Never write fuda task IDs into the repository (code, commits, docs).
- The CLI is an HTTP client only (`internal/client`); no database access outside `fuda server run`.
- Tool names in all agent-facing text are short names (`get_task`), never `mcp__...` prefixed.
- MCP instructions: under about 1,500 characters, phrased as facts.
- `fuda agent context` always exits 0 and never takes longer than about 2 seconds.
- Hook matcher: `startup|clear|compact`. Plugin and marketplace name: `fuda`. Plugin version `0.1.0`.
- `make ci` green before each commit; Conventional Commits.

## Review Focus

- Server down or wrong `FUDA_URL`: the hook prints nothing on stdout, exits 0, returns within the timeout (Task 2 test `TestAgentContextServerDown`).
- Unreadable or invalid `~/.config/fuda/config.toml`: `fuda agent context` still exits 0 (Task 2 test `TestAgentContextBadConfig`).
- Session started in a git worktree or a subdirectory: matched to the main checkout's project (Task 2 tests `TestAgentContextWorktree`, `TestAgentContextSubdirectory`).
- `repo_path` and cwd differing only by symlink (macOS `/var` vs `/private/var`) or trailing slash: still matched (covered by the temp dirs in Task 2 tests; compare with `filepath.EvalSymlinks` + `filepath.Clean` on both sides).
- Archived projects: never matched (Task 2 test `TestAgentContextIgnoresArchived`; `ListProjects(ctx, false)` already excludes them).

---

### Task 1: MCP server instructions and repo path in `list_projects`

**Files:**
- Modify: `internal/mcp/mcp.go` (pass `&mcp.ServerOptions{Instructions: Instructions}` to `mcp.NewServer`)
- Create: `internal/mcp/instructions.go`
- Modify: `internal/mcp/tools.go:148-159` (`list_projects` text)
- Test: `internal/mcp/mcp_test.go`

**Interfaces:**
- Produces: `const Instructions string` in package `internal/mcp` (exported so docs and tests can refer to it).

- [ ] **Step 1: Write the failing tests**

```go
func TestServerAdvertisesInstructions(t *testing.T) {
	cs, _ := newSession(t, "agent")
	got := cs.InitializeResult().Instructions
	for _, want := range []string{"repo_path", "refine_language", "commit", "task IDs", "search_tasks"} {
		if !strings.Contains(got, want) {
			t.Errorf("instructions missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "mcp__") {
		t.Errorf("instructions name prefixed tools:\n%s", got)
	}
	if len(got) > 1500 {
		t.Errorf("instructions are %d bytes, want <= 1500", len(got))
	}
}

func TestListProjectsTextShowsRepoPath(t *testing.T) {
	cs, c := newSession(t, "agent")
	dir := t.TempDir()
	// set MOD's repo_path to dir with c.UpdateProject(...)
	out := text(t, call(t, cs, "list_projects", nil))
	if !strings.Contains(out, "- MOD: Module ("+dir+")") {
		t.Errorf("list_projects = %q", out)
	}
}
```

Also assert a project without `repo_path` still renders as `- MOD: Module` with no parentheses (add a second project in the same test).

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./internal/mcp -run 'TestServerAdvertisesInstructions|TestListProjectsTextShowsRepoPath'`
Expected: FAIL (empty instructions; no path in text)

- [ ] **Step 3: Implement**

`Instructions` covers the spec 4.1 bullets: project = `repo_path` equal to the main checkout (in a worktree, parent of `git rev-parse --git-common-dir`), ask the user when none matches and never create a project unasked; write in `refine_language`, else the server's default language; search before creating and comment instead of duplicating; on finishing, comment commit SHAs, branch names and PR URLs; never write fuda task IDs into the tracked repository; register follow-ups, deferred items, known problems and "do later" requests as tasks. `list_projects` text: `- %s: %s (%s)` when `RepoPath` is non-nil and non-empty.

- [ ] **Step 4: Run tests to verify they pass**

Run: `go test ./internal/mcp`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add internal/mcp
git commit -m "feat(mcp): advertise usage instructions and show repo paths"
```

### Task 2: `fuda agent context`

**Files:**
- Create: `internal/cli/agent.go`
- Modify: `internal/cli/root.go` (register `newAgentCmd(a)`)
- Test: `internal/cli/agent_test.go`

**Interfaces:**
- Consumes: `client.ListProjects(ctx, false)`, `client.RefineStatus(ctx)` (exist).
- Produces: command `fuda agent context [--dir DIR]` (default: working directory); helpers in package `cli`:
  - `func repoRoot(dir string) string` — parent of `git rev-parse --path-format=absolute --git-common-dir` run in `dir`; `dir` itself when git fails. Result passed through `filepath.EvalSymlinks` and `filepath.Clean`.
  - `func matchProject(ps []model.Project, root string) *model.Project` — first project whose cleaned, symlink-resolved `RepoPath` equals `root`.

Output, exact lines:

```
This repository is tracked in fuda as project FUDA (fuda).
Write fuda task titles, bodies and comments in Japanese.
```

No match:

```
No fuda project has this repository as its repo_path. Set repo_path in the project's settings to link it, or ask the user which project to use.
```

The language line is omitted when the project's `refine_language` is unset and refine status fails or has an empty `default_language`.

- [ ] **Step 1: Write the failing tests** (in `agent_test.go`, using `newTestServer`/`runCLIErr`; a helper `gitInit(t) string` runs `git init`, an empty commit with `-c user.name=t -c user.email=t@t`, and returns the dir)

- `TestAgentContextMainCheckout`: project MOD with `repo_path` = repo; `agent context --dir <repo>` stdout contains `project MOD (Module)`; err nil.
- `TestAgentContextWorktree`: `git worktree add <tmp>/wt`; `--dir <tmp>/wt` matches MOD.
- `TestAgentContextSubdirectory`: `--dir <repo>/sub` matches MOD.
- `TestAgentContextProjectLanguage`: MOD with `refine_language` "Japanese" → stdout contains `in Japanese.`.
- `TestAgentContextDefaultLanguage`: wrap the test server's handler so `GET /api/v1/refine/status` returns `{"available":false,"default_language":"French","model":null,"running":[]}` and everything else goes to the real server; MOD without language → `in French.`.
- `TestAgentContextNoLanguage`: plain test server (refine status answers 503) → stdout has no `Write fuda` line.
- `TestAgentContextNoMatch`: no project points at the repo → stdout contains `No fuda project`; err nil.
- `TestAgentContextIgnoresArchived`: MOD archived → `No fuda project`.
- `TestAgentContextServerDown`: `--url http://127.0.0.1:1`; stdout empty, err nil, finishes in under 3 s.
- `TestAgentContextBadConfig`: write `XDG_CONFIG_HOME/fuda/config.toml` with invalid TOML (set the env after `runCLIErr`'s own reset, so add an option or a variant helper); stdout empty, err nil.

- [ ] **Step 2: Run tests to verify they fail**

Run: `go test ./internal/cli -run TestAgentContext`
Expected: FAIL (unknown command "agent")

- [ ] **Step 3: Implement**

Mark `context` with `noClientAnnotation` and call `a.init(cmd)` inside `RunE`, swallowing its error, so a bad config cannot fail the command. Wrap the command context with `context.WithTimeout(..., 2*time.Second)`. Any error after that: write one short line to stderr, return nil. `--json` is not supported (plain text only).

- [ ] **Step 4: Run tests to verify they pass**

Run: `go test -race ./internal/cli`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add internal/cli
git commit -m "feat(cli): add agent context for session start hooks"
```

### Task 3: Claude Code plugin and marketplace

**Files:**
- Create: `.claude-plugin/marketplace.json`
- Create: `plugins/fuda/.claude-plugin/plugin.json`
- Create: `plugins/fuda/.mcp.json`
- Create: `plugins/fuda/hooks/hooks.json`
- Create: `plugins/fuda/skills/fuda-workflow/SKILL.md`

**Interfaces:**
- Consumes: `fuda mcp stdio --actor claude-code`, `fuda agent context` (Task 2).

- [ ] **Step 1: Write the files**

`marketplace.json`: `name` `fuda`, `owner` `{ "name": "ksoichiro" }`, one plugin `{ "name": "fuda", "source": "./plugins/fuda", "description": ... }`.
`plugin.json`: `name` `fuda`, `version` `0.1.0`, `description`, `license` matching `LICENSE`.
`.mcp.json`: `{ "mcpServers": { "fuda": { "command": "fuda", "args": ["mcp", "stdio", "--actor", "claude-code"] } } }`.
`hooks.json`: SessionStart, matcher `startup|clear|compact`, one `type: command` hook running `fuda agent context`.
`SKILL.md`: frontmatter `name: fuda-workflow` and a description that triggers on a fuda task ID, on requests to work on, register or update fuda tasks, and when a session ends with unfinished work. Body per spec 4.3 (start, during, finish, end of session, CLI fallback); refers to the server instructions for the always-on rules instead of repeating them.

- [ ] **Step 2: Validate**

Run (outside the sandbox; the sandbox cannot run `claude`): `claude plugin validate plugins/fuda` and `claude plugin validate .`
Expected: no errors.

- [ ] **Step 3: Verify PATH resolution (spec section 6)**

Run (outside the sandbox): `claude plugin marketplace add "$PWD"` then `claude plugin install fuda@fuda --scope local`. Start `claude` in a repository whose project has `repo_path` set, with the fuda server running, and check that `/mcp` lists `plugin:fuda:fuda` as connected and the session start shows the project line. If `fuda` is not found on PATH, add a `userConfig` option `fuda_path` (type `file`, default `fuda`) and use `${user_config.fuda_path}` as `command` in both `.mcp.json` and `hooks.json`; repeat. Record the outcome in the commit body. Remove the local install afterwards (`claude plugin uninstall fuda@fuda --scope local`, `claude plugin marketplace remove fuda`).

If this cannot be run by the agent, stop here and ask the owner to run it.

- [ ] **Step 4: Commit**

```bash
git add .claude-plugin plugins
git commit -m "feat(plugin): add Claude Code plugin with MCP, session hook and workflow skill"
```

### Task 4: Docs

**Files:**
- Modify: `README.md` ("For AI agents")
- Modify: `deploy/README.md` ("Connect Claude Code", "Instructions for tracked repositories")
- Modify: `AGENTS.md` (Status paragraph, Layout adds `plugins/`)

- [ ] **Step 1: Update the docs** per spec 4.5: install commands (`claude plugin marketplace add ksoichiro/fuda`, `claude plugin install fuda@fuda`); requirements (`fuda` on PATH or the configured path from Task 3, running server, project `repo_path` set); `claude mcp add` kept as the manual alternative; migration note (`claude mcp remove fuda`, tool prefix becomes `mcp__plugin_fuda_fuda__`); the pasted instruction block replaced by a pointer to the MCP instructions and the plugin. AGENTS.md Status names the spec and this plan.

- [ ] **Step 2: Verify**

Run: `make ci`
Expected: all green; quote the summary.

- [ ] **Step 3: Commit**

```bash
git add README.md deploy/README.md AGENTS.md
git commit -m "docs: document the Claude Code plugin"
```

### Task 5: Owner acceptance (manual, not an agent step)

- [ ] With the plugin installed from the branch, the manual `claude mcp add` entry removed and the fuda section removed from `CLAUDE.local.md`, a new session in ChronoDawn shows the project line, the fuda tools work, and registering a follow-up and recording a commit behave as before.
