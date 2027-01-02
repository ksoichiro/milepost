# milepost files changed view

Status: implemented. Extends `2026-11-08-fuda-agent-file-viewer-design.md`, which
still describes how a single file is read and the path safety.

## 1. Goal

Read everything an agent session changed in one place, the way the "Files
changed" tab of a pull request works: pick files from a tree, read all diffs in
order, and tick off what has been read, without going back to the Agent tab for
each file. The same screen can list every file of the worktree, to read the code
around a change (section 7).

## 2. Decisions

- **Three separate parts.** The list of files, the selected file, and how a
  file is drawn (diff or whole) do not know about each other. The list is the
  changed files or the whole worktree (section 7).
- **A screen of its own**, not a wider File tab. The owner chose it from
  screenshots of both: next to the task list, split leaves about 300 px per
  side, and on a phone the task header takes the first third of the page.
- **Unified is the default**, also on a wide screen. The owner chose this too.
- **No diff library.** See section 6.
- **No new endpoint for the changes.** The list and the file are already served,
  for a local session and for one on a runner. Both answers get more optional
  fields. Only the list of all files has an endpoint of its own (section 7).
- **The whole file travels with its diff.** The browser folds the unchanged
  lines away, so "expand" needs no request.
- **Viewed is kept in the browser**, per session and per file content. A file
  that changes after it was marked is unmarked.
- **The File tab stays** for paths in the conversation, which may name files
  that did not change. Old `?tab=file&file=<path>&session=<id>` links open it as
  before. It draws the file with the same component and links to the screen.
- **Comments go to the agent as one message.** The owner chose this over one
  message per comment: each message starts a turn, and the agent should see all
  of them before it changes anything.
- **One comment is about one line**, not a range. The owner chose this too.
- **The editor opens right below its line**, in both layouts and on a phone.
- **Comments not sent yet are kept in the browser**, per session, with the text
  of their line. They are not moved when the file changes: a comment whose
  line is gone stands above the changes of its file and keeps its quote.
- A session whose worktree is gone shows nothing, as before.

## 3. How the owner uses it

When: an agent says it is done, or is part way, and the owner wants to read
what it changed before merging or answering.

1. Open the task's Agent tab and press the changes button (the number of
   changed files) in the toolbar. The popover lists the files. "View all
   changes" opens the screen at the top, and a file name opens it at that file.
   A deleted file can be opened too.
2. The screen shows the number of files and the added and deleted lines. On a
   wide screen the file tree is on the left. On a phone "Files" opens it. Typing
   in "Filter files" narrows the tree. Clicking a file scrolls to it, it does
   not hide the others.
3. Scroll through the files. Each has its path, its line counts and its
   changes with three lines around them. "Show N unchanged lines" opens the part
   left out. Nothing here changes the worktree.
4. "Split" puts the old and the new side next to each other, "Unified" goes
   back. The choice is remembered in the browser. On a phone the two sides are
   wider than the view, so the card scrolls sideways and the edge of the new
   side shows that there is more.
5. A Markdown file has "Rendered", which shows the document as it reads now.
   "Diff" goes back.
6. Tick "Viewed" on a file that is done: it collapses and the counter at the
   top moves. If the agent changes the file later, the tick goes away. The arrow
   next to the path collapses a file without marking it.
7. To tell the agent something about a line, press its number. An editor opens
   below the line. "Add comment" (Cmd/Ctrl+Enter) keeps the comment in this
   browser and sends nothing. It can be edited and deleted there. Added,
   deleted and unchanged lines all work, in Unified and in Split.
8. "Comments" with their number appears at the top once there is one. It lists
   them in reading order with the line each is about. Pressing the place goes to
   it. "Send to agent" sends all of them as one message, including text in an
   editor that is still open. The comments then go away here, and the message is
   in the conversation of the Agent tab. When sending fails the reason shows
   there, the comments stay, and the same button tries again.
9. "Refresh" reads the list again. It is also read again when the window gets
   the focus back.
10. To read code that did not change, for example the caller of a changed
    function, press "All files" next to "Changes" at the top. The tree then lists
    every file of the worktree, with the same marks on the changed ones, and its
    directories start closed. Type a part of the path in "Filter files" or open the
    directories, and pick a file. Only that file is shown: whole when it did not
    change, with its changes when it did. "Changes" goes back to the list of
    changes. When nothing changed yet, the changes popover has "Browse all files".
    Comments work on the changes of a file here too, but not on a file shown whole.
11. When done, "Back to Agent" returns to the session to answer or merge.

Large files (more than 500 changed lines), lock files and deleted files start
collapsed and say why. Opening one loads it.

A link may name a file that did not change. It is then shown whole, above the
changed files. A finished session has no worktree any more: the screen says so
and points to the pull request. Comments that were not sent are listed there,
and "Continue with the comments" sends them, which continues the session as a
message in the Agent tab does.

## 4. Server

`GET /api/v1/agent-sessions/{sid}/changes` gains optional fields per file:

| Field | Meaning |
| --- | --- |
| `old_path` | The earlier path of a renamed file (status `R`) |
| `additions`, `deletions` | Changed lines. Absent when unknown or binary |
| `binary` | git sees the file as binary |
| `digest` | Changes whenever the file's content does. Opaque |

Renames are found by git (`--find-renames`), for tracked files only. A file
moved without `git add` shows as one deleted and one untracked file, as git
itself reports it. Lines of an untracked file are counted by reading it, through
`os.Root` and up to 512 KiB. Larger ones have no count.

`digest` is a hash of the content for a file up to 512 KiB, and of the size and
modification time above that. One answer reads at most 32 MiB of files; the
rest get the cheaper digest and no count of untracked lines. A link is hashed by its target and not followed.

`GET .../file?path=` changes in two ways:

- A file the session deleted is no longer a 404. It answers kind `text`, empty
  `content`, `change` `D` and the patch. An old file over the size limit is
  `too_large`, and a binary one is `binary`.
- The patch of a renamed file is made against its earlier path.

An earlier version over 512 KiB is not sent: the patch is then empty, and the
screen says why instead of drawing every line as new.

Path safety is unchanged: the path is cleaned before it reaches git, which gets
it as a literal pathspec after `--`.

### Runners

For the changes, the fields are optional and the job kinds are the same, so they
need no newer runner. The list of all files does (section 7). An older runner reports no counts and no digest, and a rename as
a deletion and an addition. The screen then leaves the counts out, and Viewed
holds until the status of the file changes. A deleted file on an older runner is
served too, since the server asks that runner for the patch the same way.

## 5. Web

Route: `/p/$prefix/files/$sessionId?task=<display ID>&file=<path>&list=all`.
`task` is for the title and the way back. `list=all` lists the whole worktree, and
without it the list is the changes. The URL names a session and a path, not
"changes", so it can also name a file that did not change. It is a
lazy route, so the entry bundle does not grow.

```
FilesScreen        header, way back, source of the list
  FilesView        the bar, the selected file, tree and cards
    FileTree       list + selected path -> onSelect
    FileCard       one file: header, Viewed, collapse, lazy load
      FileBody     kind -> message, image, rendered Markdown or code
        HunkView   the changes with folds, unified or split
        CodeView   the whole file
```

- `tree.ts` turns a list of paths into a tree (chains of single directories
  are joined) and gives the reading order, so the tree and the cards agree.
- `diffLines.ts` numbers both sides, folds unchanged runs and pairs deleted with
  added lines for split.
- `viewed.ts` keeps path and digest per session in `localStorage`, for the 50
  sessions touched last.
- `lineComments.ts` keeps the comments per session in `localStorage`, text in an
  open editor included, and writes the message. `useLineNotes` turns those of a
  file into notes that `HunkView` draws below the lines. `HunkView` knows
  nothing about comments, and the File tab passes none.
- `CommentsPanel` lists and sends them through the existing
  `POST /api/v1/agent-sessions/{sid}/messages`. Offline the button is disabled,
  as in the Agent tab. A comment is removed when the server took the message and
  its text is still what was sent. A reload before the answer leaves the
  comments in place although the agent may have got them.
- A card loads its file when it comes near the view, and the query key holds the
  digest, so a file is read again exactly when it changed.
- The File tab uses `FileBody` too.

The message names the file, the side and the line, and quotes the line:

```
Comments on lines of your changes. The line numbers and the quoted lines are from when each comment was written.

internal/a.go, old line 11:
> left side

Why did this go away?
```

"old line" is a deleted line, counted in the file before the changes. "line" is
every other line, counted in the file as it was when the comment was written.

## 6. Extending CodeView or a diff library

| | Extend `CodeView` | `react-diff-view`, `diff2html` or `@git-diff-view/react` |
| --- | --- | --- |
| Highlighting | The highlight.js setup we have, per grammar chunks | Its own tokenizer setup, or a second highlighter |
| Expanding | Already have the whole file | Needs the source passed in separately |
| Theme | Our tokens | Styles to override, for each palette |
| Unchanged files | Same component draws them | Not covered, a second view is needed |
| Cost | About 200 lines to keep | A dependency to follow |

`CodeView` is extended. The missing parts (folding, pairing, two gutters) are
small and pure functions, and section 7 needs a component that draws unchanged
files anyway.

## 7. Files that did not change

### The list

`GET /api/v1/agent-sessions/{sid}/files` answers `files`, the paths of the
worktree in order, and `truncated` when the list was cut. It holds the tracked
files and the untracked ones that are not ignored (`git ls-files --cached --others
--exclude-standard -z`), so an ignored file is not listed. Listed are regular
files and links. A file that is still in the index but deleted from the worktree,
a submodule and a nested repository are left out. Nothing below `.git` is ever
listed.

The list stops at 50,000 files or 4 MiB of paths, which keeps the answer of a runner
below the size the server takes. The screen says that files are missing.

The list has paths only. What changed comes from the list of changes, which the
screen has already, and the content from `GET .../file`, whose path checks and
512 KiB limit are the same for every file.

A chat has no worktree, which is 422. A session whose worktree is gone has an
empty list, as with the changes.

### Runners

The job kind `git.read.worktree_files` needs runner protocol 5. For a session on a
runner that speaks 4 the endpoint answers 503 with the reason of the job queue
("Runner studio needs a newer milepost for this"). The screen shows that reason in the place
of the list. "Changes" stays there and works as before.

### The screen

- "Changes" and "All files" are in the header, above whatever the list answers, so
  the way back does not depend on it. They replace the history entry, as picking a
  file does.
- `FileTree` gets every path, and the status of the changed ones. Its directories start
  closed, except those above the selected file. At most 300 matches of a filter are
  drawn, with a note of how many more there are.
- Only the selected file is shown. Without one the screen asks to pick one. A changed
  file is the same card as in the changes, with Viewed and comments. "Comments" lists
  those of every file, and going to one picks its file. A file deleted by the session is
  not in the worktree, so it is only in the changes.
- Going to "Changes" keeps the selected file when it changed and drops it otherwise.
- "Refresh" reads both lists and the selected file.

The URL of a file does not change, and links to `?file=` keep working.

## 8. Not covered

Comments on a range of lines, on a whole file or on a file that did not change,
answers of the agent next to the line, syncing comments between browsers, search
in the content of files, ignored files, editing, changes within a
line, ignoring whitespace, sessions whose worktree is gone, syncing Viewed
between browsers.
