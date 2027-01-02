# fuda agent file viewer

Status: implemented. First item of the "Later stages" list in
`2026-10-31-fuda-agent-sessions-design.md`. Reading all changes of a session at
once is described in `2027-01-02-milepost-files-changed-design.md`.

## 1. Goal

Open a file of a session's worktree inside fuda and read it, for example a
design document the agent asks the owner to review. Section 5 of the sessions
design left this out because copying the worktree path to a terminal was
enough. It stays read only: editing is out of scope.

## 2. Decisions

- The file opens in its own detail tab ("File"), not in a modal. The tab
  exists only while a file is open (`?tab=file&file=<path>&session=<id>`) and
  "Back to Agent" closes it.
- Markdown files are rendered with the existing `Markdown` component. Every
  other text file is shown as monospace text with syntax highlighting
  (highlight.js, each grammar loaded on demand so the entry bundle does not
  grow; an unknown extension stays plain). A file that changed against the
  session base is drawn whole, with added lines and deleted lines (in place)
  tinted, and the code of both is highlighted. Fenced code blocks of the
  `Markdown` component use the same highlighting.
- Links to a file come from three places: the rows of the Changes popover
  (they open the files changed screen, also for a deleted file), the
  expanded body of a Read / Edit / Write / MultiEdit / NotebookEdit tool call,
  and paths written in the assistant's text (plain or in inline code, not in
  fenced blocks).
- The file shown is read when the tab opens. It does not follow later edits.
- A finished session, or one whose worktree directory is gone, has nothing to
  show (the same condition under which `Changes` is empty). After a Recreate
  (sessions design 4.5) the worktree is shown as it is then.

## 3. API

`GET /api/v1/agent-sessions/{sid}/file?path=<relative path>`, behind the same
`agentGate` and token as the other agent session endpoints.

Response: `{path, kind, size, content, change, diff}`. `kind` is `text` (content set),
`binary` (a NUL byte or invalid UTF-8) or `too_large` (over 512 KiB). The last
two return no content.

For a `text` file, `change` is its status against the session's base commit
(`A`, `M`, `R`, `D`, or `?` for an untracked file) and empty when unchanged. A
deleted file is `text` with empty content and its old lines in `diff`. `diff`
is `git diff <base> -U<large> -- <path>`, so the single hunk holds the whole
file with deleted lines in place. An untracked file has no `diff`: every line
is new. A git failure leaves both empty and does not fail the read.

### 3.1 Path safety

The path must be relative, non-empty, free of `..` segments and not `.git`
(compared case-insensitively) or inside it (a worktree's `.git` is a pointer
into the main repository). The file is opened through `os.Root` on the
worktree, which resolves links step by step and refuses to leave the root. That
keeps the intent of the local files design (3.3) without a check-then-open race.
The open is non-blocking and only a regular file is read. A link with an
absolute target is refused even when the target is inside the worktree, while
relative links inside work.

| Case | Status |
| --- | --- |
| absolute path, `..`, empty, `.git`, a directory, a chat session | 422 |
| missing file that the session did not delete, a link that leaves the worktree, finished session, worktree gone | 404 |

A link that leaves the worktree is a 404 so the response does not tell whether
its target exists.

## 4. Web

- `useAgentFile` reads the endpoint; a 4xx answer is not retried.
- `AgentTab` provides `OpenFileProvider` (the opener and the worktree path) to
  the conversation. Outside it, paths stay plain text.
- `filePaths.ts` decides what is worth a link: a path under the worktree
  (absolute paths are made relative), with an extension, and either a directory
  part or a well-known extension. The server still checks every path.
- `remarkFileLinks` turns such paths in text into `milepost-file:` links, which
  `AgentMarkdown` renders as buttons. The `Markdown` component takes extra
  remark plugins and a `urlTransform` for this.

`CodeView` draws every text file as one row per line, with a line number in a
gutter that is not selectable. Numbers are those of the new file: a deleted
line has an empty gutter, and a wrapped line keeps its single number. Markdown
files are rendered, not numbered.

Opening a file leaves the Agent tab, so the conversation is rebuilt (stream
reconnect, scroll position) when the owner goes back. This is accepted.

## 5. Not covered

Editing, following a file as it changes, files outside the
worktree, relative links between rendered Markdown files.
