# fuda agent notifications: tell the owner when an agent stops

Status: decisions made by the owner on the task on 2026-10-31. Refines
the agent sessions design (`2026-10-31-fuda-agent-sessions-design.md`,
"Later stages" and 4.6) and reuses the refine notification of the refine
design (`2026-10-25-fuda-refine-design.md`, 4.1), which win where this
document is silent.

## 1. Intent

An agent turn takes minutes, and the owner is usually doing something
else when it ends. The task list badge says "Your turn" or "Needs you",
but only to someone looking at it. This raises a browser notification
when an agent stops and waits for the owner, wherever fuda is open in a
tab.

## 2. Goals, non-goals

### Goals

- A browser notification when the badge of a task (4.6) changes to
  Needs you, Your turn or Failed, for every project, from any screen,
  in a hidden tab too.
- Clicking it opens the task's Agent tab.
- Its own on/off preference, separate from the refine one.

### Non-goals

- Web Push (a notification with every fuda tab closed, the PWA on the
  iPhone). It needs keys, stored subscriptions and a sender on the
  server, and is tracked as a separate task.
- A toast. The owner who is looking at fuda sees the badge change.
- A cross-project session list in the UI. The endpoint below could feed
  one later.

## 3. Behavior

### 3.1 What notifies

The client keeps the badge it last saw for each task. A notification
fires when a task's badge becomes `needs_you`, `your_turn` or `failed`
and it was something else before (`working`, another of the three, or
absent because the session had just been created). The first response
after the page loads, or after the preference is turned on, only sets
the baseline: states that were already waiting do not notify.

`idle` and `stopped` share the Your turn badge, so a session going from
idle to stopped (the host's idle timeout) does not notify again.

### 3.2 Text

Title: the state label, then the task ID, so the label survives when the
system cuts a long title: `Your turn: FUDA-94`. Body: the task title.

| badge | label |
|---|---|
| needs_you, pending request is AskUserQuestion | Question |
| needs_you, otherwise | Approval needed |
| your_turn | Your turn |
| failed | Failed |

These are the tab labels of 4.6, except that stopped reads Your turn
like its badge.

### 3.3 Click, attended, several tabs

As refine 4.1:

- Clicking focuses the tab, closes the notification and opens the task
  with `tab=agent`.
- If that task's detail is open when the notification fires, it closes
  itself after 10 seconds. Otherwise it stays, and opening the task later
  closes it.
- The tag is `agent-<session ID>-<badge>`. Several tabs announcing the
  same change yield one notification. A later change to the same badge
  replaces one the owner has not closed yet.

### 3.4 Preference

"Notify when an agent needs you" in Preferences, default off, stored as
`agentNotifications` next to `refineNotifications` (web design 4.13).
Turning it on asks the browser for permission. It shares the hints of the
refine option: blocked or unsupported keeps it off. While it is off, the
client does not poll.

## 4. API

`GET /api/v1/agent-sessions/attention` returns, for every task that has
a session that is not finished, the newest such session: the same row
the list badge describes.

```json
{
  "items": [
    {
      "session_id": "01...",
      "display_id": "FUDA-94",
      "project_prefix": "FUDA",
      "title": "...",
      "badge": "your_turn",
      "question": false,
      "started_at": "2026-11-14T05:02:38Z"
    }
  ]
}
```

`badge` uses the mapping of the task list (`working`, `needs_you`,
`your_turn`, `failed`). `question` is true when the badge is `needs_you`
and the newest `control_request/can_use_tool` event of the session asks
for `AskUserQuestion`. `started_at` is when the session was created. The
rail and the top bar count the `working` task items with it and list them
with their run time, so the owner sees how many agents run on this machine
(chats and sessions that wait for the owner are left out). Next to it, an
attention indicator lists the `needs_you` and `failed` items of every
project, tasks and chats alike (the ones the rail's per-project counts
show), each with the label a notification would use (`Approval needed`,
`Question`, the `reason`, or `Failed`). A task row opens the task, a chat
row opens the chat (`/p/<prefix>/ask/<session id>`). It is hidden when no
session waits. Items are ordered by task display ID. The
endpoint is read-only and works whether or not agent sessions can be
started (no token check), like the task list's `agent_state`.

## 5. Polling

The web client polls the endpoint from the app layout, as it polls
refine status: every 10 seconds while some badge is `working`, every 30
seconds otherwise, in hidden tabs too (`refetchIntervalInBackground`),
because the notification is for the owner who is elsewhere. Only while
the preference is on and permission is granted.

## 6. Testing

- Store: the query returns the newest non-finished session per task with
  the badge mapping, and `question` from the newest permission request.
- Server: the endpoint returns the store's rows.
- Web: notifications for each transition and none for the baseline, the
  labels, the tag, click navigation to `tab=agent`, closing after 10
  seconds when the task is open, closing when the task is opened later,
  no polling while off, and the Preferences toggle.
