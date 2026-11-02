# fuda web fonts: load fonts that are not installed

Refines section 4.13 of the web UI design
(`2026-10-24-fuda-web-design.md`). Where the two differ, this document wins
for fonts.

## 1. Intent

The Fonts section of Preferences takes family names and trusts that the
device has them. A Mac has plenty. Android Chrome has very few, so there the
setting is close to useless (the owner tried Noto Sans CJK JP on Android 17,
Chrome 156, and nothing changed). The owner wants to name a font that the
device lacks and have fuda fetch it, the way Obsidian lets you pick any font.

## 2. Decisions

Made by the owner on the task, not to be reopened:

- Text font and Monospace font each get their own source. There is no single
  shared URL.
- The source is stored per browser in `localStorage`, like the rest of the
  fonts. There is no server-side setting.
- Loaded fonts are cached so they still show offline.
- When a source fails to load, Preferences shows an error. Falling back to the
  system fonts stays as it is today.

Decided in the design conversation:

- The source is a stylesheet URL, the kind Google Fonts gives in its embed
  code (`https://fonts.googleapis.com/css2?family=Noto+Sans+JP&display=swap`).
  The stylesheet carries the `@font-face` rules, so fuda never builds one.
  This also suits CJK fonts, because such stylesheets split the font with
  `unicode-range` and the browser only downloads the pieces that the screen
  uses.
- Direct font file URLs and uploading files to the server are out. See the
  non-goals.

## 3. Goals, non-goals

Goals:

- Paste a stylesheet URL, write the family name in the existing font field,
  and see the font across the UI.
- Work offline once the font has been loaded.
- Tell the owner when the URL does not load.

Non-goals:

- Direct woff2 or ttf URLs. They could be added later by generating an
  `@font-face` for URLs that do not end in a stylesheet. Not now.
- Uploading font files, self-hosting them, or any server involvement. The
  server sends no Content-Security-Policy, so it needs no change either.
- Checking that the family name matches a face in the stylesheet. A wrong name
  falls back to the system font silently, as an uninstalled name does today.
- A font picker or search over a catalog.
- Preloading, or blocking the first paint on the font. The stylesheets should
  carry `display=swap`, and the hint says so.

## 4. Behavior

### 4.1 Preferences

Two new fields, `fontSansUrl` and `fontMonoUrl`, strings that default to
empty (empty means none). They sit in `Preferences`
(`web/src/lib/preferences.ts`) and are read with the same
type-check-or-default rule as `fontSans`.

In the Fonts section each URL input goes directly under its family input:

- "Text font stylesheet URL", placeholder
  `https://fonts.googleapis.com/css2?family=...`
- "Monospace font stylesheet URL", same placeholder

A hint under the pair reads: "Optional. Paste the stylesheet URL from the
Google Fonts embed code (add display=swap), then write the family name in the
field above." The existing hint about installed names stays.

### 4.2 Accepted URLs

A value is usable when `new URL(value)` parses, the protocol is `https:`, and
the string is at most 2048 characters. Anything else is not applied and the
input shows "Enter an https:// URL". Surrounding whitespace is trimmed first.
No host allowlist: the owner may use Bunny Fonts or their own host.

### 4.3 Applying

`web/src/lib/fonts.ts` gains `applyFontStylesheets(pref)`. For each slot
(`sans`, `mono`) it keeps at most one
`<link rel="stylesheet" crossorigin="anonymous" data-fuda-font="sans|mono">`
in `<head>`:

- usable URL and no link yet: create the link,
- usable URL that differs from the link's `href`: replace the link,
- empty or unusable URL: remove the link.

`crossorigin="anonymous"` makes the response readable by the worker and the
page, and web fonts need CORS anyway. A host without CORS headers therefore
fails and shows the error, which is correct because its fonts would not load
either.

The family still comes from `fontSans` / `fontMono` through the existing
`--font-sans` / `--font-mono` properties, so nothing about `applyFonts`
changes. It is called from the same two places as `applyFonts`: `main.tsx`
before the first render, and `AppLayout.tsx`. The `AppLayout` call waits 500
ms after the last change before it applies a URL, because a half-typed
`https://f` is already a valid URL and would otherwise fetch a stylesheet per
keystroke. The call in `main.tsx` applies at once.

### 4.4 Load status

A small module-level store, `web/src/lib/fontStatus.ts`, holds per slot one
of `idle`, `loading`, `loaded`, `error`, with `subscribe` and `getSnapshot`
for `useSyncExternalStore`. The link's `load` and `error` events set it. A
replaced or removed link goes back to `idle` or `loading`. The store lives
outside React so the status survives leaving and reopening Preferences.

Preferences shows under each URL input:

- `loading`: nothing (the page is not blocked, so no spinner),
- `error`: "Could not load this stylesheet. The system font is used." in the
  error color the screen already uses,
- otherwise nothing.

### 4.5 Offline caching

The worker gets two more `runtimeCaching` entries in `vite.config.ts`, with
matchers in `web/src/sw/fontCacheRoute.ts`. Like `apiCacheRoute.ts` they run
inside the worker, are serialized by Workbox, and must not refer to anything
outside themselves.

- Stylesheets: GET, `request.destination === "style"` and a different origin
  from the worker. Handler `StaleWhileRevalidate`, cache `fuda-font-css`,
  `cacheableResponse: { statuses: [200] }`, `maxEntries: 10`. Stale-while-
  revalidate fits because a stylesheet is small, a day-old copy is fine, and
  the page does not need the refreshed copy to render.
- Font files: GET, `request.destination === "font"` and a different origin.
  Handler `CacheFirst`, cache `fuda-font-files`,
  `cacheableResponse: { statuses: [200] }`, `maxEntries: 400`,
  `maxAgeSeconds` one year. The count is high on purpose, since one CJK
  family is dozens of `unicode-range` pieces.

Matching on destination and origin, not on `fonts.googleapis.com`, makes any
host work. Same-origin assets are already precached and are not touched.

The browser's own HTTP cache also keeps these files (Google serves the font
files with a one-year lifetime and the stylesheet with about a day), so a
second visit does not download them again even before the worker's cache
matters. The worker's cache is what makes them survive going offline and
storage eviction better.

### 4.6 Failure

Network failure, a non-2xx answer, a blocked mixed-content URL and a host
without CORS all fire the link's `error` event and end in the error message
of 4.4. While offline with nothing cached the message also shows, which is
true. The UI keeps using the system fonts in every case.

## 5. Constraints

- Gzipped entry bundle stays under the `make web-size` budget (256000
  bytes). The change adds one small module and a few fields.
- Existing stored preferences without the new fields keep working (default to
  empty).
- Mobile and desktop share the same fields, but each browser keeps its own
  values. The owner sets the Android one on the Android device.

## 6. Tests

Test first, as everywhere. Names are suggestions.

- `fonts.test.ts`: URL validation (https only, trimmed, length, garbage),
  `applyFontStylesheets` creates, replaces and removes the right `<link>`,
  keeps at most one per slot, sets `crossorigin`.
- `fontStatus.test.ts`: `load` and `error` events move the status, replacing a
  link resets it, subscribers are notified.
- `preferences.test.ts`: the new fields round-trip and default to empty when
  missing or not a string.
- `fontCacheRoute.test.ts`: matchers accept cross-origin style and font GETs
  and reject same-origin requests, other destinations and non-GET requests.
- `PreferencesScreen` test: typing a URL updates the preference, an unusable
  value shows the format message, the error message shows when the status is
  `error`.
- Playwright (`web-e2e`), one flow: set a stylesheet URL that the test server
  answers with a tiny `@font-face`, check the `<link>` exists and the status
  is clean, then point it at a URL that returns 404 and check the error text.
  Cross-origin loading in the real service worker is checked by hand, see the
  next section.

## 7. Left to the builder

- The exact error color token and spacing, following the neighbouring hints.
- Whether the status store lives in `fonts.ts` or its own file, if that reads
  better.
- The e2e fixture mechanism (a route on the throwaway server or Playwright's
  `page.route`).

## 8. Check by hand before merging

Run `make preview` and open it on the Android device:

1. Set Text font to `Noto Sans JP` and its stylesheet URL to the Google Fonts
   one. The UI changes to Noto Sans JP.
2. In devtools, confirm the second page load answers the font files from
   cache (disk or worker), not the network.
3. Go offline and reload. The font still shows.
4. Enter a wrong URL. The error shows and the system font remains.
