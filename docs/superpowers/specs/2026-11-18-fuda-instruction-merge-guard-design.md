# fuda: confirm before merging changes to agent instructions

Status: approved by the owner's answers on the task (2026-11-17).
Refines section 4.10 of `2026-10-31-fuda-agent-sessions-design.md`.

## 1. Goal

A branch or pull request that changes what agents are told or allowed to do
(CLAUDE.md, skills, hooks, permission rules) must not reach main without the
owner's confirmation. The path that needs guarding is an agent running
`git merge --no-ff` itself (AGENTS.md, "Pull requests and checks while CI is off"), next to fuda's
own Merge and Merge and finish.

## 2. Decisions

- Detection compares the changed file paths with glob patterns. Diff contents
  are not inspected.
- Default patterns: `CLAUDE.md`, `AGENTS.md`, `.claude/**`, `**/SKILL.md`,
  `**/hooks/**`, `.codex/**`. A project can replace the list
  (`instruction_paths`, empty means the default). There is no server-wide
  Preferences entry: the default is built in.
- `*` and `?` stay inside one path segment. `**/` matches any number of leading
  directories, and `dir/**` matches everything below.
- fuda side: a finish candidate gets `instruction_files`, the changed files
  that match. It stays mergeable. `POST .../merge` and `.../finish` refuse it
  with 422 unless `confirm_instruction_changes` is true. The dialogs list the
  files and keep the button disabled until the owner ticks a confirmation. The
  file list comes from `git diff --name-only main...<branch>` in `repo_path`
  (local-merge) or `gh pr diff --name-only` (pull requests). When the list
  cannot be read, the candidate is not mergeable ("Could not check").
- Agent side: the plugin's PreToolUse hook `fuda agent guard` also examines
  `git merge <ref>`, `git pull` and `gh pr merge`, lists the changed files and
  denies the command when any matches. Only the `merge` subcommand counts
  (`git merge-base` and `git merge-file` do not), and the bodies of here-documents
  are not read, since the command only writes them out. Quoted text elsewhere
  is still read, because `bash -c "git merge feat"` runs. The files are those of
  `git diff --name-only HEAD...<ref>`: what the merge brings into the
  checked-out branch. An agent's local main often lags its
  upstream, so the hook also diffs against `main@{upstream}` (or `origin/main`)
  and counts only the files that the ref changes against both bases. Merging
  `origin/main`, or a branch cut from it, is then not stopped for changes the
  upstream already merged. `FUDA_ALLOW_INSTRUCTION_CHANGES=1`, in
  the environment or inline, lets it through when the owner says so. Like the
  task ID check, it fails open when it cannot tell.
- The fuda-workflow skill and AGENTS.md tell agents to stop and ask.

## 3. Not covered

- An agent can still change its own instructions inside its worktree, and
  `restart_agent_session` loads them before any merge. Stopping the merge only
  protects main.
- MCP and the CLI have no merge operation, so they need no check. The CLI has
  no flag for `instruction_paths`: the web settings and the API set it.
