---
name: verify-change
description: Use after changing milepost (Web UI, API, CLI) and before reporting the work done or asking the owner to try it. Starts a throwaway seeded server from the worktree build, drives the change in a browser (desktop and phone width), curl or the CLI, and records what was checked, with screenshots, as a task comment.
---

# Verify a change against a running milepost

Tests passing is not the same as the change working. Before you tell the owner
a change is ready, run it and use it. This skill is for the milepost repository
only (it relies on `scripts/`, `web/e2e/` and the seed). It does not replace
the CI jobs, which stay the merge gate.

## 1. Start a throwaway server

Run from the worktree root. The build and the server need to run outside the
Bash sandbox in Claude Code (pnpm store lock, background process, Chromium).

```
make build
scripts/verify-server.sh start     # prints the URL, e.g. http://127.0.0.1:51755
```

The script mirrors `web/e2e/global-setup.ts`: its own `MILEPOST_DATA_DIR`, an empty
`XDG_CONFIG_HOME`, the stub claude (`MILEPOST_AGENT_STUB=1`), and `scripts/seed.sh`
data (projects `MOD` and `TOYS`). State is under `web/test-results/verify/`
(git-ignored), the URL is in `web/test-results/verify/url`, the log in
`server.log`. It never touches production data on `:3832`.

If you need the real flow of a feature that depends on a base path or a second
origin, read `web/e2e/basepath.spec.ts` for the extra env (`MILEPOST_BASE_PATH`).

## 2. Drive the change

Use the way that matches what you changed. Do all that apply.

- **Web UI**: write a throwaway Playwright script under
  `web/test-results/verify/` (git-ignored) and run it with
  `node web/test-results/verify/check.mjs <URL>` outside the sandbox.
  Pass the URL as an argument. Run it at both widths and take a screenshot of
  each state that shows the change:

  ```js
  import { chromium, devices } from "@playwright/test";
  const url = process.argv[2];
  const browser = await chromium.launch();
  const phone = { ...devices["iPhone 14"] };
  delete phone.defaultBrowserType; // the preset names WebKit, we run Chromium
  for (const [name, opts] of [["desktop", {}], ["phone", phone]]) {
    const ctx = await browser.newContext(opts);
    const page = await ctx.newPage();
    await page.goto(url + "/");
    await page.getByRole("option").first().waitFor();
    // ...operate on the changed UI here, assert with page.locator(...)...
    // A row opens its task on tap at phone width, but on desktop a click only
    // selects it: press Enter (or j/k then Enter) to open the detail.
    await page.screenshot({ path: `web/test-results/verify/shots/${name}.png` });
    await ctx.close();
  }
  await browser.close();
  ```

  Reuse the helpers and selectors in `web/e2e/fixtures.ts` (`rowOf`,
  `openProject`, `openBodyEditor`). `web/e2e/phone.spec.ts` shows phone-width
  flows, `web/e2e/touch.ts` and `touch-dnd.spec.ts` touch gestures (Pixel 7),
  and `web/e2e/offline.spec.ts` the offline banner (`context.setOffline`).
  Look at the screenshots (Read the PNG) instead of assuming they are right.
- **API**: `curl -s <URL>/api/v1/... -H 'X-Milepost-Actor: claude-code'`. Check the
  status code and the body, including the error case.
- **CLI**: run it with the throwaway config and without the session's own
  token, and compare the output to what you expect:

  ```
  env -u MILEPOST_TOKEN -u MILEPOST_TOKEN_FILE -u MILEPOST_AGENT_ID \
    XDG_CONFIG_HOME="$(cat web/test-results/verify/dir)/config" \
    MILEPOST_URL="$(cat web/test-results/verify/url)" \
    bin/milepost project list
  ```

  An agent session's token is for the server that runs the session, so the
  throwaway server answers it with 401. Without `XDG_CONFIG_HOME` the CLI
  falls back to the owner's config and its `token_command`, which can hang.

Check the unhappy path and a neighbouring feature too, not only the one case
the change was written for. When something does not match, fix it and run
this again from step 2. Do not report a mismatch as done.

## 3. What an agent cannot verify

Say so in the comment and ask the owner for exactly these, nothing wider. The
emulation above stands in for layout, touch and offline behaviour. It cannot
stand in for:

- The installed PWA on a real phone: add to home screen, standalone window,
  status bar and safe-area insets.
- Web Push: permission prompt, delivery, tapping the notification.
- IME input (Japanese composition): behaviour while text is being composed.
  Playwright cannot drive a real IME, so a change to an editor or an input
  that handles keys needs the owner to try it.
- Anything that needs the real `claude` or `codex`, a real GitHub account or
  the production data.

## 4. Record the result

Post one comment on the task with `add_comment`, written in the project's
language, with the screenshots in `images`. Start it with one result line,
alone on its line:

```
Verification: pass|fail|skip <tip sha>
```

`<tip sha>` is the full `git rev-parse HEAD` of the branch you verified, so
commit first. Every commit after that makes the line stale and milepost ignores it:
verify again and post a new line. milepost's gated auto-merge reads this line for
code changes and takes it only from your own comment. Write:

- `pass` when you operated the change and every check matched. It lets milepost
  merge a code change without the owner's click.
- `fail` when a check did not match. The owner is told to look at it.
- `skip` when you could not verify, or when any item of step 3 applies to the
  change, however well the rest went. The owner reviews it and merges by hand.

Judge the task's completion conditions one by one before you pick the line.
List each condition from the task body, and mark each `pass` or `fail` from
what you observed (a number, an assertion or a screenshot you looked at). A
condition that is not met stays `fail`. Do not turn it into `pass` with another
reason, such as "the full text is in the title attribute" for a label that is
cut off on screen. A condition you could not observe is not a `pass` either. If any condition
fails, the result line is `fail`.

The rest of the comment:

- what you operated (screen, URL path, command) and at which widths,
- expected versus actual for each check,
- the screenshots (absolute paths under `web/test-results/verify/shots/`),
- the items from step 3 that the change touches, as a request to the owner.

When the line is `skip`, also add the `needs-device-check` label to the task
with `update_task` (`add_labels: ["needs-device-check"]`, or
`milepost task update <ID> --add-label needs-device-check`), whatever the reason
for the skip. The owner lists the tasks still waiting for their check with
`label:needs-device-check open:true` in the task list. Add the label only,
never create it: the owner made it in the milepost project. If the server answers
that the label does not exist, say so in the comment and go on. Do not remove
the label later, and do not remove it when the task is closed: the `open:true` filter
already leaves out the checked ones, and the label keeps a record of which
tasks needed a device check.

If the change is something the owner should look at, also run `make preview`
as `AGENTS.md` says. This skill replaces the owner's routine "does it work at
all" check, not their review. The owner's look comes after the merge: a
`skip` leaves the task In Progress after the merge until the owner has
checked it, and the preview is for that look, not a condition for merging.

## 5. Clean up

```
scripts/verify-server.sh stop
```

This stops the server and removes the data directory and
`web/test-results/verify/`, scripts and screenshots included. Attach the
screenshots to the comment first. Check that no `bin/milepost server run` of
yours is left (`ps aux | grep "server run"`), and that `git status` shows
no stray files.
