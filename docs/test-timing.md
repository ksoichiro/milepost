# Timing of `make ci` and `make web-e2e`

Measured on 2026-12-09 to find where the local checks spend their time while
GitHub Actions is off. Nothing was changed in the code. Numbers are one run
each, so treat differences under about 10 percent as noise.

## Conditions

- Apple silicon MacBook (darwin/arm64), Go 1.26.10, run outside the Claude Code
  sandbox, from a clean worktree at `41326bdd`.
- Steps ran one after another, not through `make ci`, so each has its own time.
  The set is the one `make ci` runs (`test-load-check`, `lint`, `test`,
  `web-lint`, `web-test`, `extension-test`, `openapi-check`).
- Other agent sessions were running. The load average was 2 to 5 during the Go
  tests and rose to 9 to 15 during the web steps. A run under heavier load is
  slower: an earlier run of `internal/agent` took 944 seconds at a load of 20 to
  30 and hit the 10 minute package timeout.
- Go tests: `go test -race -json -coverprofile=coverage.out -covermode=atomic ./...`,
  the same flags as `make test`, with JSON added.
- vitest: `vitest run --coverage --reporter=json`, the same as `pnpm --dir web test`.
- e2e: `make build`, then `playwright test --reporter=json`. The config uses one
  worker, so spec times add up to the total.

## `make ci` by step

| Step | Seconds |
| --- | ---: |
| Go tests (`go test -race`, with coverage) | 196 |
| web tests (vitest with coverage) | 57 |
| web lint (`tsc`, eslint, prettier) | 19 |
| Go lint (golangci-lint, includes building it) | 15 |
| openapi-check | 2 |
| extension-test | 1 |
| test-load-check, Python unit tests, coverage floor check | 0 |
| **Total** | **about 290** |

The steps run in sequence, so the Go tests are about two thirds of the wait.

## `make web-e2e`

| Step | Seconds |
| --- | ---: |
| `make build` (web build, then Go build) | 10 |
| Playwright, 88 tests, 1 worker | 195 |
| **Total** | **about 205** |

Slowest spec files (sum of their tests, seconds):

| Spec | Seconds |
| --- | ---: |
| `agent.spec.ts` | 68.3 |
| `refine.spec.ts` | 21.1 |
| `detail.spec.ts` | 12.9 |
| `ai-search.spec.ts` | 12.6 |
| `phone.spec.ts` | 12.1 |
| `touch-dnd.spec.ts` | 10.6 |
| `chat.spec.ts` | 6.6 |
| `image-zoom.spec.ts` | 5.9 |
| `inbox.spec.ts` | 4.8 |
| `tasks-bulk.spec.ts` | 3.3 |

The other 16 specs take 3.1 seconds or less each. Slowest tests:

| Test | Seconds |
| --- | ---: |
| `agent.spec.ts` the working agents indicator shows while a turn runs and goes when it ends | 20.6 |
| `agent.spec.ts` approve, answer a question, merge and finish | 15.0 |
| `ai-search.spec.ts` picks with reasons, save as a chip, run it again from the chip and the palette | 12.6 |
| `refine.spec.ts` run, see the progress badge, apply the proposal | 8.9 |
| `refine.spec.ts` auto-applied result, mark reviewed | 8.2 |
| `image-zoom.spec.ts` a pinch on the header leaves the page unzoomed and the top is reachable | 5.9 |
| `inbox.spec.ts` flag a project, add from the palette, sort out, move back and sort | 4.8 |
| `agent.spec.ts` a long conversation opens at its end | 4.6 |
| `touch-dnd.spec.ts` drag past the visible edge scrolls and drops where the line is | 4.3 |
| `agent.spec.ts` an image picked with the file picker is sent and survives a reload | 4.2 |

## Go tests by package

Package times overlap, because `go test` runs several packages at once. The
sum of all packages is 639 seconds against 196 seconds of wall time.

| Package | Seconds |
| --- | ---: |
| `internal/agent` | 187.9 |
| `internal/cli` | 117.3 |
| `internal/store` | 61.8 |
| `internal/mcp` | 53.0 |
| `internal/refine` | 38.7 |
| `internal/prwatch` | 37.3 |
| `internal/push` | 25.2 |
| `internal/server` | 24.9 |
| `internal/gitstate` | 24.6 |
| `internal/repos` | 9.6 |

`internal/agent` alone is as long as the whole step (188 of 196 seconds), so it
sets the wall time. Nothing else gets within a minute of it.

## Go tests: ten slowest

Per-test times include time spent while other tests of the same package run in
parallel and while other packages load the machine. Read them as an order, not
as the cost the test would have alone.

| Seconds | Package | Test |
| ---: | --- | --- |
| 15.7 | `internal/agent` | `TestFinishAfterMergeOnlyFinishesWithoutMerging` |
| 15.5 | `internal/store` | `TestMigrationMovesAutoStartPromptToLaunchTemplate` |
| 15.2 | `internal/agent` | `TestMergeLeavesSessionsAndStatusAlone` |
| 14.7 | `internal/agent` | `TestFinishRestartsSiblingWatches` |
| 13.5 | `internal/agent` | `TestFinishCandidatesListUncheckablePR` |
| 13.5 | `internal/agent` | `TestMergeRejectsBadInputBeforeMerging` |
| 13.5 | `internal/agent` | `TestMergePartialFailureReportsMerged` |
| 13.2 | `internal/agent` | `TestCloseCleanupSkipsReopenedTask` |
| 13.2 | `internal/store` | `TestOpenIsIdempotent` |
| 13.2 | `internal/agent` | `TestCloseCleanupKeepsDirtyWorktree` |

Of the 25 slowest tests, 22 are in `internal/agent` and the rest are two
`internal/store` migration tests and one more `internal/store` test
(`TestRefinePending`). In `internal/agent`, the 328 top-level tests add up to
about 1260 seconds, but the package took 188, so most of them overlap. The long
ones start processes (git worktrees, a stub host), which the package keeps
serial on purpose (see the comment above `TestMain` in
`internal/agent/manager_test.go`).

## Web tests (vitest)

173 files, 1898 tests, 55 seconds. The per-file times add up to 170 seconds
because files run in parallel workers. Slowest files:

| Seconds | File |
| ---: | --- |
| 17.2 | `src/features/settings/SettingsScreen.test.tsx` |
| 16.0 | `src/features/task-detail/TaskDetail.test.tsx` |
| 14.5 | `src/features/preferences/ServerSection.test.tsx` |
| 10.0 | `src/features/agent/useAgentStream.test.tsx` |
| 9.2 | `src/features/preferences/PreferencesScreen.test.tsx` |
| 6.5 | `src/features/palette/CommandPalette.test.tsx` |
| 4.6 | `src/features/milestones/MilestonesScreen.test.tsx` |
| 3.8 | `src/features/tasks/TaskList.mutations.test.tsx` |
| 3.7 | `src/features/tasks/TaskList.keyboard.test.tsx` |
| 3.6 | `src/features/tasks/TaskListPage.test.tsx` |

vitest reports that each of the 173 files spawns a worker that takes about
600 ms to start, and that `isolate: false` would be at least 10.9 seconds
faster.

### `isolate: false` was tried and does not work

`pnpm exec vitest run --coverage --no-isolate` (vitest 5.1.0) was run twice
against the same tree as `make web-test`, which passes all 1898 tests in about
46 seconds.

| Run | Duration | Result |
|---|---|---|
| default (isolated) | 45.8 s | all pass, coverage above every floor |
| `--no-isolate` #1 | about 33 s | 87 tests failed |
| `--no-isolate` #2 | about 33 s | 15 tests failed in 7 files, a different set from run #1 |

The saving is about 13 seconds, but the failures are spread over many files
(`Toast`, `overlay`, `AskScreen`, `ChatForm`, `AgentTab`, `AgentMarkdown`,
`ConversationTimeline`, `MilestonesScreen`, `PreferencesScreen`,
`useViewport`, `TaskListPage`) and change from run to run. That points to
global state (jsdom `window`, `matchMedia`, timers, module state) leaking
between files that now share a worker, with the leak depending on which files
a worker happens to pick up.

Do not set `isolate: false` in `web/vitest.config.ts` and do not "fix" the
failing tests one by one. It only becomes worth trying again after every test
file restores what it changes (cleanup in `afterEach`, restored stubs and
mocks, `matchMedia` and timers put back), and that is a project of its own.

## Where the time goes

1. Go tests dominate `make ci`, and `internal/agent` dominates the Go tests.
   An earlier look at this set it aside because the package was under the
   10 minute timeout. That reasoning is about failing, not about waiting: the
   package is still the longest single item in both `make ci` and the total
   wait. Its serial tests were made parallel on 2026-12-12 once the fork crash
   they avoided no longer showed up with Go 1.26.10 (see the comment above
   `TestMain` in `internal/agent/manager_test.go`). That did not shorten the
   package: about 180 seconds before and after, two runs each at a load of 5
   to 8. The time goes to the start envs, which were already parallel and
   capped at three. Raising the cap to 6, 10 or 32 only added system time
   (400 seconds at 3, over 1300 at 10) and was not faster.
2. `make web-e2e` is almost all Playwright, run with one worker. `agent.spec.ts`
   is a third of it.
3. Web checks are small (57 and 19 seconds). `isolate: false` would save
   about 13 seconds of the 57, but it makes the tests fail unpredictably (see
   above).
4. The three `internal/store` tests listed above are slow compared with the
   rest of that package.

Follow-ups are tracked as milepost tasks, one per item. This file records the
measurement only.
