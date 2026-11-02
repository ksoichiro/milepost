# fuda refine push: tell the owner when a refine finishes, tabs closed

Refines the Web Push design (`2026-11-01-fuda-web-push-design.md`). Where the
two differ, this document wins for refine notifications.

## 1. Intent

A refine run takes a minute or more, so the owner is usually elsewhere when
it ends. Today the open tab detects the end and calls `new Notification()`.
Android Chrome refuses that call (it wants a service worker), and nothing
fires when every tab is closed. The agent notifications already go the other
way: the server sends a Web Push and the service worker shows it. Refine
completion joins that single path.

## 2. Decisions

Made by the owner on the task, not to be reopened:

- One switch. "Notify when an agent needs you" (the push subscription) now
  also covers refine. There is no separate refine switch and no per-kind
  setting on the server.
- Quiet hours (silent delivery) apply to refine pushes like any other.
- A refine interrupted by a server restart (`error_kind` `interrupted`) is
  announced as "refine failed".
- Clicking a refine notification opens the task with `tab=detail`, because
  the result (proposal, applied text) is shown there.
- The in-tab `new Notification()` for refine is removed, with no fallback
  when push is unavailable (as in the push design's non-goals). Toasts for
  runs started from this tab stay.

## 3. Behavior

### 3.1 When

After a refinement reaches its final state and the transaction commits, in
`SucceedRefinement`, `FailRefinement` and `InterruptRefinements` (one event
per interrupted run). The store has a second optional callback,
`SetRefineNotifier`, called after the commit and outside `writeMu`, exactly
like the agent notifier. It receives a `model.RefineFinished`: refinement ID,
display ID, project prefix, task title and outcome.

Outcome is `applied` (succeeded and auto-applied in the same transaction),
`refined` (succeeded) or `failed` (failed or interrupted).

### 3.2 Payload

The text matches the former tab notification:

- title `<display_id> refined`, `<display_id> refined and applied` or
  `<display_id> refine failed`;
- body: the task title (read after the commit, so an auto-apply shows the new
  title);
- tag: the refinement ID.

`Payload` gains `kind` (`agent` or `refine`) and `tab` (`agent` or
`detail`), both set by the server. Agent payloads are otherwise unchanged. The
service worker treats a missing `kind` as `agent` and a missing `tab` as
`agent`, so a push queued by the previous server version still works.

### 3.3 Service worker

- `push` posts `{ type: "<kind>-push", displayId, tag }` to open windows:
  `agent-push` for agents (unchanged) and `refine-push` for refine.
- `notificationclick` builds `?tab=<tab>` from the notification's data
  instead of the fixed `agent`.

### 3.4 Open tabs

The page closes a pushed notification 10 seconds after it arrives when its
task is open, and right away when the task is opened later. This is the
existing agent behavior (`agentPushAlerts.ts`) and now accepts both message
types. The old `unattended` bookkeeping for browser notifications in
`refineTracking.ts` goes away together with `notify()` of refine; the toast
bookkeeping stays.

### 3.5 Preferences

- The "Notify when a refine finishes" checkbox and its `refineNotifications`
  preference are removed. A stored `refineNotifications` value in an old
  browser profile is ignored.
- The push switch is renamed "Notify when an agent needs you or a refine
  finishes". Its hints and quiet hours are unchanged.

## 4. Testing

- Store: each of the three writes calls the refine notifier once with the
  right outcome, and a failed write calls nothing.
- Push: `Enqueue` and `EnqueueRefine` share one queue that never blocks;
  `NewRefinePayload` texts; the sent JSON carries `kind` and `tab`.
- Service worker script: `refine-push` message, `tab=detail` click URL,
  legacy payload without `kind`.
- Page: `agentPushAlerts` closes a refine push for the open task.
- `refineTracking`: no `Notification` is constructed; toasts are kept.
- Preferences: no refine checkbox; push switch label.
