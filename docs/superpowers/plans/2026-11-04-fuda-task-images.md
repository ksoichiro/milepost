# fuda task images: implementation plan

Spec: `docs/superpowers/specs/2026-11-04-fuda-task-images-design.md`.

- [ ] 1. `images` package: `NewTaskStore`, `Remove`, `List` (with mtime). Tests.
- [ ] 2. Store: migration 25, `model.Image`, `images` on `TaskDetail`, `Comment`
      and snapshots, `image_ids` inputs, replace and cascade rules, export and
      import of rows. Tests.
- [ ] 3. Server: upload and get endpoints, `image_ids` validation, sweep,
      task delete cleanup, snapshot `data` on export and import. Tests.
- [ ] 4. Client, MCP `get_task` image content, Markdown export, refine prompt
      count, OpenAPI regeneration. Tests.
- [ ] 5. Web: `AttachmentList`, `useImageAttach`, description and comment
      wiring, tests, e2e.
- [ ] 6. Docs: `AGENTS.md` Status line, `deploy/README.md` backup note.
