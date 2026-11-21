# fuda live Markdown editor implementation plan

Spec: `docs/superpowers/specs/2026-11-21-fuda-live-markdown-editor-design.md`.
One branch, test first in each task.

- [x] 1. Spec and plan. "Body editing" and the non-goal in the web UI design
      point here.
- [x] 2. Dependencies: `@codemirror/state`, `view`, `commands`,
      `@lezer/common`, `@lezer/markdown`, pinned. Test setup: client rects for
      `Range` in jsdom, and `src/test/editor.ts` to read and type through the view.
- [x] 3. `MarkdownEditor`: CodeMirror with the GFM parser, placeholder,
      aria label, `data-shortcut`, `fuda:focus-end`, Escape, Mod-Enter, paste and
      drop of files, outside value changes. Component tests.
- [x] 4. Live preview decorations (spec 3.2): inline markers, task and PR
      links with Cmd/Ctrl+click, checkboxes, block widgets for fenced code, tables
      and the Original text fold. Tests on the decorations and the widgets.
- [x] 5. Description: `TaskBody` uses the editor, "Source" replaces
      "Edit" / "Preview", the list's `focusDetailField` sends `fuda:focus-end`.
      Rewrite the TaskBody, TaskImages, TaskDetail and list keyboard tests.
- [x] 6. Comments: `CommentBox` and `CommentEditor` use the editor. Tests.
- [x] 7. e2e: `openBodyEditor` and the specs that type into the body or a
      comment. `make ci`, `make web-e2e`, `make web-size`.
