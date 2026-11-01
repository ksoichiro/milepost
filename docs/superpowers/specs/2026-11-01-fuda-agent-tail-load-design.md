# fuda: open long agent conversations from the end

Date: 2026-11-01. Status: approved, not implemented.

This refines the agent sessions design
(`docs/superpowers/specs/2026-10-31-fuda-agent-sessions-design.md`),
section 4.8 (Agent tab, "Conversation" and "Live updates"), and wins where
they differ.

## 1. Intent

The owner opens a task's Agent tab mostly because the list badge says
"Needs you" (a permission or question card waits) or "Your turn" (the
turn ended and the result is there). Both things sit at the end of the
conversation. On the phone (Android Chrome), a long session takes about
five seconds before anything shows, cards and input box included, so the
owner cannot answer or read the result right away.

Measured on the production database (2026-11-01): the longest sessions
hold 1,000 to 1,800 events, 2.7 to 4.4 MB of JSON. In the largest one,
tool results (`user` events) are 2.4 MB and `assistant` events 1.2 MB.
Today the client fetches all of it from seq 0 in pages of 500, one page
after the other, before it opens the live stream. Each page is parsed,
written to the service worker cache and rendered again in full. The
server does not compress responses. Both the transfer and the rendering
grow with the conversation.

## 2. Goals, non-goals, anti-goals

### Goals

- Opening the Agent tab shows the end of the conversation (pending
  cards, the last result, the input box) after one small request,
  whatever the length of the conversation.
- Older parts load by themselves when the owner scrolls up, without the
  view jumping.
- The owner can see that the conversation is loading, at first and while
  older parts come in.
- API responses travel compressed.

### Non-goals

- Virtualized rendering of the conversation. Loading from the end keeps
  the first render small; a conversation scrolled all the way back
  renders in full as today.
- Trimming or summarizing stored payloads (tool results stay as stored,
  truncated at 64 KiB by the host as today).
- Changing the CLI, the MCP tools or the export. None of them read
  events.

### Anti-goals

- A pending card or the last result missing from the first view. That
  is the whole point.
- The view jumping while older events are prepended, or the conversation
  showing events of a turn out of order.
- Losing events between the first fetch and the live stream.

## 3. Decisions

### 3.1 API: newest events first

`GET /api/v1/agent-sessions/{id}/events` gets two optional query
parameters next to `after` and `limit`:

- `before`: only events with a smaller seq. `0` (the default) means no
  upper bound. Seqs start at 1, so `0` is never a real bound.
- `latest`: when true, the response holds the newest `limit` events of
  the range instead of the oldest. The events stay in ascending seq
  order in the response either way.

With all three, the range is the open interval (`after`, `before`) and
`latest` picks its newest `limit` events. `limit` keeps its default
(500) and cap (5000).

So the first view asks `?latest=true&limit=200`, and each older page
asks `?latest=true&before=<oldest seq loaded>&limit=200`. The existing
`after` paging keeps working unchanged (the host and any older client).
The store does this in one query (`ORDER BY seq DESC LIMIT ?`, reversed
in Go). The OpenAPI document and the generated web types are updated.

### 3.2 Client: tail first, then the stream, then older on demand

`useAgentStream` changes its start:

1. Fetch the newest page (`latest=true`, 200 events) and show it.
2. Open the live stream right away with `after` = the newest seq of that
   page. Reconnects go on from the last seq seen, as today, so nothing
   between the fetch and the stream is lost.
3. Older pages are fetched only when the timeline asks for them, one at
   a time, with `before` = the oldest seq loaded. A page shorter than the
   limit means the start of the conversation is reached. The hook
   reports whether more older events exist and whether a page is
   loading, and exposes a function to load the next older page.

`buildTimeline` keeps working on whatever events are loaded; it is pure,
so a prepended page simply rebuilds it. Effects on the existing rules:

- A card is answered only by a later owner `control_response`, and the
  pending check compares against the newest result. Both lie after the
  card, so a card in the loaded part is judged right.
- A tool result whose tool call is not loaded yet is dropped until the
  call is loaded, as the builder already does for an unknown tool ID.
- Subagent events whose parent tool call is not loaded yet show at the
  top level (the builder's existing fallback) and fold under the call
  once it is loaded. Hiding them instead would hide a long running
  subagent's current work, which is worse than a one-time move.
- Turn-end refetching keys on the newest result and does not change
  when older pages arrive.

### 3.2a Loading older pages without a scroll

The first page holds 200 raw events, so it can miss things the view
needs. After the first page renders (the owner can already act on what
is there), the client keeps loading older pages in the background, one
at a time, while any of these holds and the start is not reached:

- **A pending card may be further back.** The session is
  `requires_action` and no pending card is loaded. A subagent or a
  parallel tool can write many events after a request.
- **The context meter lacks its inputs.** `contextUsage` in
  `web/src/features/agent/usage.ts` needs the newest top-level assistant
  event with usage and a `result*` event with `modelUsage`. In the middle
  of a long first turn, neither may be in the first page. Until they are
  loaded the meter shows "—" as it does before any usage.
- **The loaded part does not fill the view** (3.3). This also covers a
  first page that renders almost nothing, for example 200 tool results
  whose calls are further back.

In the worst case (a single long first turn) this loads the whole
conversation as today, but after the first view, not before it.

### 3.3 Timeline: loading older and keeping the view

- When the owner scrolls to within 300px of the top and older events
  exist, the timeline asks for the next older page. While the loaded
  part does not fill the view (a short first page), it keeps asking
  until the view is filled or the start is reached, so a scroll position
  to trigger the next load always exists.
- Prepending keeps what the owner reads in place: before the new items
  render, the timeline notes the distance from its scroll position to
  the bottom, and after layout restores it. The existing follow rule
  (stay at the bottom while within 40px of it) is unchanged.

### 3.4 Loading indicators

- Before the first page arrives, the timeline shows "Loading
  conversation…" in place of the items. The toolbar, the activity bar and
  the input box render at once, as today; the input box does not wait
  for the conversation.
- While an older page loads, a small "Loading earlier…" line shows at
  the top of the timeline.
- When the first fetch fails while offline, the service worker's cached
  answer (NetworkFirst) is used as for every other read. The cached
  newest page can be old; the stream then fills in from its newest seq,
  so no cache busting is needed. Otherwise the hook retries with the
  existing backoff.

### 3.5 Compression

The API router (`r` in `internal/server/server.go`) compresses responses
with chi's `middleware.Compress` for JSON (and the other text types of
its default list). The SSE stream (`text/event-stream`) is not in the
list and stays uncompressed, so events still arrive one by one. The
`/mcp` mount is outside that router and stays as it is. The in-process
client used by the MCP tools sends no `Accept-Encoding`, so it gets
plain responses.

## 4. Testing

- Store and API: `latest` returns the newest `limit` events in ascending
  order; `before` bounds the range; both combine with `after`; the old
  paging is unchanged.
- Server: a JSON response is gzip encoded when the request accepts it;
  the stream is not, and still delivers each event as it is written.
  The stream route needs no special case beyond that.
- Web unit tests: the hook fetches the newest page first, opens the
  stream from its newest seq, loads older pages on request with the
  right `before`, and reports when the start is reached. The timeline
  shows the loading lines.
- e2e (Playwright): a session with more events than one page opens with
  its last item and pending card visible, and scrolling to the top loads
  the earlier part without moving the item in view.

## 5. Calls made by the builder (Claude), not by the owner

- Page size 200 events for both the first and the older pages.
- The 300px threshold for loading older pages.
- Compression on the API router with chi's middleware and its default
  types, added without the owner asking for it, because the transfer is
  half of the measured cost.
- Showing orphaned subagent events at the top level until their parent
  is loaded (3.2).
- Loading older pages in the background for a pending card, the context
  meter and a short view (3.2a), rather than accepting a missing card or
  a blank meter, or moving the context figures to the server.
