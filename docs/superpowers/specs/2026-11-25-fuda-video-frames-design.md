# fuda video frames: design

Date: 2026-11-25. Status: implemented.

Extends `2026-11-02-fuda-agent-images-design.md` and
`2026-11-04-fuda-task-images-design.md`. The owner wants to show an agent
motion, such as a Minecraft mod behavior, with a screen recording.

## 1. Verified facts: agents cannot read video

Checked on 2026-11-25 with Claude Code 2.1.331 and codex-cli 0.167.0, using a
4 second MP4 of a red square moving left to right and the same motion as an
animated GIF.

- Claude Code, `claude -p --input-format stream-json`:
  - a `video` content block is a 400 from the API (the allowed block types
    have no `video`);
  - a `document` block with `video/mp4` is dropped ("could not be
    processed"), and the model never sees it;
  - an `image` block with `video/mp4` is not seen either;
  - an animated GIF in an `image` block is accepted, but only its first frame
    is read ("I can see one frame, so I cannot tell the direction").
- Codex app-server: `UserInput` is `text`, `image`, `localImage`, `audio`,
  `localAudio`, `skill` or `mention`. There is no video type. Given a file
  path, `codex exec` could not decode the MP4 (no decoder in the shell). It
  read the GIF only because ImageMagick happened to be installed and it
  extracted the frames with a tool, which is not something to rely on.

So a video cannot be passed through as it is, and a GIF is no substitute.

## 2. Design: frames in the browser, sent as images

Owner's call: take still frames out of the video in the browser and attach
them through the existing image path. Nothing changes on the server, in the
stored files, in `get_task`, in the exports, or in the agent hand-over: the
frames are ordinary JPEG images.

- Accepted video types: `video/mp4` and `video/webm`. MOV and others are
  refused with the same message as any other file that is not an image.
- One video becomes `videoFrameCount` (4) frames, taken at the middle of four
  equal slices of the duration, so there is no black lead-in and no closing
  fade. They are named `<video name>-frame-<n>.jpg`, in time order.
- Frames are scaled to a long edge of at most 1280 px and encoded as JPEG at
  quality 0.85, drawn from a hidden `<video>` on a canvas. Reading is one
  seek after another on a single element.
- A video takes slots from the same limits as images (5 per message, 10 per
  task part). It claims `min(4, free slots)` frames; with no free slot it is
  refused with the usual "At most N images" notice. A claim is counted while the
  frames are read, so two drops in a row cannot overfill the limit.
- While frames are read the input counts as uploading, so a message or a save
  cannot go out without them.
- A video that cannot be decoded (a codec the browser lacks, such as H.264 in
  some Chromium builds) shows a notice with the file name and attaches
  nothing.
- Applies to all five attach points because they share
  `useImageAttachments` (Agent tab message, Start agent, Ask start form) and
  `useImageAttach` (task description, comment), plus the two pickers'
  `accept` attribute.

## 3. Not done

The video file itself is not stored or played back, and the exports do not
carry it. The owner judged that not worth it for now: the point is to show the
agent the motion, which the frames do. Storing it would need a new media kind
on the server, a larger upload limit (the body limit is 4 MiB and a recording
is bigger), inline playback, and export and import support.

Refine still sees images only with the Claude backend, so frames reach it the
same way images do.
