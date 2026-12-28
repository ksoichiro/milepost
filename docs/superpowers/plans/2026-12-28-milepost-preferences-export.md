# Export and import of the browser's preferences: implementation plan

Spec: `docs/superpowers/specs/2026-12-28-milepost-preferences-export-design.md`.

One pull request. Test first in each task. Web only: no API change.

- [x] **Task 1: file format.**
  - Tests in `web/src/lib/preferencesFile.test.ts`: every field survives an
    export, a cleared storage and an import. The file has no token. An import
    keeps the stored token and ignores one in the file. Invalid and missing
    fields become defaults. Each error of spec section 4 leaves the settings as
    they were. In `preferences.test.ts`: quiet hours that are not `HH:MM` are
    dropped.
  - `web/src/lib/preferences.ts`: split the field checks out of `parse`, add
    `replacePreferences`. `web/src/lib/preferencesFile.ts`: export and import.
- [x] **Task 2: screen.**
  - Tests in `PreferencesScreen.test.tsx`: the exported file, an import that
    applies at once and syncs the quiet hours, the notification note only when
    notifications are not on, an error that changes nothing and goes away after
    a good import.
  - `web/src/features/preferences/PreferencesTransfer.tsx`, first in "This
    browser".
  - `web/e2e/preferences.spec.ts`: download, clear the storage, import.
- [x] **Task 3: docs.** `docs/web-ui.md` (Preferences) and section 4.13 of the web
  design.
