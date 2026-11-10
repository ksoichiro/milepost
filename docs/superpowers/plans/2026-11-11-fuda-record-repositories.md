# Record repositories plan

Spec: `docs/superpowers/specs/2026-11-11-fuda-inbox-design.md`, section 8
(slice 5). Independent of slices 1 to 4. The inbox flag does not exist yet,
so "not for the inbox" is left to slice 2, which adds the check to the
create endpoint.

- [x] Config: `[repos] dir` (default `~/.fuda/repos`), env `FUDA_REPOS_DIR`,
  `~/` expanded and made absolute like `agent.worktree_dir`. Previews and the
  e2e server point it into their data directory.
- [x] Migration 00043: `projects.repo_managed`, `projects.repo_clone_url`.
  Model, scan, create, update, export and import carry both. A hand edit of
  `repo_path` clears both.
- [x] Store: `SetProjectRepository` records path, managed flag, clone URL and
  (without URL) `integration = local-merge`; 409 when the project already
  has a `repo_path`.
- [x] Package `internal/repos`: URL check (https, ssh, scp-style; no leading
  `-`), per-project lock, `Create` (init with README commit, or clone with
  `GIT_ALLOW_PROTOCOL=https:ssh`, no terminal prompt), refusal of an existing
  directory, cleanup of a failed attempt, `EnsureCheckout` for a missing
  clone.
- [x] API: `POST /api/v1/projects/{prefix}/repository` with optional `url`,
  503 without a repos manager. OpenAPI regenerated.
- [x] Agent manager: task start and chat start call `EnsureCheckout` before
  checking the directory.
- [x] Web: project settings "Create repository" with an optional remote URL
  for a project without a path, and the backup note for a managed one.
