# Agent local files

Design for copying the owner's git-ignored local files into the worktree of an
agent session. It extends agent sessions
(`2026-10-31-fuda-agent-sessions-design.md`, section 4.5 on worktrees). Where
the two differ, this document wins.

## 1. Intent

An agent session runs `claude -p` in a fresh git worktree, and a worktree holds
only tracked files. The owner's `CLAUDE.local.md` (private instructions such as
how to commit and push) and `.claude/settings.local.json` (permission allow
rules) are git-ignored, so the agent never reads them. Rules the owner wrote for
agents silently do not apply to agents started from fuda.

Goals:

- A new worktree gets a copy of the project's local files from the main
  checkout, so the agent sees the same local instructions and permissions as an
  agent started by hand in the repository.
- It works without configuration for the two files above.
- The owner can change the list per project.

Non-goals:

- Symbolic links, or keeping the copies in sync with the originals afterwards.
- A server-wide default list (it can move to Preferences later if it is needed).
- Copying anything into a worktree that is reused as is (resume of a kept
  worktree, see 3.4).
- Copying files that are tracked, or that git does not ignore.
- Copying directories or recursive globs.

Anti-goal: a local file landing in a commit. Every rule below that refuses to
copy exists to prevent that, or to stop a pattern from reaching outside the
repository.

## 2. Decisions

- The setting is per project: `agent_local_files`, a list of glob patterns
  relative to the repository root (`repo_path`).
- The default is `["CLAUDE.local.md", ".claude/settings.local.json"]`. Existing
  projects get it from the migration, so the problem is fixed without any
  configuration.
- An empty list means copy nothing. There is no separate on/off flag.
- Copies, not links, so an agent's edits never reach the owner's originals.
- A match that does not exist is ignored silently. A match that cannot be
  copied is skipped with a warning and never stops the session.

## 3. Design

### 3.1 Data

- Migration `00018_agent_local_files.sql`: `ALTER TABLE projects ADD COLUMN
  agent_local_files TEXT NOT NULL DEFAULT '["CLAUDE.local.md",".claude/settings.local.json"]'`.
  The column holds a JSON array of strings.
- `model.Project` gets `AgentLocalFiles []string` (`agent_local_files`, always
  present, `[]` when empty). Project create and update inputs get it as an
  optional field. On create, omitted means the default. On update, omitted
  leaves the value alone and an array (including `[]`) replaces it.
- The store validates the list and returns `ErrInvalid` (422) for:
  - an empty or whitespace-only pattern,
  - an absolute pattern, or one with a `..` path segment,
  - a pattern `filepath.Match` rejects as malformed,
  - a pattern containing `**` (recursive globs are not supported),
  - more than 50 patterns.
  Duplicates are dropped and surrounding whitespace is trimmed (my call).
- Project export and import carry the field. An import without the key gets the
  default, the same way a missing `refine_auto_apply` defaults to true.

### 3.2 Matching

Patterns use `filepath.Glob` syntax (`*`, `?`, `[...]`), where each `*` stays
within one path segment, evaluated under the repository root. Only regular files
are copied. A directory match is ignored (my call: copying a directory would
need a size limit and a policy for nested ignored files, which nobody asked for).

### 3.3 Copying

`internal/agent` gets a method `Worktrees.CopyLocalFiles` that the manager calls
right after `Create` or `Recreate` succeeds, with the project's pattern list
(my call: a separate method keeps the signatures of `Create` and `Recreate`
unchanged). For each match, in order:

1. Resolve the match and the repository root with `EvalSymlinks`. If the
   resolved match is not inside the resolved root, or the match itself is a
   symbolic link, skip it with a warning. This is the symlink-escape rule.
2. If the destination already exists in the worktree, skip it silently. It is a
   tracked file (the checkout put it there), and a tracked file is never
   overwritten.
3. Run `git check-ignore -q -- <relative path>` in the worktree. If git does not
   ignore the path, skip it with a warning ("not ignored by git, not copied").
   This runs before the copy, so nothing unignored ever appears in the worktree.
4. Create parent directories (mode 0755) and copy the bytes with the source's
   permission bits.

The method returns every skip and error as a list of warning strings. A
failure inside it never fails the session start or resume.

### 3.4 When it runs

- Starting a session (`Manager.Start`): copies into the new worktree.
- Resuming a session whose worktree was removed and is recreated: copies again
  into the new worktree (my call: it is a fresh tree, so it lacks the files
  exactly like a new one). The current project setting is used.
- Resuming a session whose worktree still exists: no copy. The agent may have
  edited its copies, and the owner may have touched the worktree.

The manager reads the pattern list from the project it already loads for
`repo_path`.

### 3.5 Warnings

After the session row exists, the manager records each warning as a
`host/warning` event with `{"message": "..."}` through `AppendHostEvent`, the
event type the host already uses for `EnvWarning`. The Agent tab already shows
it. If the project is archived or `repo_path` is unset, nothing is copied.

### 3.6 Surfaces

- API: `agent_local_files` on project get, list, create and update. The OpenAPI
  file is regenerated.
- Web UI: the project's Settings section gets an "Agent local files" textarea,
  one pattern per line, saved with the other project fields. Help text says the
  files are copied from the repository into each new agent worktree and must be
  git-ignored. An empty textarea saves `[]`.
- CLI: `fuda project update` and `fuda project create` get a repeatable
  `--agent-local-file` flag, and `fuda project show` prints the list. The
  existing project flags are the model for naming and clearing (builder's call
  on the exact clear syntax).
- MCP: `list_projects` returns the field through the shared model. No new tool.

## 4. Tests

- Store: default on create and migration, replace and clear on update, each
  validation error, export and import round trip, import without the key.
- Copy helper (temp git repositories): copies both defaults, ignores a missing
  file, skips a tracked file without overwriting, skips and warns on a file git
  does not ignore, skips and warns on a symlink and on a path that resolves
  outside the root, copies a glob match in a subdirectory, preserves the
  permission bits, empty list copies nothing.
- Manager: a start records `host/warning` for a skipped file and still starts,
  a resume with an existing worktree copies nothing, a recreate copies.
- Web: the textarea saves one pattern per line, and an empty field saves `[]`.

## 5. Left to the builder

- Exact CLI flag names and the clear syntax.
- Where the helper lives inside `internal/agent` and how tests fake `git`.
- Whether the warnings text needs trimming for long paths.
