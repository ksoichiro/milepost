# Chrome extension: add selected text as a task

## Goal

Select text on any web page, right-click, and register it as a fuda task
without leaving the browser. The motivating case is a comment on a site that
has no URL of its own (a CurseForge comment, say), so "register the link"
does not work and the text itself must be captured.

## Decisions

- **Mechanism: a Manifest V3 Chrome extension** in `extensions/chrome/`.
  A context-menu entry on a selection needs browser support, so some
  extension is unavoidable. A bookmarklet cannot call the API (the Web UI
  design adds no CORS, `web-design` 4.16), a Web Share Target does not
  appear in the desktop right-click menu, and a paste URL needs the manual
  copy this feature exists to remove. An extension with host permission
  for the fuda origin is not bound by CORS, so the server stays unchanged.
- **Browser: Chrome** (Chromium-based browsers load it too).
- **No build step.** Plain ES modules, loaded unpacked
  (`chrome://extensions`, Developer mode, Load unpacked). Pure logic lives in
  `lib.js` and is tested with `node --test`.
- **Menu entry** "Add to fuda" on the `selection` context.
- **Compose window.** Clicking the entry opens a small popup window
  (`compose.html`) instead of posting at once. It shows a project select
  (chosen every time, last used one preselected), built as a button plus a
  listbox in plain HTML, CSS and JS to match the Web UI Select without a
  build step (same keys: arrows, Home/End, Enter, Escape, first letter, with
  the navigation in `lib.js`), an editable title and an
  editable body, then posts `POST /api/v1/projects/{prefix}/tasks`.
- **Title and body.** The selection goes into the title, collapsed to one
  line and cut at 200 characters. When the selection was longer or had line
  breaks, the full original text is put in the body so nothing is lost.
  The body always ends with the source: the page title and URL.
- **Settings** (options page): server URL, bearer token (optional), actor
  name (default `chrome-extension`). They are stored in
  `chrome.storage.local`, never `sync`: the token must not leave this
  browser profile. The extension asks for host permission for the server
  origin when the settings are saved (`optional_host_permissions`), so it
  holds no blanket access to every site.
- **Writes carry the actor** in `X-Milepost-Actor`, as every client does.
- Archived projects are not offered.

## Out of scope

Type, status, priority and milestone are not chosen in the dialog (server
defaults apply). Safari and Firefox are not supported.

## Tests

`extensions/chrome/lib.test.js` covers title/body building, URL
normalization and request building. `make extension-test` runs it and is part
of `make ci`.
