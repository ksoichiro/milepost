# Refine Origin Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans. Steps use checkbox (`- [x]`) syntax.

**Goal:** Refine reads a snapshot of `origin`'s default branch and sees related tasks with their pull request states.

**Spec:** `docs/superpowers/specs/2026-11-02-fuda-refine-origin-design.md`

## Global Constraints

- Test first. Never write fuda task IDs into the repository, commits, branch names or PR text.
- No schema change. Only `fuda server run` opens the database.
- Refine never fails because of the snapshot step (spec 2.2).

---

### Task 1: Related tasks in the context and the prompt

**Files:** `internal/model/refine.go`, `internal/store/refine.go`, `internal/store/refine_test.go`, `internal/refine/prompt.go`, `internal/refine/prompt.tmpl`, `internal/refine/prompt_test.go`

- [x] Test (store): `StartRefinement` returns `RelatedTasks` with related, parent and child entries, status names and PR states; capped at 20 tasks and 5 PRs.
- [x] Test (prompt): the related section renders inside `<task_text>`, titles are cut, the unmerged-PR rule appears only with a repository.
- [x] Add `model.RefineRelated` / `RefineRelatedPR`, fill them in the store, render them in the template.

### Task 2: Snapshot of origin

**Files:** `internal/refine/snapshot.go`, `internal/refine/snapshot_test.go`

- [x] Test with real git repositories in `t.TempDir()`: latest origin commit is read when the local main is behind, the checkout is untouched, the directory has no `.git`, fetch failure falls back to `HEAD` with a warning, a non-git directory falls back to the directory itself.
- [x] Implement `snapshotter.Take(ctx, repoPath) (Snapshot, error)` with a per-repository mutex.

### Task 3: Manager wiring and comment text

**Files:** `internal/refine/manager.go`, `internal/refine/comment.go`, tests

- [x] Test: the runner gets the snapshot directory as `workDir`, the directory is removed after the run, an objection reason ends with the checked commit, the warning is a `> Note:` line in the proposal comment.
- [x] Wire `Take` into `Manager.run` and extend `ProposalComment`.

### Task 4: Docs

- [x] Point refine design 4.3 and 4.4 to the new spec, add the spec and plan to `AGENTS.md` status.
- [ ] `make ci`.
