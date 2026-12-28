# AI jobs on a remote runner: implementation plan

Spec: `docs/superpowers/specs/2026-12-27-milepost-remote-runner-design.md`,
sections 5.4, 5.5, 6 and 6.1. This is slice 4 of its section 13.

One pull request. Test first in each task. A project with an empty runner list
keeps the direct path: its existing tests must pass unchanged, and no
`runner_jobs` or `runner_work` row is written for it.

Out of scope: agent sessions, Ask and merges (slice 5), and the web UI (slice 6).

- [x] **Task 1: payloads and results.**
  - `internal/model/runner_ai.go`: the ten `ai.*` kinds, their payloads and
    results, runner protocol 2. The new kinds need 2, the probes still accept 1.
- [x] **Task 2: tables.**
  - Migration `00073_runner_work.sql`: `runner_work`, and `runner_id` in the
    primary key of `agent_rate_limit_snapshots`.
  - `internal/store/runner_ai.go`: which runners a piece of work may use, its
    saved state, its jobs, and why no runner could ever take it. Tests in
    `runner_ai_test.go`.
- [x] **Task 3: one step as one unit.**
  - `internal/refine/step.go`: a step is a payload in and a result out. The
    direct path calls the executor in the process, a runner calls the same
    executor from its worker. Tests in `step_test.go`.
- [x] **Task 4: work through the queue.**
  - `internal/refine/queue.go`: enqueue a step, wait for its end, store the state,
    and go on after a restart. Refine, analysis, relation scan, AI search, Inbox
    sort and the text and model checks use it.
  - Tests in `queue_test.go`: a server without `claude` and without a
    repository, a restart that does not repeat a finished step, a stale result, a
    lost runner, three losses, cancel while waiting and while running, a backend
    switch, and the empty list.
- [x] **Task 5: images.**
  - `GET` of an image for a runner, for the images its job lists and only while
    it holds the job. Tests in `internal/server/api_runner_image_test.go`.
- [x] **Task 6: command line.**
  - `milepost runner default`, `milepost runner jobs` and `milepost runner cancel`.
    `internal/cli/runner_test.go` has one test per command and one Refine that
    goes over HTTP to a real `milepost runner run` with a stub `claude`.
- [x] **Task 7: documents.**
  - The spec (status, sections 4, 6.1 and 11), `docs/configuration.md`,
    `web/openapi.json` and `web/src/api/schema.d.ts`.
