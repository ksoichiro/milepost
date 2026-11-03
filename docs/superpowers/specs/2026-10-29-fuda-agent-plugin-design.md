# fuda agent plugin: shipping the agent instructions with fuda

Status: approved in conversation on 2026-10-29. Refines the main design
(`2026-10-24-fuda-design.md`), which wins where this document is silent.

## 1. Intent

Today an agent learns how to use fuda from text the owner wrote by hand
into a personal, gitignored `CLAUDE.local.md`: which fuda project belongs to
which repository, which language to write in, when to register tasks and
how to record finished work. The text works. The problem is distribution.
fuda is a local tool, so these instructions are per environment, and a new
user (or the owner on a new machine) has to write a long block of prose
before agents use fuda well. Once fuda is published, that knowledge is
missing entirely.

The goal is that the README can say "install this" and the agent then
knows how to work with fuda, with the environment-specific parts taken
from fuda's own data instead of from hand-written text.

## 2. Goals, non-goals, anti-goals

### Goals

- A Claude Code plugin in the fuda repository, installed with
  `claude plugin marketplace add ksoichiro/fuda` and
  `claude plugin install fuda@fuda`. Installing it is all a user does to
  get the instructions and the MCP connection.
- The rules that must hold every session reach the agent every session,
  without depending on the agent deciding to load a skill.
- Environment-specific facts come from fuda: the project for the current
  repository is the one whose `repo_path` matches, and the language for
  task text is that project's `refine_language`, else the server default.
- The workflow the owner follows today is written down once: read the
  task from fuda before starting, record progress as comments, record
  commits and PRs when done, register leftover and follow-up work at the
  end.

### Non-goals

- Installing the `fuda` binary or running the server. The plugin assumes
  `fuda` is installed and a server is reachable, as the README already
  describes.
- Codex packaging. The always-on rules (section 4.1) reach Codex through
  MCP without extra work. Installing the plugin into Codex (its plugin
  system reads `.claude-plugin/marketplace.json` for compatibility, but
  hooks need the user to trust them) needs testing on a real Codex and is
  a separate fuda task.
- New relation kinds, new MCP tools, or changes to task semantics.

### Anti-goals

- A plugin whose rules only apply when the agent happens to load a skill.
  That would be weaker than `CLAUDE.local.md`, which is the bar.
- Asking the user to edit a mapping table or paste prose. Anything the
  user would have to type goes into fuda's data (project settings), which
  the web UI already edits.
- A second code path to the database. The hook talks HTTP like every other
  client.
- Breaking a session when fuda is down or the repository is not tracked.

## 3. Constraints found during research

- Claude Code loads nothing from a plugin into context every session
  except hook output. A `CLAUDE.md` at the plugin root is ignored. Skill
  descriptions are always visible, skill bodies load on demand.
- A SessionStart hook's stdout (exit 0) is added to the context before the
  first prompt. Matchers: `startup`, `resume`, `clear`, `compact`. Output
  over 10,000 characters is cut to a preview.
- An MCP server's `instructions` (sent in the initialize result) are shown
  to the model every session by Claude Code. This was seen working in the
  session that wrote this design. It is part of MCP, so other clients
  that honour it get the same text.
- A plugin can register MCP servers in `.mcp.json` at its root. Whether a
  bare `command` such as `fuda` is resolved from the user's PATH is not
  documented (section 6).
- A marketplace file at `<repo>/.claude-plugin/marketplace.json` can point
  to a plugin in a subdirectory of the same repository with a relative
  `source`.
- In a Paseo or git worktree, `git rev-parse --git-common-dir` gives the
  main checkout's `.git`, whose parent is the path stored in `repo_path`.
  Verified in a Paseo worktree of this repository.
- `GET /api/v1/projects` returns `repo_path` and `refine_language`;
  `GET /api/v1/refine/status` returns `default_language`.

## 4. Design

The instructions are split by how strongly they must hold.

| Where | What | Loaded |
|---|---|---|
| fuda MCP server `instructions` | the short always-on rules | every session, any MCP client |
| plugin SessionStart hook | which project and language this repository uses | every session start in Claude Code |
| plugin skill | the full workflow | when the agent works on fuda tasks |
| plugin `.mcp.json` | the stdio MCP connection | when the plugin is enabled |

### 4.1 MCP server instructions

`internal/mcp.NewServer` passes `ServerOptions.Instructions` with a fixed
English text. Content (wording left to the builder, keep it under about
1,500 characters and phrased as facts about fuda rather than commands, as
the Claude Code hook docs advise):

- fuda tracks work for repositories. The fuda project of a repository is
  the project whose `repo_path` equals the repository's main checkout (in
  a worktree, the parent of `git rev-parse --git-common-dir`). If none
  matches, ask the user which project to use; do not create a project
  without being asked.
- Write titles, bodies and comments in the project's `refine_language`,
  else the server's default language.
- Before creating a task, search for an existing one and comment on it
  instead of duplicating.
- When work on a task finishes, record commit SHAs, branch names and PR
  URLs as a comment on the task.
- Never write fuda task IDs into the tracked repository (code, commits,
  branches, docs).
- Follow-up work found during a session, deferred items, known problems
  such as flaky tests, and anything the user says to do later are
  registered as tasks.

The text lives in one Go constant so the skill and the docs can point at
it. A test asserts that the server advertises non-empty instructions and
that they mention `repo_path` and the no-task-IDs rule.

`list_projects` text output adds the repo path when set
(`- FUDA: fuda (/path/to/repo)`), so an agent that reads only the text
part can still match without the structured content.

### 4.2 Session context command and hook

A new CLI command, `fuda agent context`, prints a few lines of plain text
for the current directory and always exits 0:

```
This repository is tracked in fuda as project FUDA (fuda).
Write fuda task text in Japanese.
When you register a task that came out of the task you are working on, link it to that task with link_tasks and name that task in its body.
```

- It resolves the main checkout with `git rev-parse --git-common-dir`
  (falling back to the working directory when not in a git repository),
  lists projects over HTTP, and matches `repo_path` after cleaning both
  paths and resolving symlinks.
- Language: the project's `refine_language`, else `default_language` from
  refine status, else the line is omitted.
- No match: one line saying no fuda project is linked to this repository
  and that the project's `repo_path` can be set in fuda's project
  settings.
- Server unreachable, not a git repo with no match, or any error: print
  nothing (or one short line to stderr) and exit 0, so a session never
  fails to start because of fuda.
- It respects `--url` and `FUDA_URL` like other commands, and has a short
  timeout (about 2 seconds) so a dead server does not delay the session.

It is a Go command rather than a shell script so it is tested with the
rest of the CLI and needs no `jq` or `git` parsing in bash.

The plugin's `hooks/hooks.json` runs `fuda agent context` on
SessionStart with matcher `startup|clear|compact` (resume keeps the
earlier context in the transcript).

### 4.3 Skill

`skills/fuda-workflow/SKILL.md`, English. Description written so it
triggers when the user names a fuda task ID, asks to work on, register or
update tasks, or a session is ending with unfinished work. Body:

- Starting: get the task (`get_task`), read body and comments. If its
  status is not in the `in_progress` category, move it to the project's
  status in that category (`list_statuses`; status names are not
  meaningful, the category is). "Start in Paseo" already does this, so
  usually nothing changes.
- During: comment on decisions and progress that a later session needs.
- Finishing: comment with commit SHAs, branch, PR URL; move the status
  only when the user says the work is done.
- Ending a session: list unfinished items, check `search_tasks` for
  existing tasks, then create or comment; confirm the list with the user
  when unsure.
- Fallback to the `fuda` CLI when the MCP tools are unavailable.

The always-on rules from 4.1 are repeated only by reference, so they have
one home.

### 4.4 Plugin layout

```
.claude-plugin/marketplace.json     marketplace "fuda", one plugin
plugins/fuda/.claude-plugin/plugin.json
plugins/fuda/.mcp.json              fuda: fuda mcp stdio --actor claude-code
plugins/fuda/hooks/hooks.json
plugins/fuda/skills/fuda-workflow/SKILL.md
```

The plugin version follows the fuda release version when one exists;
until then `0.1.0`, bumped by hand when the plugin changes.

Agent sessions started by fuda load this plugin from a copy embedded in the
binary, without an installation (see
`docs/superpowers/specs/2026-11-03-fuda-agent-plugin-injection-design.md`).
The installation is for terminal sessions.

### 4.5 Docs

- README "For AI agents": the two install commands, and a note that the
  plugin needs `fuda` on PATH and a running server.
- `deploy/README.md`: "Connect Claude Code" leads with the plugin and
  keeps `claude mcp add` as the manual alternative (for users who do not
  want the plugin, and for other clients). "Instructions for tracked
  repositories" is replaced by a pointer to the MCP instructions and the
  plugin, plus the note that each project's repository path should be set.
- Migration note: users who added the server with `claude mcp add` remove
  it (`claude mcp remove fuda`) after installing the plugin, so the tools
  are not registered twice. A plugin's server is exposed as
  `plugin:fuda:fuda`, so its tools are named `mcp__plugin_fuda_fuda__*`
  instead of `mcp__fuda__*`. Permission rules or notes that name the old
  tools need the new prefix. (Builder's call: the skill, the instructions
  and the hook text name tools by their short name, such as `get_task`,
  never with a prefix, so they work with either registration.)

## 5. Acceptance

- `make ci` green, with tests for the instructions text, `list_projects`
  text, and `fuda agent context` (match in main checkout, match from a
  worktree, no match, server down, project language vs default).
- `claude plugin validate plugins/fuda` passes.
- Before merge, the plugin is installed from the worktree as a local
  marketplace (`claude plugin marketplace add <worktree path>`), because
  the GitHub repository is private and the branch is not on `main` yet.
- Manual check by the owner on this Mac: with the plugin installed, the
  manual `claude mcp add` entry removed and the "Task Registration (fuda)"
  section removed from `CLAUDE.local.md`, a new session in ChronoDawn shows
  the project line at start, the fuda MCP tools are available, and a short
  task (register a follow-up, record a commit) is handled the way it was
  before.
- A fuda task exists for Codex packaging.

## 6. Left to the builder

- Wording of the instructions, the hook output and the skill.
- Whether a bare `fuda` command in `.mcp.json` and `hooks.json` is found
  on PATH when Claude Code is started from a GUI or Paseo. If not, use a
  plugin `userConfig` option for the binary path with default `fuda`.
  Test this before writing the docs.
- Exact package for `fuda agent context` (new `internal/cli/agent.go` is
  the expected place). It uses `internal/client` (`ListProjects`,
  `RefineStatus` exist), with a context deadline for the short timeout.
- Sessions started in a subdirectory of a repository need nothing extra:
  `--git-common-dir` still resolves to the main checkout.
