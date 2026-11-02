# fuda web fonts Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Let the owner load fonts that the device lacks, by pasting a stylesheet URL for the text and monospace fonts in Preferences.

**Architecture:** Two new per-browser preferences hold stylesheet URLs. A small module keeps one `<link rel="stylesheet">` per slot in `<head>` and reports its load status through a store that Preferences reads. The family names keep flowing through the existing `--font-sans` / `--font-mono` properties. Two more Workbox runtime caches keep cross-origin stylesheets and font files for offline use.

**Tech Stack:** React 19, TypeScript, Vite, vite-plugin-pwa (Workbox), Vitest, Playwright.

**Spec:** `docs/superpowers/specs/2026-11-03-fuda-web-fonts-design.md`

## Global Constraints

- Gzipped entry bundle stays under 256000 bytes (`make web-size`).
- Stored preferences without the new fields keep working (default `""`).
- URL rule: trimmed, `new URL` parses, protocol `https:`, at most 2048 characters. No host allowlist.
- Link element: `rel="stylesheet"`, `crossorigin="anonymous"`, `data-fuda-font="sans"` or `"mono"`, at most one per slot.
- Cache `fuda-font-css`: `StaleWhileRevalidate`, statuses `[200]`, `maxEntries` 10. Cache `fuda-font-files`: `CacheFirst`, statuses `[200]`, `maxEntries` 400, `maxAgeSeconds` 31536000. Both match only cross-origin GET requests, by `request.destination` (`"style"` and `"font"`).
- Error text: "Could not load this stylesheet. The system font is used." Format text: "Enter an https:// URL".
- Matchers in `web/src/sw/fontCacheRoute.ts` run inside the worker and must not refer to anything outside themselves.
- English identifiers, comments and docs. Comments explain why. Files end with a newline. No task IDs in any file or commit.
- Commits are GPG-signed. Inside the Bash sandbox `git commit` fails, so run the identical command with `dangerouslyDisableSandbox: true` (never `--no-gpg-sign`). Reading under the worktree also needs it in this environment.

## Review Focus

- Typing a URL character by character must not fetch a stylesheet per keystroke ("https://f" already parses as a valid URL). Owned by Task 2 (debounce hook test).
- `javascript:`, `data:` and `http:` URLs must never reach `<head>`. Owned by Task 1.
- A late `load` or `error` event from a link that was replaced or removed must not change the current status. Owned by Task 1.
- Applying the same URL twice must not duplicate or reload the link. Owned by Task 1.
- Clearing the URL removes the link and the error message together. Owned by Tasks 1 and 2.

---

### Task 1: Preference fields, status store and link management

**Files:**
- Modify: `web/src/lib/preferences.ts` (the `Preferences` type, `defaults`, `parse`)
- Modify: `web/src/lib/preferences.test.ts`
- Create: `web/src/lib/fontStatus.ts`
- Create: `web/src/lib/fontStatus.test.ts`
- Modify: `web/src/lib/fonts.ts`
- Modify: `web/src/lib/fonts.test.ts`

**Interfaces:**
- Produces, in `preferences.ts`: `Preferences.fontSansUrl: string` and `Preferences.fontMonoUrl: string`, default `""`, read like `fontSans` (a string or the default).
- Produces, in `fontStatus.ts`:
  - `type FontSlot = "sans" | "mono"`
  - `type FontStatus = "idle" | "loading" | "loaded" | "error"`
  - `setFontStatus(slot: FontSlot, status: FontStatus): void` (notifies subscribers only on a change)
  - `getFontStatus(slot: FontSlot): FontStatus` (starts `"idle"`)
  - `subscribeFontStatus(listener: () => void): () => void`
  - `useFontStatus(slot: FontSlot): FontStatus` (`useSyncExternalStore` over the two above)
  - `resetFontStatus(): void` (for tests)
- Produces, in `fonts.ts`:
  - `webFontUrl(input: string): string | null`, the trimmed URL when it passes the URL rule, else `null`.
  - `applyFontStylesheets(pref: Pick<Preferences, "fontSansUrl" | "fontMonoUrl">): void`.

- [ ] **Step 1: Write the failing tests**
  - `preferences.test.ts`: `fontUrlsRoundTripAndDefaultToEmpty` (set both, read them back, and a stored object with missing or non-string values yields `""`).
  - `fontStatus.test.ts`: `statusStartsIdleAndNotifiesOnChange` (a listener fires once on `idle -> loading`, not on a repeat of the same value), `slotsAreIndependent`.
  - `fonts.test.ts`, with `afterEach` also removing every `link[data-fuda-font]` and calling `resetFontStatus()`:
    - `webFontUrlAcceptsOnlyHttps`: accepts `" https://fonts.googleapis.com/css2?family=Noto+Sans+JP&display=swap "` (returns it trimmed), rejects `"http://x.test/a.css"`, `"javascript:alert(1)"`, `"data:text/css,a{}"`, `"not a url"`, `""`, and an `https://` URL of 2049 characters.
    - `applyFontStylesheetsCreatesOneLinkPerSlot`: both URLs set gives two links with `rel=stylesheet`, `crossorigin=anonymous` and the right `data-fuda-font`, statuses `loading`.
    - `applyFontStylesheetsIsIdempotent`: a second call with the same URLs keeps the same two elements (identity, not just count).
    - `applyFontStylesheetsReplacesAChangedUrl`: a new URL replaces the element, and status goes back to `loading`.
    - `applyFontStylesheetsRemovesEmptyAndUnusableUrls`: `""` and `"http://x.test/a.css"` remove the link and set status `idle`.
    - `loadAndErrorEventsSetStatus`: dispatching `load` gives `loaded`, `error` gives `error`.
    - `eventsFromAReplacedLinkAreIgnored`: keep the old element, replace the URL, dispatch `error` on the old element, and the status is still `loading`.
- [ ] **Step 2: Run to verify they fail**

Run: `pnpm --dir web exec vitest run src/lib/preferences.test.ts src/lib/fontStatus.test.ts src/lib/fonts.test.ts`
Expected: FAIL (missing exports and fields).

- [ ] **Step 3: Implement**
  - Add the two fields to `Preferences`, `defaults` and `parse` in `preferences.ts`, next to `fontSans`.
  - Write `fontStatus.ts` as a module-level store, one status per slot, same listener-set pattern as `preferences.ts`. `getFontStatus` must return a stable primitive, so `useSyncExternalStore` needs no caching.
  - In `fonts.ts` write `webFontUrl` and `applyFontStylesheets`. Per slot: compute `webFontUrl(...)`, find `link[data-fuda-font="<slot>"]`. No URL: remove the link and set `idle`. Same `href` as the existing link: do nothing. Otherwise remove the old link, create the new one, attach `load` and `error` listeners that act only when `link.isConnected` and the link is still the slot's current element, set `loading`, append to `document.head`. Compare against `link.getAttribute("href")` rather than `link.href` so a relative resolution cannot cause a mismatch. A short comment explains the connected check (a replaced link can still fire late).
- [ ] **Step 4: Run to verify they pass**

Run: `pnpm --dir web exec vitest run src/lib/preferences.test.ts src/lib/fontStatus.test.ts src/lib/fonts.test.ts`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add web/src/lib
git commit -m "feat(web): manage web font stylesheet links" -m "Co-Authored-By: Claude Sonnet 5.5 <noreply@anthropic.com>"
```

### Task 2: Wiring and the Preferences UI

**Files:**
- Create: `web/src/lib/useFontStylesheets.ts`
- Create: `web/src/lib/useFontStylesheets.test.ts`
- Modify: `web/src/main.tsx` (next to `applyFonts(getPreferences())`)
- Modify: `web/src/features/shell/AppLayout.tsx` (the font `useEffect`, around line 78)
- Modify: `web/src/features/preferences/PreferencesScreen.tsx` (Fonts fieldset, around lines 151-183)
- Modify: `web/src/features/preferences/PreferencesScreen.test.tsx`

**Interfaces:**
- Consumes: `applyFontStylesheets`, `webFontUrl` (`fonts.ts`), `useFontStatus` (`fontStatus.ts`), `Preferences.fontSansUrl` / `fontMonoUrl`.
- Produces: `useFontStylesheets(urls: { fontSansUrl: string; fontMonoUrl: string }, delayMs?: number): void`, a hook that calls `applyFontStylesheets` after the values have been unchanged for `delayMs` (default 500). The first call after mount applies at once, since `main.tsx` has already applied the stored values and the hook must then be a no-op because of idempotence.

- [ ] **Step 1: Write the failing tests**
  - `useFontStylesheets.test.ts` (`renderHook`, fake timers): `appliesAfterTheDelayNotPerKeystroke` (rerender with `"https://a.test/1"`, `"https://a.test/12"`, `"https://a.test/123"` at 100 ms steps, advance past 500 ms, and only the last URL's link exists, with no link created in between), `clearingTheUrlRemovesTheLink`, `unmountCancelsAPendingApply`.
  - `PreferencesScreen.test.tsx`:
    - `fontStylesheetUrlsPersist`: typing in "Text font stylesheet URL" and "Monospace font stylesheet URL" stores `fontSansUrl` and `fontMonoUrl`.
    - `anUnusableStylesheetUrlShowsTheFormatMessage`: typing `http://x.test/a.css` shows "Enter an https:// URL" under that input, and a valid https URL does not.
    - `aFailedStylesheetShowsTheErrorUntilTheUrlIsCleared`: set a valid URL, call `setFontStatus("sans", "error")` inside `act`, expect the error text, then clear the input and expect the text gone (status goes `idle` once the hook has applied, so advance the debounce or call `applyFontStylesheets` directly).
- [ ] **Step 2: Run to verify they fail**

Run: `pnpm --dir web exec vitest run src/lib/useFontStylesheets.test.ts src/features/preferences/PreferencesScreen.test.tsx`
Expected: FAIL.

- [ ] **Step 3: Implement**
  - `useFontStylesheets` with a `useEffect` and `setTimeout`, cleaning up on change and unmount.
  - `main.tsx`: call `applyFontStylesheets(getPreferences())` right after `applyFonts(...)`, so a saved font is requested before React mounts.
  - `AppLayout.tsx`: call `useFontStylesheets({ fontSansUrl, fontMonoUrl })` with the two values taken from `usePreferences()`. Leave the existing `applyFonts` effect alone.
  - `PreferencesScreen.tsx`: after each family input add its URL input (`id` `pref-font-sans-url` / `pref-font-mono-url`, labels and placeholder from the spec, section 4.1). Under each, show `styles.error` text for the two cases: non-empty value with `webFontUrl(value) === null` gives the format text, else `useFontStatus(slot) === "error"` gives the load error text. Add the new hint sentence from section 4.1 below the existing one. Reuse `styles.error` and `styles.hint`.
- [ ] **Step 4: Run to verify they pass**

Run: `pnpm --dir web exec vitest run src/lib/useFontStylesheets.test.ts src/features/preferences/PreferencesScreen.test.tsx`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add web/src
git commit -m "feat(web): add stylesheet URL fields for fonts to Preferences" -m "Co-Authored-By: Claude Sonnet 5.5 <noreply@anthropic.com>"
```

### Task 3: Offline cache in the service worker

**Files:**
- Create: `web/src/sw/fontCacheRoute.ts`
- Create: `web/src/sw/fontCacheRoute.test.ts`
- Modify: `web/vite.config.ts` (`workbox.runtimeCaching`)

**Interfaces:**
- Produces: `cachedFontStylesheet` and `cachedFontFile`, both `({ url, request }: { url: URL; request: Request }) => boolean`.

- [ ] **Step 1: Write the failing test**

`fontCacheRoute.test.ts`. The matchers read `request.method` and `request.destination`, and the test runtime's `Request` cannot set `destination`, so pass plain objects cast to `Request`. Write a helper `call(matcher, href, destination, method = "GET")` building `url` from `new URL(href)` and `{ method, destination } as Request`.
  - `crossOriginStylesheetsMatch`: `https://fonts.googleapis.com/css2?family=Inter` with `"style"` matches `cachedFontStylesheet` and not `cachedFontFile`.
  - `crossOriginFontFilesMatch`: `https://fonts.gstatic.com/s/inter/v1/a.woff2` with `"font"` matches `cachedFontFile` and not `cachedFontStylesheet`.
  - `sameOriginAssetsDoNotMatch`: the same destinations on `new URL("assets/a.css", self.location.href)` and `.../a.woff2` match neither.
  - `otherDestinationsAndWritesDoNotMatch`: cross-origin `"script"`, `"image"` and `"document"` match neither, and a `POST` with `"style"` does not match.

- [ ] **Step 2: Run to verify it fails**

Run: `pnpm --dir web exec vitest run src/sw/fontCacheRoute.test.ts`
Expected: FAIL (module missing).

- [ ] **Step 3: Implement**
  - `fontCacheRoute.ts` with the two matchers. Same-origin check is `url.origin !== self.location.origin`. Start the file with the same "runs inside the worker, must be self-contained" comment as `apiCacheRoute.ts`, and add a comment that matching by destination and origin (not host) is what makes hosts other than Google work.
  - `vite.config.ts`: import both matchers and add two `runtimeCaching` entries after the API one, using the cache names, handlers, `cacheableResponse`, `expiration` values from Global Constraints. Add a comment saying why font files use CacheFirst (a face never changes under its URL) and the stylesheet uses StaleWhileRevalidate (small, and a day-old copy is fine).
- [ ] **Step 4: Run test, then build, then inspect the worker**

Run: `pnpm --dir web exec vitest run src/sw/fontCacheRoute.test.ts` (expected PASS), then `make web`.
Then confirm the generated worker carries both caches: `grep -c "fuda-font-css\|fuda-font-files" internal/webui/dist/sw.js` should print at least 2.

- [ ] **Step 5: Commit**

```bash
git add web/src/sw web/vite.config.ts
git commit -m "feat(web): cache cross-origin font stylesheets and files offline" -m "Co-Authored-By: Claude Sonnet 5.5 <noreply@anthropic.com>"
```

### Task 4: End-to-end flow, docs, and the full check

**Files:**
- Create: `web/e2e/fonts.spec.ts`
- Modify: `docs/superpowers/specs/2026-10-24-fuda-web-design.md` (section 4.13, the Fonts bullet)
- Modify: `AGENTS.md` (the status list, one paragraph in the style of the others, naming the spec and this plan)

- [ ] **Step 1: Write the e2e flow**

`fonts.spec.ts`, using `page.route` for a made-up cross-origin host such as `https://fonts.test/ok.css` and `.../missing.css`. `ok.css` answers 200 with `content-type: text/css`, `access-control-allow-origin: *` and a tiny `@font-face { font-family: "FudaTest"; src: local("Arial"); }`. `missing.css` answers 404. Flow `fonts: a stylesheet URL loads and a bad one shows the error`:
  1. Open `/preferences`, fill "Text font stylesheet URL" with the ok URL, wait past the debounce, and expect `link[data-fuda-font="sans"]` to exist and no error text.
  2. Fill the URL with the missing one and expect "Could not load this stylesheet" to appear.
  3. Clear the input and expect the link to be gone and the error text to disappear.

If the production worker intercepts and breaks `page.route` for these requests, check `web/playwright.config.ts` for a `serviceWorkers` option and use `"block"` for this spec only. Say so in a comment.

- [ ] **Step 2: Update docs**
  - Section 4.13 of the web design: extend the Fonts bullet with the two optional stylesheet URLs, the 500 ms wait before a typed URL is applied, and a pointer to `2026-11-03-fuda-web-fonts-design.md`.
  - `AGENTS.md`: add the status paragraph.

- [ ] **Step 3: Run the full check**

Run: `make ci`, then `make web-e2e` and `make web-size`.
Expected: all pass. Quote the result lines when reporting.

- [ ] **Step 4: Commit**

```bash
git add web/e2e docs AGENTS.md
git commit -m "test(web): cover web font loading end to end" -m "Co-Authored-By: Claude Sonnet 5.5 <noreply@anthropic.com>"
```

- [ ] **Step 5: Hand over for the manual check**

Run `make preview TASK=<task ID>` outside the sandbox and paste the URL as a Markdown link and in a code block (see AGENTS.md). Ask the owner to do the checks in section 8 of the spec on the Android device.
