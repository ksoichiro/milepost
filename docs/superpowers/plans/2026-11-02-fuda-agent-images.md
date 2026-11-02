# Agent images Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Attach images to messages in the Agent tab and show images in the conversation, as designed in the spec.

**Architecture:** Images are files under `<DataDir>/agent-images/<sid>/<id>`. Upload and fetch endpoints serve them. Messages and stored events carry `fuda_ref` blocks only. The host (a separate process that polls commands over HTTP) turns references into base64 for claude's stdin and turns base64 in claude's output into references before storing events. The web UI uploads on attach and loads images as blobs through the authenticated client.

**Tech Stack:** Go 1.26, Huma v2, React 19 + TypeScript + Vite, Vitest, Playwright.

**Spec:** `docs/superpowers/specs/2026-11-02-fuda-agent-images-design.md` (section numbers below refer to it). It refines `docs/superpowers/specs/2026-10-31-fuda-agent-sessions-design.md`.

## Global Constraints

- Image id: `^[0-9a-f]{64}\.(png|jpg|gif|webp)$` (lowercase SHA-256 hex of the bytes plus the extension of the detected type).
- Accepted types: PNG, JPEG, GIF, WebP, detected from magic bytes. SVG and everything else: 422.
- Limits: 3.5 MB (3,670,016 bytes) raw per image, upload body limit 4 MiB, at most 5 `image_ids` per message.
- Browser downscale: long edge over 2000 px goes to 2000 px. PNG stays PNG, JPEG and WebP re-encoded at quality 0.9, GIF untouched.
- Reference block form: `{"type":"image","source":{"type":"fuda_ref","id":"<id>","media_type":"<type>"}}`.
- No base64 in `agent_events`. No migration. No new table.
- Commits: English, Conventional Commits, one per task. Files end with a newline. Comments explain why.
- Never write tracker IDs (like FUDA-115) into the repository.
- Inside the sandbox `git commit` fails on GPG. Re-run the same command with `dangerouslyDisableSandbox: true`. Never pass `--no-gpg-sign`.

## Review Focus

- An image-only message (no text) sends and shows.
- A file with a `.png` name but other bytes, an SVG, and an empty file are refused at upload.
- An `image_ids` entry from another session, or one that does not match the id pattern (`../x`), is refused with 422 and reads nothing outside the session directory.
- A claude line with a huge base64 image never reaches `Truncate` and the stored payload stays valid JSON.
- A session that is resumed after a host restart can still send a message with images that were uploaded before.

## Files

- Create `internal/agent/images/images.go` and `images_test.go`: the file store.
- Modify `internal/agent/stream/stream.go` and `stream_test.go`: reference and base64 conversions.
- Modify `internal/agent/manager.go`: `Send` takes image ids. Modify the spool cleanup to remove the images directory.
- Modify `internal/server/api_agent.go`: message input, upload and fetch endpoints. Regenerate OpenAPI and `web/src/api/schema`.
- Modify `internal/client/client.go`: host-side upload and fetch methods.
- Modify `internal/agent/host/host.go`: resolve on write, extract before `Truncate`.
- Modify `web/src/features/agent/timeline.ts`, `MessageBox.tsx`, the timeline renderer. Create `web/src/features/agent/useAgentImage.ts`, `web/src/lib/downscaleImage.ts`.
- Modify `web/src/api/mutations.ts`.
- Modify the agent sessions spec, `AGENTS.md`.

---

### Task 1: Image store

**Files:**
- Create: `internal/agent/images/images.go`
- Test: `internal/agent/images/images_test.go`

**Interfaces:**
- Produces:
  - `type Store struct` and `func New(dataDir string) *Store`.
  - `func (s *Store) Save(sid string, data []byte) (Info, error)` where `type Info struct { ID, MediaType string; Size int }`. Detects the type from magic bytes, refuses over the limit, is idempotent for the same bytes. Returns `ErrUnsupported` or `ErrTooLarge`.
  - `func (s *Store) Open(sid, id string) (data []byte, mediaType string, err error)`. Returns `ErrInvalidID` for an id that does not match the pattern and `ErrNotFound` when the file is missing.
  - `func (s *Store) Has(sid, id string) bool`.
  - `func (s *Store) RemoveSession(sid string) error`.
  - `var ErrUnsupported, ErrTooLarge, ErrInvalidID, ErrNotFound error`; `const MaxBytes = 3670016`.

- [ ] **Step 1: Write the failing tests** in `images_test.go`: `TestSaveDetectsTypeFromBytes` (a PNG named in a way that does not matter, JPEG, GIF, WebP headers give ids ending `.png .jpg .gif .webp`), `TestSaveRefusesSVGAndEmptyAndText` (`ErrUnsupported`), `TestSaveRefusesOverLimit` (`MaxBytes+1` bytes of a valid PNG header, `ErrTooLarge`), `TestSaveIsIdempotent` (same bytes twice give one file and the same id), `TestOpenRejectsBadIDs` (`../x`, `a.png`, uppercase hex, wrong extension give `ErrInvalidID` and read nothing), `TestOpenAcrossSessions` (an id saved in session A is `ErrNotFound` in session B), `TestRemoveSession`.
- [ ] **Step 2: Run** `go test ./internal/agent/images/` and expect a build failure.
- [ ] **Step 3: Implement** `images.go`. Use `http.DetectContentType` for PNG, JPEG and GIF and a `RIFF....WEBP` check for WebP. Write through a temp file in the same directory and `os.Rename` so a reader never sees a partial file. Create directories with mode 0o700 and files 0o600.
- [ ] **Step 4: Run** `go test -race ./internal/agent/images/` and expect PASS.
- [ ] **Step 5: Commit** `feat(agent): add the agent image file store`.

### Task 2: Stream conversions

**Files:**
- Modify: `internal/agent/stream/stream.go`
- Test: `internal/agent/stream/stream_test.go`

**Interfaces:**
- Consumes: the reference block form from Global Constraints.
- Produces:
  - `type ImageRef struct{ ID, MediaType string }`.
  - `func UserMessageWithImages(text string, refs []ImageRef) []byte`: `content` is an array, with a text block only when `text != ""`. `UserMessage(text string)` is unchanged.
  - `func RefIDs(line []byte) []string`: the `fuda_ref` ids in a user message line, in order.
  - `func InlineImages(line []byte, load func(id string) (data []byte, mediaType string, err error)) ([]byte, error)`: replaces each `fuda_ref` block with a base64 `image` block. Returns the first load error.
  - `func ExtractImages(line []byte, save func(data []byte) (ImageRef, error)) []byte`: replaces each base64 `image` block anywhere under `message.content` with a `fuda_ref` block. When `save` fails, the block becomes `{"type":"text","text":"[image dropped]"}`. A line with no image blocks is returned byte for byte.

- [ ] **Step 1: Write the failing tests**: `TestUserMessageWithImagesShape` (exact JSON for text plus two refs, and for no text), `TestUserMessageTextOnlyUnchanged`, `TestRefIDs`, `TestInlineImagesRoundTrip` (refs to base64 and `ExtractImages` back gives the original line), `TestInlineImagesLoadError`, `TestExtractImagesSaveFailureDropsBlock` (the result is valid JSON with the text block), `TestExtractImagesLeavesPlainLinesAlone`, `TestExtractThenTruncateStaysValidJSON` (a 1 MB base64 image through `ExtractImages` then `Truncate` is valid JSON and has no long string).
- [ ] **Step 2: Run** `go test ./internal/agent/stream/` and expect a build failure.
- [ ] **Step 3: Implement** the four functions. Decode into `map[string]json.RawMessage` for the parts you do not touch, so unknown fields and their order survive as far as `encoding/json` allows.
- [ ] **Step 4: Run** `go test -race ./internal/agent/stream/` and expect PASS.
- [ ] **Step 5: Commit** `feat(stream): convert image blocks between references and base64`.

### Task 3: Server endpoints and Manager.Send

**Files:**
- Modify: `internal/agent/manager.go` (`Send`, session cleanup, the manager's construction so it holds `*images.Store`)
- Modify: `internal/server/api_agent.go`
- Modify: `internal/client/client.go`
- Modify: generated OpenAPI file and `web/src/api/schema.ts` (use the repo's generation command, see `make openapi-check` in `Makefile`)
- Test: `internal/agent/manager_test.go`, `internal/server/api_agent_test.go`, `internal/client/client_test.go`

**Interfaces:**
- Consumes: Task 1 `images.Store`, Task 2 `stream.UserMessageWithImages`.
- Produces:
  - `func (m *Manager) Send(ctx context.Context, sessionID, text string, imageIDs []string) error`. Blank text with no ids is `ErrInvalid`. More than 5 ids, or an id that is invalid or not in the session, is `ErrInvalid` (422). The pushed command line comes from `UserMessageWithImages`.
  - `func (m *Manager) SaveImage(sessionID string, data []byte) (images.Info, error)` and `func (m *Manager) OpenImage(sessionID, id string) ([]byte, string, error)`. Both check that the session exists (`ErrNotFound`).
  - `POST /api/v1/agent-sessions/{sid}/images` (`upload-agent-image`, raw body, `MaxBodyBytes` 4 MiB) returning `{id, media_type, size}`. `GET /api/v1/agent-sessions/{sid}/images/{id}` (`get-agent-image`) with `Content-Type` from the id and `Cache-Control: private, max-age=31536000, immutable`. Both behind `agentGate`.
  - `agentMessageInput.Body` is `{Text string omitempty; ImageIDs []string json:"image_ids"}`. The old `minLength:"1"` on `text` goes away, the manager checks instead.
  - `func (c *Client) UploadAgentImage(ctx, sid string, data []byte) (ImageInfo, error)` and `func (c *Client) FetchAgentImage(ctx, sid, id string) ([]byte, string, error)`.

- [ ] **Step 1: Write the failing tests**: manager `TestSendWithImages` (command line has `fuda_ref` blocks), `TestSendImageOnly`, `TestSendRejectsForeignAndBadIDs` (another session's id, `../x`, six ids give `ErrInvalid`), `TestSendBlankWithoutImages`; server `TestUploadImage` (PNG ok, SVG 422, over 4 MiB rejected, unknown session 404, no token 403), `TestGetImage` (headers and bytes), `TestMessageWithImageIDs` (204); client round trip test against the test server; `TestImagesRemovedWithSessionCleanup` (the cleanup that deletes spool files also calls `RemoveSession`).
- [ ] **Step 2: Run** `go test ./internal/agent/ ./internal/server/ ./internal/client/` and expect failures.
- [ ] **Step 3: Implement** the signatures above. Find the 7-day spool cleanup by searching `internal/agent` for the retention constant and add `RemoveSession` next to it. Pass `images.New(cfg.DataDir)` where the manager is built. Update the `Send` call sites and the existing tests that call it with the old signature.
- [ ] **Step 4: Regenerate** OpenAPI and the web schema the way `make ci` expects, then run `go test -race ./...` and `make openapi-check`. Expect PASS.
- [ ] **Step 5: Commit** `feat(server): upload, serve and send agent images`.

### Task 4: Host resolves and extracts

**Files:**
- Modify: `internal/agent/host/host.go` (`write` around the stdin write and `recordLocked`, and the point where claude lines are truncated and uploaded)
- Test: `internal/agent/host/host_test.go`

**Interfaces:**
- Consumes: Task 2 `RefIDs`, `InlineImages`, `ExtractImages`. Task 3 `Client.UploadAgentImage`, `Client.FetchAgentImage`.
- Produces: no new exported API. Behavior (spec 4.4, 4.5):
  - For a `message` command whose line has `fuda_ref` ids, `write` fetches each image, writes the inlined line to claude, and records the original reference line as the owner event.
  - If a fetch fails, nothing is written to claude, a `host` event names the failed image, and the command is acked with the error as the current ack path allows.
  - Every claude-sourced line goes through `ExtractImages` (upload via the client) before `Truncate`.

- [ ] **Step 1: Write the failing tests** using the host's existing fake claude and fake server helpers: `TestMessageWithRefsIsInlinedForClaude` (the fake claude stdin sees base64, the recorded owner event has `fuda_ref` only), `TestMessageWithMissingImageIsNotWritten`, `TestClaudeImageBlockBecomesRefBeforeTruncate` (a 200 KB base64 block in an assistant line: the uploaded event payload is valid JSON and contains `fuda_ref`), `TestEchoedUserImageBecomesRef`, `TestExtractFailureDropsImage`. Record a real echo first: run the spike command from the spec with `--replay-user-messages` and store the line as a fixture under `internal/agent/host/testdata/`. If the echo does not contain image blocks, say so in a comment and keep the test with a hand-made line.
- [ ] **Step 2: Run** `go test ./internal/agent/host/` and expect failures.
- [ ] **Step 3: Implement** the behavior with the Task 2 functions. Keep the first-prompt path (`UserMessage(info.Prompt)`) unchanged.
- [ ] **Step 4: Run** `go test -race ./internal/agent/...` and expect PASS.
- [ ] **Step 5: Commit** `feat(agent): inline image references for claude and extract images from its output`.

### Task 5: Timeline and image display

**Files:**
- Modify: `web/src/features/agent/timeline.ts`, the renderer that draws `owner` and `text` items (find it from the `TimelineItem` kinds), its CSS
- Create: `web/src/features/agent/useAgentImage.ts`, `web/src/features/agent/AgentImage.tsx`
- Test: `web/src/features/agent/timeline.test.ts`, `web/src/features/agent/AgentImage.test.tsx`

**Interfaces:**
- Produces:
  - `TimelineItem` `owner` gains `images: { id: string; mediaType: string }[]`. A new kind `{ kind: "image"; key: string; id: string; mediaType: string }` for an assistant `image` block with a `fuda_ref` source. An owner item with no text and no images is still skipped.
  - `useAgentImage(sessionId: string, id: string): { url?: string; error?: boolean }` fetches through `api` as a blob, caches the object URL per `(sessionId, id)` for the page lifetime, and revokes on app unmount.
  - `AgentImage({ sessionId, id, mediaType, size: "message" | "reply" })` renders a thumbnail (max height 160 px or 320 px), `alt="Attached image"`, loads when near the viewport (`IntersectionObserver`), and opens the full image in the existing dialog component on click or Enter.

- [ ] **Step 1: Write the failing tests**: `owner event with text and images`, `image-only owner message is kept`, `assistant fuda_ref image block becomes an image item`, `tool result images are still ignored`, `a base64 image block without a ref is ignored` (old rows), `AgentImage shows a thumbnail from a blob and opens the dialog` (MSW serves bytes), `AgentImage shows an error state on 404`.
- [ ] **Step 2: Run** `pnpm --dir web test -- timeline AgentImage` and expect failures.
- [ ] **Step 3: Implement** the hook, the component and the timeline changes.
- [ ] **Step 4: Run** `pnpm --dir web test` and `pnpm --dir web lint`, expect PASS.
- [ ] **Step 5: Commit** `feat(web): show images in the agent conversation`.

### Task 6: Attach in the input box

**Files:**
- Modify: `web/src/features/agent/MessageBox.tsx`, `web/src/api/mutations.ts` (`useSendAgentMessage`, new `useUploadAgentImage`)
- Create: `web/src/lib/downscaleImage.ts`
- Test: `web/src/features/agent/MessageBox.test.tsx`, `web/src/lib/downscaleImage.test.ts`

**Interfaces:**
- Consumes: Task 3 endpoints and regenerated schema.
- Produces:
  - `downscaleImage(file: File): Promise<File>` implementing the Global Constraints rules (refuses with an `Error` whose message the box shows when the result is over 3.5 MB or the type is not accepted).
  - `useUploadAgentImage(sessionId)` posting the raw bytes and returning `{id, media_type, size}`.
  - `useSendAgentMessage(sessionId)` now takes `{ text: string; imageIds: string[] }`.
  - `MessageBox` accepts drop on the whole box, paste on the textarea, and an attach button (hidden `<input type="file" multiple accept="image/png,image/jpeg,image/gif,image/webp">`). Each attachment shows a thumbnail with a remove button and an error state. Send is disabled while an upload runs, or when there is no text and no image.

- [ ] **Step 1: Write the failing tests**: `downscales a 4000 px PNG to 2000 px`, `leaves a small PNG alone`, `does not touch a GIF but refuses one over 3.5 MB`, `refuses a text file`; `MessageBox`: `paste of an image uploads and shows a thumbnail`, `drop uploads`, `file picker uploads`, `image only message sends image_ids`, `removing a thumbnail drops its id`, `more than 5 images shows an error`, `upload failure shows an error and keeps Send disabled for that file`, `clears text and thumbnails after a successful send`.
- [ ] **Step 2: Run** `pnpm --dir web test -- MessageBox downscaleImage` and expect failures.
- [ ] **Step 3: Implement.** Use `createImageBitmap` and a canvas for the downscale, with `OffscreenCanvas` when present. Any existing caller of `useSendAgentMessage` moves to the object argument.
- [ ] **Step 4: Run** `make ci` and expect PASS (the web size budget included, `make web-size`).
- [ ] **Step 5: Commit** `feat(web): attach images in the agent input box`.

### Task 7: End to end, docs and preview

**Files:**
- Modify: the Playwright flows under `web/e2e` (follow the existing agent flow), the stub-mode agent used by `make web-e2e` if it has to echo image blocks
- Modify: `docs/superpowers/specs/2026-10-31-fuda-agent-sessions-design.md` (remove the non-goal at "Image attachments in messages." and add pointers in 4.2 and 4.8), `AGENTS.md` (Status paragraph pointing at the new spec and plan)

- [ ] **Step 1: Write the e2e flow**: attach a PNG with the file picker, send with text, see the thumbnail in the conversation, reload, still see it. A second case attaches by drop and sends an image only.
- [ ] **Step 2: Run** `make web-e2e` and expect the new flow to fail first, then pass after the stub supports it.
- [ ] **Step 3: Update the docs** as listed. The spec statements must match what was built.
- [ ] **Step 4: Run** `make ci` and `make web-e2e`, quote the results.
- [ ] **Step 5: Run** `make preview TASK=<task ID>` outside the sandbox (see AGENTS.md "Rules") and paste the URL twice. The owner sends a real screenshot to a real agent session to confirm the agent describes it.
- [ ] **Step 6: Commit** `docs: record agent image attachments`.

---

## Self-review

- Spec coverage: storage and id (T1), upload, fetch, send API and limits (T3), claude line conversion and echo (T2, T4), assistant images (T4, T5), web input and downscale (T6), timeline display and blob loading (T5), docs and e2e (T7). Non-goals add no tasks.
- Types: `ImageRef`, `images.Info`, `Manager.Send` with `imageIDs`, `useSendAgentMessage({text, imageIds})` are the same wherever they appear.
- Open points for the implementer, as in spec section 6: the command ack error path, the Huma raw body mechanism, `OffscreenCanvas` against canvas.
