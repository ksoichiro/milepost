# Launch template plan

Spec: `docs/superpowers/specs/2026-11-10-fuda-launch-template-design.md`.

- [x] Model: `DefaultLaunchTemplate`, `Settings.launch_template(_default)`,
  `UpdateSettingsInput.launch_template`; drop `AutoStartSettings.Prompt`.
- [x] Store: `LaunchTemplate`/`SetLaunchTemplate`; auto start candidates carry
  the project's template and language; migration 00040 with a test.
- [x] Scheduler: resolve project, server, built-in; fill `{language}`.
- [x] Web: `{language}` in `renderLaunchText`, `useLaunchDefaults`, Start
  agent dialog, project and server fields with Reset to default, no Prompt
  field in auto start.
- [x] Docs: supersede the old defaults in the web and auto start specs.
