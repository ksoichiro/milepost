# fuda task images: design

Date: 2026-11-04. Status: approved by the owner in the task discussion.

Builds on `2026-11-02-fuda-agent-images-design.md`, which left "images in
task bodies and comments" as its own feature. This is that feature.

## 1. Why

The owner wants to attach screenshots to a task description and to comments,
and have agents and Refine see them.

## 2. Goals and non-goals

Goals:

- Attach images to the description and to each comment in the task detail,
  by drag and drop, the file picker, or paste, like the Agent tab.
- Attached images show as a thumbnail list under the text (not inside the
  Markdown), open at full size on click, and survive a reload.
- Same limits as agent images: PNG, JPEG, GIF, WebP, 3.5 MB each, the
  browser downscales the long edge to 2000 px. SVG is refused.
- Removing an image, deleting a comment, or deleting the task removes the
  file.
- The JSON snapshot carries the image bytes. The Markdown export writes the
  image files next to the task file.
- Agents see the images: `get_task` returns them as MCP image content.

Non-goals:

- Inline `![alt](url)` in the Markdown. Images are a separate list.
- CLI and MCP upload (`fuda comment add --image`, `add_comment`). Web only,
  tracked as a separate task.
- Showing the images to Refine. The refine run is confined to
  `claude -p` text on stdin with `Read,Grep,Glob`, and passing image
  blocks needs a different invocation that cannot be checked from the
  sandbox. The prompt lists how many images each part has, so Refine at
  least knows they exist. Tracked as a separate task.

## 3. Design

### 3.1 Storage

Files: `<DataDir>/task-images/<task id>/<image id>`, where the task id is the
task's ULID and the image id is the same `<sha256>.<ext>` as agent images.
The code is the `internal/agent/images` package with another root
(`NewTaskStore`), so type detection, limits, id validation and atomic writes
are shared.

Which images a part owns is a table (migration 25):

```sql
task_images (task_id, comment_id, image_id, position,
             PRIMARY KEY (task_id, comment_id, image_id))
```

`comment_id` is `''` for the description. `task_id` cascades on task delete.
Deleting a comment deletes its rows in the same transaction. The media type
follows from the image id.

### 3.2 API

- `POST /api/v1/tasks/{id}/images`: raw bytes (4 MiB body limit) to
  `{id, media_type, size}`. Writes the file only. The image belongs to
  nothing until a write below names it.
- `GET /api/v1/tasks/{id}/images/{image}`: the bytes, with the same
  `Cache-Control` and `nosniff` headers as agent images. Served for any file
  in the task's directory, so a thumbnail works before it is attached.
- `PATCH /api/v1/tasks/{id}` gains `image_ids` (replaces the description's
  images; absent means unchanged, `[]` removes all).
- `POST /api/v1/tasks/{id}/comments` gains `image_ids`. `PATCH
  /api/v1/comments/{id}` gains `image_ids` with the same replace semantics.
- At most 10 images per part. An id must match the id pattern and exist in
  the task's directory, otherwise 422.
- `TaskDetail.images` and `Comment.images` list `{id, media_type}`.
  Snapshots add `data` (base64) to each image. Normal responses never carry
  `data`.

Cleanup: after an update that can drop an image, after a comment update or
delete, the server removes files of that task that no row references and
that are older than one hour (the grace keeps an image that is uploaded but
not sent yet). Deleting a task removes its whole directory.

### 3.3 Export

- JSON export fills `data` from the files. Import writes the files and then
  inserts the rows. The snapshot version stays 3, because the new keys are
  additive. Backups copy the database only, so a restore from a backup needs
  the `task-images` directory copied with it (documented in
  `deploy/README.md`).
- Markdown export writes `<prefix>/images/<display id>/<image id>` next to
  the task file and lists each part's images as links under its text. A very
  large export is the known concern; there is no cap, because the owner has
  few images.

### 3.4 Agents

`get_task` text lists each image id under its part. The result also carries
the images as MCP image content: description images first, then comments in
order, at most 8 images and 8 MiB in total. When more exist the text says
how many were left out.

### 3.5 Web

A shared `AttachmentList` (thumbnails, click to enlarge, remove button when
editing) and a `useImageAttach` hook (drop, picker, paste, downscale, upload,
errors shown at the input). Reuses `downscaleImage` and the object-URL cache
pattern of `useAgentImage`. The description editor and the comment box
(new and edit) use them. Saving sends `image_ids` with the text.

The shared image dialog also serves agent conversation images. It fits the
image initially and supports zoom up to eight times the fitted size with
buttons, a wheel, or a pinch gesture. Dragging pans the image and a double
click or double tap toggles zoom. On phones the dialog fills the screen and
respects safe-area insets. While it is open the page itself cannot be pinch
zoomed and a zoom the page already had is dropped, so a pinch anywhere in the
dialog zooms the image and the header stays on screen. The rest of the app
keeps page zoom.
