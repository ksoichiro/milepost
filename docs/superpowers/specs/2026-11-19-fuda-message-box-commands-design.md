# Slash commands and shell commands in the message box

Refines section 4.8 of `2026-10-31-fuda-agent-sessions-design.md`. Applies to
every session that has a message box: task sessions, project chats and Ask
chats, on both backends.

## 1. Goal

Claude Code's terminal UI treats a leading `/` as "pick a command or skill"
and a leading `!` as "run this shell command". The message box was plain
text. Give it the two main behaviors.

## 2. Decisions

- Scope is both `/` and `!` (the owner took the recommended option B).
- `/` is a client-side completion over a list claude already prints. The
  text is sent unchanged as a normal message, so claude's own handling of a
  leading `/name` applies. fuda does not expand skills itself.
- `!` is a new host command, `shell`. The host runs the command in the
  session's worktree, so no second execution path exists on the server.

## 3. Slash completion

- The candidates are the `slash_commands` and `skills` arrays of the newest
  `system/init` event of the session. They already cover built-in commands,
  plugin skills and the project's `.claude/commands`. No new API.
- Shown while the text starts with `/` and has no whitespace yet: a listbox
  above the field, filtered by prefix and then substring. ArrowUp/ArrowDown
  move, Enter or Tab insert `/name ` and close, Escape closes (and the next
  Escape blurs as before).
- While the list is open and has an active item, Enter selects instead of
  doing nothing. Cmd/Ctrl+Enter still sends. The IME rule is unchanged: an
  Enter that confirms a conversion never selects or sends.
- A session without an `init` event with these arrays (every Codex session,
  a session that has not started) shows no list. Typing `/` stays plain text.

## 4. Shell mode

- A text whose first character is `!` and that has a command after it is in
  shell mode: the field gets a distinct border and the placeholder/label
  reads "Shell command in the worktree". Images cannot be attached to a
  shell command, so Send is disabled while any is attached.
- Send posts `POST /api/v1/agent-sessions/{sid}/shell` with `{command}`
  (the text after `!`, trimmed, at most 4000 characters). The server queues a
  `shell` command exactly like a message: it resumes the host when needed and
  answers 409/502 like a message does.
- The host runs `sh -c <command>` in the worktree, with the host's
  environment, stdin closed, and a 2 minute limit (the process group is
  killed). It acks the command at once, so the 15 second ack wait does not
  limit the run. When the command ends it records a `host/shell` event:
  `{command, output, exit_code, duration_ms, timed_out, truncated}`.
  `output` is stdout and stderr interleaved, cut to the first and last
  16 KiB each when longer than 64 KiB.
- The conversation shows the event as one collapsed line
  (`! git status`, exit code and duration) that expands to the output.
- Context for the agent: the host keeps the results of shell commands that
  the agent has not seen. Before it writes the next `message` to claude it
  puts them in front of the text, as
  `The user ran these shell commands in the worktree:` followed by each
  command, exit code and output. The recorded owner event keeps the typed
  text only. The notes live in the host, so a host that exits before the
  next message loses them; the output stays in the conversation.
- Chats (project chat and Ask) restrict the agent's own tools, but a shell
  command is typed by the owner, so it is allowed there too. It runs in the
  chat's directory with the owner's access, and the label says so.
- Like every action that runs commands, the shell mode is unavailable
  offline and when agent sessions are unavailable (the box is replaced by
  the reason then, as today).
- A shell command does not start a claude turn, and the session state does
  not change.

## 5. Not included

- Built-in commands that need a terminal (`/model`, `/config`) are listed
  because claude lists them, and claude decides what they do in `-p` mode.
- No history recall with the up key, no `!` completion.
