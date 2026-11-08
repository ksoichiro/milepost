# fuda agent rewind: edit the last message and redo from there

Date: 2026-11-08. Status: implemented.

Extends the agent sessions design (`2026-10-31-fuda-agent-sessions-design.md`).
It lifts the non-goal "editing or deleting past messages" for one case: the
owner's last message.

## 1. Intent

Chat UIs let you fix a message you just sent and continue from there. The
Agent tab had only Interrupt, so a wrong or badly worded message stayed in
the conversation and the agent's work on it stayed in the worktree.

## 2. Decisions

The owner settled these on the task:

- Only the owner's **last** message can be edited, not any past one.
- Worktree files: the **owner chooses** per edit, with a checkbox
  ("Also restore files to before this message"). The default is to keep them.
- The discarded turn is **hidden**, not kept as a branch.

Also decided here:

- Claude Code sessions only. A Codex session answers 422.
- The first message of a conversation cannot be rewound (422): there is
  nothing before it to resume at. The UI does not offer Edit for it.
- A message with images cannot be edited (the form is text only).
- Allowed while the session is `idle` or `stopped`; anything else is 409.

## 3. How it works

Checked against Claude Code 2.1.319 with a throwaway session (2026-11-08):

- `claude --resume <id> --resume-session-at <uuid> --resume-drops-turn <uuid>`
  cuts the transcript back to the entry `<uuid>` and keeps the session ID.
  `--resume-drops-turn` names the prompt of the turn to discard, and claude
  refuses when the discarded range holds anything else (for example a message
  the agent absorbed in the middle of the turn).
- `claude --resume <id> --rewind-files <prompt uuid>` restores the files to
  their state at that prompt. It only knows what Claude Code checkpointed
  (edits by its own tools, not shell commands), and checkpoints are recorded
  only when `CLAUDE_CODE_ENABLE_SDK_FILE_CHECKPOINTING=1`. The host sets
  it for every task session's claude, not for a chat (a chat cannot write
  files and never restores them), so sessions that ran before this change have
  no checkpoints and the restore only warns.

`POST /api/v1/agent-sessions/{sid}/rewind` with `text`, optional `image_ids`
(accepted, the UI sends none) and `restore_files`:

1. `store.AgentRewindPoint` reads the stored events: the last owner `user`
   event, the prompt UUID claude gave it when it replayed it
   (`--replay-user-messages`), and the UUID of the last `assistant` or `user`
   claude event before it. Events hidden by an earlier rewind are skipped,
   since claude no longer has them.
2. The manager stops the host, appends a `host/rewind` event
   (`from_seq` = the owner event's seq) and keeps the cut in memory.
3. It resumes the session. `HostInfo` hands the cut to the new host once
   (`rewind`); the host adds the two flags to `claude`, after running
   `--rewind-files` first when files are to be restored (a failure is a
   `host/warning`, the conversation is rewound either way). A stop request for
   the host cancels the restore with a `host/warning` too.
4. The new message is queued like any message. Commands still queued once the
   old host is gone (a message sent while it was stopping) are failed first,
   so they cannot reach the new host ahead of the edited message.

The timeline drops the events from `from_seq` up to the `host/rewind` event.
They stay in `agent_events`.

## 4. Failed cuts and limits

The turn is hidden before claude has taken the cut, so a cut that does not
arrive is called off with a compensating event:

- If claude refuses the cut, the host exits before claude's `system/init`.
  When the manager stores that `host/exit` (or the sweeper marks the host
  gone), it appends `host/rewind_failed` with `rewind_seq`, the seq of the
  `host/rewind` event. The session still shows as failed.
- The pending cut is in memory: a server restart between the stop and the new
  host's start drops it. The next `HostInfo` finds a `host/rewind` with no
  `host/start` after it and nothing pending, and appends `host/rewind_failed`
  before the new host reads its last seq. That host resumes the full transcript.
- The timeline and `AgentRewindPoint` ignore a `host/rewind` that a
  `host/rewind_failed` names, so the conversation is shown in full again, with
  a line saying the rewind failed.
- A failed session offers no Edit. The owner sends a message, which resumes the
  full transcript, and can edit that message once the session is idle.
- Rewinding the first message would need a fresh conversation ID. It is left
  out.
