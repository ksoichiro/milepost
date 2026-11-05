# fuda branch tracking implementation plan

Spec: `docs/superpowers/specs/2026-11-06-fuda-branch-tracking-design.md`.
Test first, one commit per task, `make ci` before the last commit.

- [x] 1. `internal/gitstate`: merge-state evaluation (spec 3.3) against real
      temporary git repos (merged via `--no-ff`, unmerged, fresh branch,
      deleted branch with SHA, squash stays `branch`, origin/main missing,
      timeout and error paths).
- [ ] 2. Store and API: migration `task_branches` and `projects.integration`,
      `RecordBranch`/`RemoveBranch`, `TaskDetail.branches` with merge state
      (gitstate injected), export/import, REST endpoints, OpenAPI regenerated
      (`make ci` openapi-check), `integration` on the project API with 422.
- [ ] 3. Client, CLI (`fuda branch`), MCP `record_branch`, local filling, plugin
      skill and `finishNote` text, session auto-record (start and before
      worktree removal).
- [ ] 4. Local merge: finish candidates and merge for `integration:
      local-merge` (spec 3.5), `prMerged` treats merged branches as merged.
- [ ] 5. Web: Branches section in task detail, integration select in project
      settings, branch candidates in the finish dialog, e2e/unit tests.
- [ ] 6. Docs: AGENTS.md temporary workflow, PR design non-goal pointer.
