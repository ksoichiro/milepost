# Plan: files changed view

Spec: `docs/superpowers/specs/2027-01-02-milepost-files-changed-design.md`

- [x] Server: renames, line counts, `binary` and `digest` in the list of changes
  (`internal/agent/worktree_test.go`)
- [x] Server: a deleted file and the patch of a renamed one
  (`internal/agent/worktree_test.go`, `internal/server/api_agent_test.go`)
- [x] `web/openapi.json`, `schema.d.ts` and the runner protocol snapshot
- [x] Web: numbering of both sides, folds and pairs for split
  (`diffLines.test.ts`)
- [x] Web: tree and reading order, Viewed (`tree.test.ts`, `viewed.test.ts`)
- [x] Web: `HunkView` and `FileBody`, used by the File tab too
  (`FileTab.test.tsx`)
- [x] Prototype of the screen, shown to the owner with the File tab as the
  alternative. Chosen: a screen of its own, unified by default
- [x] Web: the screen and the links to it (`FilesScreen.test.tsx`,
  `ChangesPopover.test.tsx`)
- [x] End to end: read, split, pick, mark as viewed, go back, on a desktop and a
  phone (`web/e2e/files-changed.spec.ts`)
- [x] `docs/web-ui.md` and the spec of the file viewer

Files that did not change (spec section 7):

- [x] Runner, server: the list of every file in the worktree, runner protocol 5
  (`internal/agent/worktree_test.go`, `internal/agent/remote_test.go`,
  `internal/server/api_agent_test.go`, `internal/cli/remote_e2e_test.go`)
- [x] Web: "All files" on the screen and the links to it
  (`FilesScreen.test.tsx`, `ChangesPopover.test.tsx`)
- [x] End to end: read an unchanged file on a desktop and a phone
  (`web/e2e/files-changed.spec.ts`)
- [x] `docs/web-ui.md`

## Comments on lines

- [x] Web: comments per session in the browser and the message
  (`lineComments.test.ts`)
- [x] Web: notes below lines in `HunkView`, the editor, the list that sends
  (`FilesComments.test.tsx`)
- [x] Both placements of the editor as screenshots, below the line built first
- [x] End to end: comment in both layouts, reload, send
  (`web/e2e/files-changed.spec.ts`)
- [x] `docs/web-ui.md`
