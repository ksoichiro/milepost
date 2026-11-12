# fuda Web Push: tell the owner when an agent stops, tabs closed

Status: decisions made by the owner on the task on 2026-11-01. Replaces the
polling notification of `2026-10-31-fuda-agent-notifications-design.md`
(sections 3.4 and 5 and the client half of 3.1 to 3.3). That document wins
where this one is silent: the badges that notify, the label table (3.2) and
the tag format (3.3) are unchanged.

## 1. Intent

The tab notification only works while a fuda tab is open. The owner starts
agents (some at night, by the auto start) and looks at the phone in the
morning, with no tab open. A Web Push notification is delivered by the
browser vendor's push service to the installed service worker, so it
arrives with every tab closed and the screen locked.

Success: with all fuda tabs closed, an agent that becomes Needs you, Your
turn or Failed raises a notification on the owner's Android Chrome, and
tapping it opens that task's Agent tab.

## 2. Goals, non-goals

### Goals

- A push notification for the same transitions as the tab notification
  (agent notifications design 3.1), for every project.
- One path for all notifications: the server sends, the service worker
  shows. The polling notification is removed, so nothing can show twice.
- A Preferences switch per browser to subscribe and unsubscribe.
- Quiet hours per browser: inside the window the notification still
  arrives but without sound or vibration, so the owner finds it in the
  morning.

### Non-goals

- Verification on iOS Safari or the iPhone PWA. The owner has only Android
  (Android 17, Chrome 156). Nothing in the design should block iOS, but it
  is not tested.
- A notification history inside fuda, per-project filters, or different
  rules per state.
- Anything specific to the auto start. A session it starts is a session
  like any other and notifies through the same path.
- Falling back to the tab notification where push is unavailable.

## 3. Behavior

### 3.1 What is sent, and when

The server decides a push is due when a session's badge becomes
`needs_you`, `your_turn` or `failed` and it was something else before
(`working`, another of the three, or no session). The comparison is the
one the client made: same session and same badge is no news, so idle to
stopped does not notify again. Every write that can change a task's badge
takes part. In the code these are `AppendAgentEvents` and
`UpdateAgentSession`, which carry the host-exit path (the unexpected-exit
`failed`, the case the owner most needs at night), reconciliation at
startup and finishing. Session creation starts at the working badge and
never pushes. One shared helper computes the badge before and after inside
the transaction (my call).

"No session" means the task has no session that is not finished, as in the
attention query. A previous finished session counts as none. Finishing a
session removes the badge and never pushes.

The store does not know the sender. It has an optional notifier callback,
set when the server is wired, that receives a small event (session ID,
display ID, project prefix, task title, badge, question flag). The callback
runs after the commit and only hands the event to a buffered queue worked
by a goroutine of the push package, so the caller never waits. On shutdown
queued events may be dropped (my call). The labels (agent notifications
design 3.2) live in the push package, not the store.

There is no "baseline" step: the server sees every transition as it
happens, so a state that was already waiting before a subscription
existed is never announced.

### 3.2 Payload

Title, body and tag are those of agent notifications design 3.2 and 3.3:
`Your turn: FUDA-94`, the task title, tag `agent-<session ID>-<badge>`.
The payload also carries the project prefix and display ID (to build the
click URL) and `silent` (3.4). It is the same for every subscription
except `silent`.

It also carries `needs_you`, the number of sessions waiting for the owner
(badge `needs_you` or `failed`, all projects, tasks and chats) when the push
was sent. The worker passes it to `navigator.setAppBadge` (or `clearAppBadge`
for 0) so the installed app's icon shows the count while no page is open. A
push without the field, from an older server, leaves the badge alone, and so
does a browser without the Badging API. A drop in the count sends no push,
so the badge catches up the next time the app is open.

### 3.3 Service worker

- `push` shows the notification with the given title, body, tag and
  `silent`. It always shows one, because browsers penalize a push that
  displays nothing. `renotify` is off.
- `notificationclick` closes the notification, then focuses an open fuda
  window and navigates it to the task with `tab=agent`, or opens a new
  window at that URL when there is none.
- The URL is built relative to the worker's scope, since fuda may be
  served under a base path (`<base href>` is injected at run time).

### 3.4 Quiet hours

Each subscription stores an optional window: start and end as `HH:MM`
and the IANA time zone name of the browser when it was saved. It is off
by default (no window).

At send time the server takes the current time in that zone. Inside the
window (end exclusive, and a window whose start is later than its end
wraps past midnight) the payload gets `silent: true`, and the service
worker passes it to `showNotification`. Outside it, `silent` is false.
A start equal to the end is treated as no window.

The window is stored with the subscription because it is a property of
the browser (decided by the owner), and applied by the server because a
service worker that hides a push is penalized (3.3).

### 3.5 Open tabs

The service worker shows the notification even when a fuda tab is visible.
The client keeps the attended behavior of the tab notification: when the
task of a notification is open, the notification is closed after 10
seconds, and opening the task later closes it. The trigger is a message:
after showing, the worker posts `{ type: "agent-push", displayId, tag }` to
every open window client. A page whose open task matches closes that
notification after 10 seconds. A page also closes the matching
notifications when the task is opened, both with
`registration.getNotifications({ tag })`, matched by the display ID in the
notification's data (my call).

### 3.6 Preferences

The switch "Notify when an agent needs you" (`agentNotifications`) stays
in Preferences, default off, but now means "this browser has a push
subscription". Turning it on asks for permission, subscribes with the
server's public key and sends the subscription to the server. Turning it
off unsubscribes in the browser and deletes the subscription on the
server. The stored value of the old preference is ignored, since a
permission prompt needs a click.

It shares the hints of the refine option for blocked or unsupported
notifications, plus one: push needs a secure context (HTTPS, or
localhost) and a registered service worker, which exists only in a
production build (`web/src/pwa.ts`). Otherwise the switch is disabled
with that hint.

Under the switch, two time fields (start, end) and a note that the
window uses this browser's time zone. Saving them updates the
subscription. Clearing either removes the window. Every change is a full
`PUT /subscription` that replaces the stored `quiet_*` wholesale (empty
means off), so no second operation exists. The browser also keeps the two
times in its Preferences (`pushQuietStart`, `pushQuietEnd`, "" = off), so
the form can show them and the load-time PUT sends them (my call).

The switch shows the browser's real state, not a stored flag: it is on when
`pushManager.getSubscription()` returns one and permission is granted. On
load, when it is on, the page silently PUTs the subscription again, which
repairs a row the server deleted after a 410 or lost in a reset. If the
subscription's `applicationServerKey` differs from the server's public
key, the page unsubscribes and subscribes again with the current key. A
revoked permission shows the switch off (my call).

## 4. Server

### 4.1 Keys

On first start the server generates a VAPID key pair and stores it in the
`settings` table (`vapid_private_key`, `vapid_public_key`). It is never
regenerated, because that would invalidate every subscription. The public
key is served to the client. The private key must not appear in
`GET /api/v1/settings`, in the OpenAPI schema, in logs, or in the export.
A test must prove the first and the last.

The VAPID subject (a `mailto:` or `https:` contact the push service may
use) is a config value with a default. Check that Android's push service
(FCM) accepts the default during the manual check.

### 4.2 Subscriptions

New table `push_subscriptions`: `endpoint` (primary key), `p256dh`,
`auth`, `quiet_start`, `quiet_end`, `quiet_tz` (empty when no window),
`created_at`, `updated_at`. Adding the migration is part of the work; take
the next free number when implementing, other branches also add migrations.

API (all under `/api/v1/push`, in the style of the other endpoints, with
the actor header like any write):

- `GET /public-key`: the VAPID public key.
- `PUT /subscription`: upsert by endpoint with keys and quiet hours.
- `DELETE /subscription`: by endpoint, 204 also when it does not exist.

### 4.3 Sending

A sender takes the payload and every subscription, sets `silent` for each
(3.4) and posts to each endpoint with a short timeout, in parallel, TTL of
a day, urgency high. A 404 or 410 deletes that subscription. Any other
error is logged with the endpoint host (not the full URL, which is a
secret) and not retried. A failing endpoint must not delay the others.

Unless a library is a poor fit, use `github.com/SherClockHolmes/webpush-go`
(pure Go, no cgo, matches the stack). This is my call, not the owner's.

## 5. Web client

- Remove `useAgentAlerts` polling, its tests and `useAgentAttention`
  where nothing else uses it. Keep `GET /api/v1/agent-sessions/attention`:
  it is a documented endpoint a session list could use later, and removing
  it is not needed here. `attentionLabel` moves to the server (the labels
  of 3.2).
- A worker with custom `push` and `notificationclick` handlers. The
  project uses vite-plugin-pwa's generated worker with `runtimeCaching`.
  Prefer the smallest change, such as `workbox.importScripts` with a
  separate push script, over moving to `injectManifest`. Whatever is
  chosen, the precache, `navigateFallback`, `skipWaiting`, `clientsClaim`
  and the API cache route must keep working, and the existing offline
  behavior tests and `make web-e2e` must stay green (my call).
- The Preferences section of 3.6, and the attended close of 3.5.

## 6. Testing

- Store: transitions that push (each of the three, from working, from
  another waiting badge, from no session), and none for idle to stopped
  or a repeated badge; push is not sent when the transaction fails.
- Quiet hours: inside, outside, wrapping midnight, equal start and end,
  time zones, end exclusive.
- Sender against an `httptest` server: payload and headers, `silent` per
  subscription, 410 and 404 delete, other errors keep the subscription,
  one slow endpoint does not delay another.
- API: upsert, delete (also missing), public key; the private key is in
  neither `/settings` nor the schema nor the export.
- Web: Preferences switch (on, off, blocked, no secure context, no
  service worker), quiet hours save and clear, attended close; the
  worker's click handler as a unit with fake clients. Playwright cannot
  receive real pushes, so no e2e for delivery.
- Manual, by the owner on Android Chrome: all tabs closed, screen locked,
  the notification arrives and opens the Agent tab; inside quiet hours it
  arrives silently; a visible tab does not get two notifications.

## 7. Left to the builder

- Library and exact config key names, migration number, the worker build
  setup (5), the VAPID subject default, package layout of the sender.
- Whether `silent` also needs `vibrate: []` on Android Chrome to be quiet;
  verify on the device.
