# Work kinds plan

Spec: `docs/superpowers/specs/2026-11-13-fuda-work-kinds-design.md`.

- [x] Spec, and the rule in `AGENTS.md`; notes in the refine labels, refine
  instructions and launch template specs.
- [x] Migration `00051_work_kinds.sql`: table `work_kinds`, column
  `projects.work_kinds`.
- [x] `model.WorkKind`, presets, validation, `AgentWorkKindInstructions` and
  `AppendWorkKindInstructions`.
- [x] Store: CRUD, rename and delete follow into projects, project
  `work_kinds` on create and update, export and import. Tests in
  `internal/store/workkind_test.go`.
- [x] Refine: `RefineContext.WorkKinds`, the label rule and the `<work_kind>`
  blocks in `prompt.tmpl`, labels resolved per project when a run succeeds and
  when a proposal is applied.
- [x] Automatic starts: candidates carry the agent instructions, the scheduler
  appends them to the rendered template.
- [x] API `/api/v1/work-kinds`, client, `fuda work-kind`,
  `fuda project update --work-kinds`, `fuda project show`.
- [x] Web: Preferences "Work kinds" section, project settings checklist, Start
  agent dialog adds the instructions.
- [x] README.
