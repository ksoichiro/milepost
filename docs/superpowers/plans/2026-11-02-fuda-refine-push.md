# fuda refine push: plan

Spec: `docs/superpowers/specs/2026-11-02-fuda-refine-push-design.md`.

- [x] Task 1: store. `model.RefineFinished`, `Store.SetRefineNotifier`, called
  after the commit in `SucceedRefinement`, `FailRefinement` and
  `InterruptRefinements`. Tests: `TestRefineNotifier*` in
  `internal/store/refine_test.go`.
- [x] Task 2: push. `Payload` gains `kind` and `tab`, `NewRefinePayload`,
  `Notifier.EnqueueRefine` on the shared queue, wired in `internal/cli/server.go`.
  Tests: `internal/push/payload_test.go`, `notifier_test.go`.
- [x] Task 3: service worker. `refine-push` message and `?tab=` from the
  notification data. Tests: `web/src/sw/pushScript.test.ts`.
- [x] Task 4: page. `agentPushAlerts` accepts `refine-push`; `refineTracking`
  drops `new Notification()`; the refine checkbox and `refineNotifications`
  preference are removed; the push switch is renamed. READMEs updated.
