# Export and import of the browser's preferences

Status: requirements approved by the owner on 2026-12-28. Extends section 4.13
of the web design (`2026-10-24-fuda-web-design.md`).

## 1. Intent

The "This browser" settings live in one browser's `localStorage`. Some changes,
such as a new app icon, reach an installed PWA only after it is removed and
added again, and the owner then has to enter every setting by hand. A file with
the settings brings them back in one step.

## 2. How the owner uses it

When: before removing the PWA (or moving to another browser), and once after
adding it again.

1. Open Preferences. "Export and import" is the first item of "This browser".
2. Press **Export settings**. The browser saves
   `milepost-preferences-<date>.json`. Nothing in milepost changes.
3. Remove the PWA and add it again, then open Preferences.
4. Press **Import settings** and pick the file. The settings of this browser are
   replaced by those of the file and show at once, with the line "Settings
   imported from <file name>." There is no Save button and no confirmation. To
   be able to go back, export the current settings first.
5. If notifications are off here, the same line says to turn them on below. A
   file cannot do that, because the browser has to ask for the permission.
6. If the server needs an access token, enter it when milepost asks for it. The
   file never holds the token.

A file that cannot be used shows the reason under the buttons and changes
nothing. Pick another file to try again.

## 3. Decisions

- **All of the stored preferences except the token.** This includes the ones
  set outside the screen: rail collapsed, detail full screen, the auto start
  hours and the last choices of the Start agent dialog. A preference added
  later is exported without further work.
- **No access token in the file.** Whoever gets the file could use it. On
  import a `token` in the file is ignored too, and the token stored in this
  browser stays, so an import can neither sign the browser out nor replace its
  credentials.
- **Replace, not merge.** A field that is missing or invalid gets its default,
  by the same field-by-field check that reads the stored settings. The result
  depends on the file only, not on what was set before.
- **Quiet hours are checked as `HH:MM`** in that check. Until now any string
  passed, which was harmless while only the time picker wrote them.
- **The file names its format.** Without a marker any JSON object would pass
  and reset every setting to its default.
- **No type filter in the file picker.** A phone can report a downloaded
  `.json` file under another type and would then refuse to let it be picked. A
  wrong file is caught when it is read.
- **Done in the browser.** No API and no server-side copy: these settings are
  per browser on purpose.

Not included: server settings, drafts, recent tasks, the last visited screen
and offline data.

## 4. File format

```json
{
  "format": "milepost.preferences",
  "version": 1,
  "exported_at": "2026-12-28T14:30:00.000Z",
  "preferences": { "actor": "owner", "theme": "dark" }
}
```

`preferences` has the field names of `Preferences` in
`web/src/lib/preferences.ts`. `exported_at` is for people and is not read.

| File | Message |
| --- | --- |
| Not readable, or not JSON | This file could not be read as JSON. |
| JSON without the marker or without `preferences` | This is not a milepost settings file. |
| Another `version` | This settings file has a version that this milepost cannot read. |
| Valid, but the browser cannot store it | This browser could not store the settings. |

## 5. Notifications

After an import the quiet hours are sent to the server through the same ordered
queue as an edit in the form. `syncPush` does nothing unless notifications are
on here. A window with only one end is sent as no window.
