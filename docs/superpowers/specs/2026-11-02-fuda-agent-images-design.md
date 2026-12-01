# fuda agent images: design

Date: 2026-11-02. Status: implemented.

Refines `2026-10-31-fuda-agent-sessions-design.md` (sections 4.2, 4.3 and
4.8) and removes "Image attachments in messages" from its non-goals.

## 1. Why

The owner debugs UI problems and mod behavior (for example a Minecraft
game screen) and wants to show the agent a screenshot and have it fix what
it sees. Today the Agent tab input is a plain textarea and the message API
takes only `{"text"}`, so a screenshot has to be described in words or
saved to disk by hand.

The main flow is one way: the owner sends images, the agent reads them.
Showing images that the agent sends back is a small secondary feature.

## 2. Goals and non-goals

Goals:

- Attach images to a message in the Agent tab input box, by drag and drop,
  the file picker, or paste from the clipboard.
- The agent receives the images and answers about them.
- Sent images appear in the conversation as thumbnails that open at full
  size. They are still there after a page reload and after the session is
  resumed.
- An image block in an assistant reply is shown the same way.

Non-goals:

- Attaching images in the Start agent dialog (the first prompt) was a
  non-goal at first. It was added later, see "Images on the first prompt"
  at the end of this document.
- Attaching images to task bodies or comments. That is a different
  feature (Markdown rendering, a different store) and gets its own task.
- Phones. Safari and PWA attachment is not tested and not designed here.
- Editing, cropping or annotating images in the browser.
- CLI and MCP support for sending messages with images. Sending a message
  is web-only today and stays so.

Anti-goal: base64 data in `agent_events`. It would be cut by `Truncate`
or bloat the database. Events carry references only.

## 3. Verified fact: claude accepts image blocks

A spike on 2026-11-02 piped this line to
`claude -p --input-format stream-json --output-format stream-json --verbose`:

```json
{"type":"user","message":{"role":"user","content":[
  {"type":"text","text":"What color is this image? Answer in one word."},
  {"type":"image","source":{"type":"base64","media_type":"image/png","data":"..."}}]}}
```

claude read the image and answered correctly (a 1x1 red PNG gave "red").
So `stream.UserMessage` only has to emit a content array.

## 4. Design

### 4.1 Storage (owner's call: files, not base64 in events)

Images are files under the data directory:

```
<DataDir>/agent-images/<session id>/<image id>.<ext>
```

The image id is the lowercase hex SHA-256 of the bytes plus the extension
of the detected type (`<hex>.png`, `.jpg`, `.gif`, `.webp`), so the same
screenshot sent twice is stored once and the media type and the file
name follow from the id alone, without a glob or a table. The server
accepts only ids that match `^[0-9a-f]{64}\.(png|jpg|gif|webp)$`, which
also rules out path traversal.

Pros of files over base64 in `agent_events.payload`: no `Truncate`
exception, the events table and its tail-loading API stay small, and
the browser can cache `GET` responses. Cons: a second thing to clean up
and to keep in sync with the session. There is no new table and no
migration. Lookup is by path.

Cleanup (my call): the directory is removed by the same pass that removes
the session's spool files, 7 days after the session finishes (spec 4.3).
Images uploaded but never sent live in the same directory and go with it.
The pass also walks the image directories on their own, so an image
uploaded to a finished session whose spool is already gone is removed by
the next pass. The rule is the spool's: a finished session past the
retention, a chat stopped or failed for as long, and a session the store no
longer has once all its images are as old. A session being resumed is
skipped. An
abandoned upload in a session that never finishes stays as long as the
session does. That is acceptable for a single owner, so there is no
separate orphan sweep.

### 4.2 Upload and send API

Two steps, so the message body stays small and the browser can show
progress and a thumbnail before sending:

1. `POST /api/v1/agent-sessions/{sid}/images`. The body is the raw image
   bytes (no multipart, no base64). The server detects the type from the
   magic bytes and ignores the `Content-Type` header. It accepts PNG,
   JPEG, GIF and WebP only (SVG is refused, it can carry script). It
   stores the file and returns `{"id", "media_type", "size"}`. Errors:
   422 for an unsupported type or a file over the limit (3.5 MB, so a
   body between 3.5 MB and 4 MiB gets 422), 413 above the 4 MiB body
   limit, 404 for an unknown session.
2. `POST /api/v1/agent-sessions/{sid}/messages` gains an optional
   `image_ids: string[]` (at most 5). `text` becomes optional when
   `image_ids` is not empty, so an image-only message works. The server
   rejects an empty request and ids that are not in the session's
   directory.
3. `GET /api/v1/agent-sessions/{sid}/images/{id}` serves the file with
   the stored media type and `Cache-Control: private, max-age=31536000,
   immutable` (the id is a content hash).

The upload endpoint needs its own body limit (`MaxBodyBytes`, 4 MiB,
see 4.3), set explicitly like `agentEventsBodyLimit` in
`api_agent_host.go`. The message endpoint keeps the framework default
because it now carries ids only. These endpoints sit behind the same
`agentGate` and bearer token as the other agent endpoints.

The SPA authenticates with an `Authorization: Bearer` header added by a
middleware in `web/src/api/client.ts`, not with a cookie. An `<img src>`
cannot send that header, so the web UI fetches images through the
authenticated client as blobs and shows object URLs. A small hook caches
the object URL per image id for the page's lifetime (so a thumbnail is
fetched once, even when the timeline re-renders) and revokes the cached
URLs when the page is hidden for good (`pagehide`), not on unmount,
because rows remount as the owner scrolls and the cache must survive. Images load only when their row is near the viewport, so a long
conversation does not fetch everything at once. The `Cache-Control`
header still helps the browser's HTTP cache across reloads.

### 4.3 Limits (owner's call, the numbers are my proposal)

- Formats: PNG, JPEG, GIF, WebP. PNG is the one that must work first.
- Up to 5 images per message (no cap across a conversation), up to
  3.5 MB each as raw bytes after the browser has processed them. The
  Anthropic API's per-image limit is 5 MB and I could not confirm
  whether it counts raw or base64 bytes. Base64 adds a third, so 3.5 MB
  raw stays under 5 MB either way. The upload body limit is 4 MiB.
- The browser downscales a PNG, JPEG or WebP whose long edge is over
  2000 px to 2000 px and re-encodes it (PNG stays PNG, JPEG and WebP at
  quality 0.9). A PNG stays PNG unless the result, or an original of
  2000 px or less, would be over the limit. It is then re-encoded once as
  JPEG at quality 0.9, which loses transparency, and refused if it is
  still too large. The model scales larger images down anyway, so nothing
  useful is lost and uploads stay small. A GIF is sent as is, because
  re-encoding would drop the animation, and is refused if over 3.5 MB.
  A file that is still over 3.5 MB after downscaling is refused with a
  message in the input box.
- The server enforces the type and the size. The browser limits are for
  convenience.

### 4.4 Sending to claude

`stream.UserMessage` gets a variant that takes text plus image ids and
writes `content` as an array: a `text` block (omitted when the text is
empty) followed by one `fuda_ref` image block per id (the form below). A
second function in `stream` converts a reference line into the line for
claude, given the image bytes, with base64 `image` blocks as in section
3. The plain-string form stays for text-only messages, so existing
events and tests do not change.

The host is a separate process. It polls `GET .../commands` over HTTP and
receives each command as JSON (`model.AgentCommand.Line` is `[]byte`, so
JSON adds another base64 layer). Sending base64 image data through that
path would inflate five images into tens of megabytes and the poll
response has no body limit planned for it. So the command carries
references only:

```json
{"type":"user","message":{"role":"user","content":[
  {"type":"text","text":"..."},
  {"type":"image","source":{"type":"fuda_ref","id":"<hex>.png","media_type":"image/png"}}]}}
```

`Manager.Send` validates the ids against the session's directory when the
message arrives (so a missing file is a 422 for the owner at once) and
pushes this reference line. The queue is in memory and drops a command
after the 15 second ack wait, so nothing large waits in it and nothing
survives a restart. When the session has to be resumed first, the files
are still on disk, because they live as long as the session's spool.

The host, in `write` (`host.go`), turns each `fuda_ref` block into an
`image` block with a base64 `source` by fetching the bytes from
`GET .../images/{id}` with its existing credentials, then writes the line
to claude. It records the reference line it received as the owner event,
not the line it wrote. Owner events are not passed through `Truncate`
and the references are tiny. If a fetch fails, the host does not write
the message and records a `host` warning event that says which image
failed. It leaves the command unacked, so the owner's send ends in the
existing "not reachable" error after the 15 second ack wait.

claude echoes the user message back (`--replay-user-messages`) as a
`claude`-sourced `user` event. Whether the echo of an array content
keeps the image blocks was not checked in the spike. If it does, the
base64 data would be cut by `Truncate` and would bloat the table. My
call: the host runs every claude-sourced line through the same extractor
as in 4.5 before `Truncate`, so an echoed image becomes a `fuda_ref`
block as well. The upload is content-addressed, so it finds the file
already present and writes nothing new. Echoes are still stored as
today and `timeline.ts` still ignores them for display, so turn
detection and event counts do not change. The builder verifies the echo
shape with a recorded line and writes the test from it.

Resume needs nothing extra. claude keeps the images in its own
transcript, and the files stay in the data directory.

### 4.5 Images in assistant replies

An `image` block with a base64 source in an assistant event would also be
cut by `Truncate`. Before the host uploads any claude-sourced line (this
extractor also handles the echo in 4.4), it extracts such blocks: it
decodes the data, posts it to the images endpoint (the host talks HTTP
with its existing credentials, like it does for events), and replaces
the block with the same `fuda_ref` form. The extractor runs before the
line is queued for upload, so event order is kept. If the upload fails
or the data is not an accepted type or is over the limit, the block is
replaced by a text block saying an image was dropped, so the event stream
never holds a corrupt payload.

This is the second, smaller part of the work and can ship in the same
pull request after the input side works. claude rarely emits images, so
it is verified with a unit test on a recorded line and not by a live run.

### 4.6 Web UI

Input box (`MessageBox.tsx`):

- Drop target on the whole box, a paste handler on the textarea, and an
  attach button that opens the file picker (`accept` for the four types,
  `multiple`).
- Each file is processed (downscaled), uploaded at once, and shown as a
  thumbnail with a remove button. A failed upload shows the error on the
  thumbnail. Send is disabled while an upload is running.
- Send passes `image_ids`. The box clears text and thumbnails on success.
  An image-only message is allowed.

Timeline (`timeline.ts` and the renderer):

- The `owner` item gets `images: {id, mediaType}[]`. The check that skips
  owner items with no text is relaxed to "no text and no images".
- A new `image` item kind for an image block in an assistant reply.
- Thumbnails have a max height (about 160 px for owner messages, 320 px
  for replies), `alt` text such as "Attached image", and open the full
  image in a dialog on click. Keyboard and screen reader use follow the
  existing dialog conventions.
- A tool result that carries images (the Read tool on a PNG, an MCP tool)
  shows them as thumbnails under the result text when the tool row is opened,
  with the same enlarge dialog. The host already stores images nested in tool
  results, so the timeline only reads their `fuda_ref` blocks.
- The file viewer shows a worktree PNG, JPEG, GIF or WebP file as an image.
  The file API returns `kind: "image"` with `media_type` and the bytes in
  base64 `content`, judged from the magic bytes, within the 512 KiB limit.
  SVG is not an image here, it stays text.

### 4.7 Docs

Update the agent sessions design: remove the non-goal, add pointers in
4.2 (event payloads may hold `fuda_ref` image blocks) and 4.8 (the input
box). Add the new endpoints to the API notes if the project keeps a list.
Add a line to the `Status` list in `AGENTS.md` when the work is merged.

## 5. Testing

- `stream`: `UserMessage` with images produces the expected JSON, the
  text-only form is unchanged, `fuda_ref` conversion round trips.
- `store` or server: upload accepts the four types, refuses SVG and a
  wrong magic number, refuses over the limit, is idempotent for the same
  bytes, and a message with `image_ids` of another session is refused
  with 422.
- `host`: the line written to claude stdin has base64, the recorded
  owner event has only references. A claude-sourced assistant line with a
  large image block is rewritten to a reference and the stored payload is
  valid JSON.
- `timeline.ts`: owner event with images, image-only message, assistant
  image block, tool result images not shown.
- `web-e2e`: attach by file picker and by drop, send, see the thumbnail,
  reload and still see it. Paste is covered by a component test because
  Playwright cannot place images on the real clipboard reliably.
- Manual check with `make preview`: a real screenshot sent to a real
  agent session, which describes it.

## 6. Left to the builder

- The exact shape of the command that carries both the stdin line and the
  recorded line.
- The Huma body limit mechanism and the image endpoint's content type
  handling (raw body input in Huma).
- How the image endpoints are exposed in the generated OpenAPI file and
  `web/src/api/schema`.
- Whether the downscale code uses `createImageBitmap` and a canvas or
  `OffscreenCanvas`. Pick what works in the supported browsers.
- Names of the CSS classes and the dialog component, following the
  existing agent tab styles.

## 7. Risks

- Memory: the host briefly holds up to 5 images of 3.5 MB, and as base64
  about 24 MB, while it writes one message. Acceptable for one owner.
- A very long conversation with many images can grow the session's
  context. The owner sees this in the Ctx meter. No special handling.
- The `fuda_ref` form is fuda's own. Anything that replays stored events
  to claude would have to turn references back into data. Nothing does
  that today, since resume uses claude's own transcript.

## Images on the first prompt

The new-chat form (the Ask page, the task's Ask tab) and the Start agent
dialog take images like the message box does: the same attach button, paste,
drop, limits and thumbnails (`useImageAttachments`, `Attachments.tsx`). Text is
still required, since a chat's title is cut from it.

The upload endpoint of a started session needs a session ID, which the first
prompt does not have. Images go to a project-scoped holding place instead:

- `POST /api/v1/projects/{prefix}/chat-images` stores the bytes under
  `<DataDir>/agent-images-pending/<project id>/<image id>` and returns the
  same `{id, media_type, size}`.
- `POST /api/v1/projects/{prefix}/chats` and `POST /api/v1/tasks/{id}/agent-sessions`
  take `image_ids` (at most 5). The ids are checked against the project's
  holding place before anything is created (unknown, malformed, another
  project's or a sixth image is 422), and a repeated id counts once.
- Once the session row exists, the server moves the files into the session's
  directory and stores the ids in `agent_sessions.prompt_images`. The host reads
  them with the prompt (`AgentHostInfo.prompt_images`) and sends the first
  message as `UserMessageWithImages`, so it takes the same path as any other
  message with images: fetched from the session, inlined for claude, stored as
  `fuda_ref`.
- Images that were never sent are removed an hour after upload by the file
  cleaner.

A session restarted in place by auto resume after a failed start does not carry
the first prompt's images over.
