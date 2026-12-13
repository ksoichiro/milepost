# fuda live Markdown editor

Status: approved by the owner on 2026-11-21. This refines "Body editing" in
the web UI design (`2026-10-24-fuda-web-design.md`) and lifts its non-goal
"A rich Markdown editor". It wins where they differ.

## 1. Intent

The description switched between a rendered preview and a textarea ("Edit" /
"Preview", a double click, or `Enter` on the open row). Reading and writing
should happen in the same place, as in Typora or Obsidian: the text is shown
rendered and can be edited where it is.

## 2. Approach

CodeMirror 6 with the Markdown parser of `@lezer/markdown` (GFM) and
decorations, the "live preview" of Obsidian. The source is the document: the
editor never rewrites it, and what is saved is exactly what was typed.

A ProseMirror editor (Milkdown, Tiptap) was rejected. It edits a rendered
tree and serializes it back to Markdown, which changes the source (emphasis
markers, blank lines, escapes). Agents read and write the same text, and two
features parse the source itself: Open questions (`**[TBD: ...]**`) and the
server's `<details><summary>Original text</summary>` block. A textarea with a
rendered layer behind it was rejected too: rendered lines and source lines do
not have the same height.

`@codemirror/lang-markdown` is not used. It imports the HTML, CSS and
JavaScript languages for embedded code, which the editor does not need. The
editor parses the text with `@lezer/markdown` itself (a task body is small, so
a full parse per change is cheap) and has no CodeMirror language. CodeMirror is only
imported by the task detail and comments, which are route chunks, so the entry
bundle (`make web-size`) does not grow.

## 3. Behavior

### 3.1 Where

One editor component (`MarkdownEditor`) serves the description, the comment
box and the editor of an existing comment. Rendered Markdown elsewhere (agent
text, Refine, Activity) stays `Markdown.tsx`.

### 3.2 Live preview

The editor tracks the lines the selection touches while it has focus (the
"active" lines). Without focus no line is active.

- Inline syntax on a line that is not active hides its markers and shows the
  styling: headings, strong, emphasis, strikethrough, inline code, links
  (text only, the URL hidden), images (as a link named by the alt text, or the
  URL when the alt text is empty, as `Markdown.tsx` does), block quotes,
  bullet markers (a bullet) and horizontal rules. Task list markers are
  checkboxes; clicking one toggles `[ ]` and `[x]` in the source.
- List items are indented as `Markdown.tsx` indents them: each bullet list
  level adds 1.5em and each ordered list level 2em. The marker (the bullet,
  the number, or nothing before a checkbox) hangs in that space, so a wrapped
  item continues under its text. The source indentation of a nested item or a
  continuation line is hidden on lines that are not active. An active line
  keeps the same left edge and shows its source from the marker's position.
- Task IDs of the current project and `#123` pull request references (when
  the project has a GitHub repository) are links, with the rules of
  `remarkTaskLinks` and `remarkPrLinks`: not inside links or code, except an
  inline code span that is exactly the ID.
- Fenced code, tables and the server's Original text block are shown by
  `Markdown.tsx` as one block while the selection is outside them, so code is
  highlighted, tables are tables and the Original text block is a closed fold
  with the same look as before. When the selection enters the block (a click
  on it, or the arrow keys), its source is shown. A click on the fold's summary
  opens or closes the fold instead.
- A link opens with Cmd/Ctrl+click: a task link in the app, others in a new
  tab. A plain click places the cursor, since the text is editable. On touch,
  tapping a link opens it when the editor is unfocused, without focusing it.
  When the editor is focused, a tap places the cursor for editing.

### 3.3 Source view

A "Source" toggle in the description's bar turns the decorations off and shows
the plain Markdown, for editing a table or a fold directly. It replaces
"Edit" / "Preview". It is not remembered between tasks.

### 3.4 Keys, focus and input

- The empty editor shows the field's placeholder ("Add a description
  (Markdown)" for the description).
- Escape leaves the field (blur), so a second Escape closes the detail.
  Escape during IME composition cancels the conversion and is left alone.
  The comment editor keeps its own Escape (close the editor).
- Cmd/Ctrl+Enter posts a comment or saves an edited comment, as before.
- `Enter` on the open row and `r` focus the description and the comment box
  with the cursor at the end. Focus through `data-shortcut` stays the contract
  between the list and the detail; for an editor the list sends a
  `fuda:focus-end` event to the element instead of calling
  `setSelectionRange`.
- Pasting and dropping image files attach them, as before. The editor does not
  insert a dropped file's text, which CodeMirror does by default.
- Undo history and the default key bindings come from `@codemirror/commands`.
- Autosave, its status line and Retry are unchanged. A text change from
  outside (Open questions answers, a background refresh) replaces the
  document with the smallest edit, so the cursor stays where it was.

## 4. Testing

- Component tests run CodeMirror in jsdom. jsdom has no layout, so the test
  setup gives `Range` empty client rects. Tests read and type through the
  editor's `EditorView` (`src/test/editor.ts`), since jsdom cannot drive
  `contenteditable` input like a browser.
- e2e uses Playwright `fill` on the editor's `textbox`, which CodeMirror
  accepts, and reads the source through the same view.
- Japanese IME input on Mac Chrome and on the installed PWA on a real phone is checked by hand
  in the preview.
