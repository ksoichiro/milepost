# fuda task images: implementation plan

Spec: `docs/superpowers/specs/2026-11-04-fuda-task-images-design.md`.

- [x] 1. `images` package: `NewTaskStore`, `Remove`, `List` (with mtime). Tests.
- [x] 2. Store: migration 25, `model.Image`, `images` on `TaskDetail`, `Comment`
      and snapshots, `image_ids` inputs, replace and cascade rules, export and
      import of rows. Tests.
- [x] 3. Server: upload and get endpoints, `image_ids` validation, sweep,
      task delete cleanup, snapshot `data` on export and import. Tests.
- [x] 4. Client, MCP `get_task` image content, Markdown export, refine prompt
      count, OpenAPI regeneration. Tests.
- [ ] 5. Web: `AttachmentList`, `useImageAttach`, description and comment
      wiring, tests, e2e.
- [x] 6. Docs: `deploy/README.md` backup note. AGENTS.md needs no change (no rule or structure change).
