# fuda: merge method of "Merge" and "Merge and finish"

Status: approved by the owner's answers on the task (2026-11-08).
Refines section 4.10 of `2026-10-31-fuda-agent-sessions-design.md`.

## 1. Goal

"Merge" and "Merge and finish" run `gh pr merge <url> --merge` for every
selected pull request. Some repositories want squash or rebase merges. The
merge method becomes a setting.

## 2. Decisions

- Three methods: `merge`, `squash`, `rebase`. They map to the `gh pr merge`
  flags `--merge`, `--squash` and `--rebase`. No `ff-only`.
- The effective method of one request is the first one set of:
  1. `merge_method` in the request (the dialog's choice for this merge only),
  2. the project's `merge_method`,
  3. the server-wide `merge_method` from Preferences,
  4. `merge` (today's behavior).
- The project value is empty by default, which means "use the server-wide
  value". The server-wide value is unset by default, which means `merge`.
- The setting applies to pull requests only. The `local-merge` integration
  (`branch:` candidates) always runs `git merge --no-ff` and ignores it.
- `config.toml` gets no new key: the server-wide default lives in Preferences
  (the `settings` table, key `merge_method`) like the other Preferences.
- An unknown method is 422 (`store.ErrInvalid`) wherever it is given: project
  create/update, settings update, finish and merge requests. A request is
  checked before any pull request is merged, because a merge cannot be undone.

## 3. Changes

- Store: migration adds `projects.merge_method TEXT NOT NULL DEFAULT ''`.
  `model.Project.MergeMethod` (`""`, `merge`, `squash`, `rebase`), create and
  update inputs, JSON export/import. `Store.MergeMethod` and
  `Store.SetMergeMethod` read and write the server-wide setting (empty clears).
- Settings API: `merge_method` (stored, nullable) and `merge_method_default`
  (always `merge`) on `GET/PATCH /api/v1/settings`.
- `agent.GitHub.Merge(ctx, url, method)`; `ghCLI.Merge` turns the method into
  the flag. The manager resolves the method once per request from the task's
  project and passes it for every `gh` merge.
- Finish and merge requests accept an optional `merge_method`.
- Web: a "Merge method" select in the project settings (first option "Use the
  default (<effective server-wide value>)"), one in Preferences, and one in the
  Merge and Merge and finish dialogs, preselected with the effective method of
  the project and sent only when the owner changed it.
- Docs: section 4.10 and README no longer say `--merge` is fixed.
