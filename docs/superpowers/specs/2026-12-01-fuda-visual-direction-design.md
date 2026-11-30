# Web UI visual direction

## Problem

The web UI looks like every other tool: system font, a blue accent
(`--accent` #2f6fde), gray hairlines. Nothing says "fuda" (札, a tag or
card). A full redesign is not wanted. This spec picks one place to carry the
identity and keeps everything else as it is.

It depends on `2026-12-01-fuda-design-tokens-design.md` (radius, spacing and
text-size tokens). Build it after that plan, so the new parts use the tokens.

## Decision

The identity lives in how the **task ID** and the **priority and status
marks** are drawn. The accent color and the typeface stay as they are.

Why this place and not the accent color or the typeface:

- The ID and the marks appear on every row of every list and in every detail
  header. They are the most repeated element, so a small change is seen
  everywhere.
- The accent color, the fonts and the font size are user settings (web
  design spec 4.13, Preferences). A new default there is overridden for
  anyone who changed it. The ID and marks do not depend on those settings.
- The ID is already a tag-like thing (`ABC-23`), which ties to the name.

Out of scope: the accent color, the typeface, the dark theme palette,
layout, and the Preferences settings. All of them keep working unchanged.

## Today

```
 MOD-23   |||  ● Dungeon generation overhaul          P1  [Task] [v0.3]
 ^ gray mono text, no frame     ^ 3 bars   ^ dot, color by category   ^ bare text
```

- ID: `--fg-muted` monospace text, no frame (`TaskRow.module.css` `.id`).
- Priority: bare `P1` text in gray. The color tokens `--p0` to `--p3` exist
  but the row does not use them.
- Status: a 10px dot. Todo is a blue disc with a play triangle, In Progress is
  an amber disc, Waiting is an amber ring with bars.
- Richness: three small bars.

The row reads as a flat table. The ID and priority are the two things the
owner scans for, and both are the quietest text on the row.

## Proposal

### Tokens

No new hue is added. The marks reuse the existing semantic tokens, so the
dark theme and user color settings keep working.

| Token | Role | Light | Dark |
|---|---|---|---|
| `--tag-bg` | fill of the ID tag | `--bg-raised` | `--bg-raised` |
| `--tag-edge` | edge and punch hole of the tag | `--fg-faint` | `--fg-faint` |
| `--p0` to `--p3` | priority mark color | existing | existing |
| `--ok`, `--warn`, `--merged` | status mark color | existing | existing |

Type: the ID stays in `--font-mono`, weight 600, so the user's font setting
still applies. Letter spacing is 0.02em.

### The ID as a tag

The ID is drawn as a small tag: a rounded rectangle with the left corners cut
and a punch hole, like a price tag (札). The project prefix is muted, the
number is full color, so the number that differs between rows stands out.

```
today      MOD-23
proposal   ◖ MOD·23 ▸        prefix in --fg-muted, number in --fg
```

- Shape: `--radius-md`, a 6px hole drawn with a radial gradient in `--tag-edge`
  on the left, `--tag-bg` fill, 1px `--tag-edge` border at 40% mix.
- The copyable text stays `MOD-23`. The visual separator is a CSS pseudo
  element, so selecting and copying still gives the real ID.
- The tag has a fixed minimum width (as `.id` does now) so titles still line
  up across rows.
- Detail header: the same tag at 1.25 times the size, next to the title.

### Priority as a stripe

Priority gets a 3px colored stripe on the left edge of the row, in the
priority color (`--p0` to `--p3`). P3 and no priority show no stripe, so the
list is calm unless something is urgent. The `P1` text stays (it is the
popover anchor) and keeps its place. Color is never the only signal because
the text remains.

### Status mark

The dot keeps its shape rules, which already work without color. Two changes:

- The mark gets 12px instead of 10px so the shapes read better.
- Done shows a check inside the disc in `--ok`, so finished work is not just
  dimmed.

### Wireframes

Desktop list, today and proposal:

```
today
+---------------------------------------------------------------------+
| MOD-23   |||  ● Dungeon generation overhaul         P1 [Task] [v0.3] |
| MOD-24   |||  ▶ Room templates for the second...    P1 [Task]        |
| MOD-25   ||.  ▶ Corridor connectivity check        P2 [Task]        |
+---------------------------------------------------------------------+

proposal
+---------------------------------------------------------------------+
|▌◖MOD·23▸ |||  ● Dungeon generation overhaul         P1 [Task] [v0.3] |
|▌◖MOD·24▸ |||  ▶ Room templates for the second...    P1 [Task]        |
| ◖MOD·25▸ ||.  ▶ Corridor connectivity check        P2 [Task]        |
+---------------------------------------------------------------------+
 ▌ = 3px priority stripe (P0 to P2), the tag edge is drawn
```

Detail header:

```
today      MOD-23   Dungeon generation overhaul
proposal   ◖ MOD·23 ▸   Dungeon generation overhaul
```

Phone list (two lines per row, same markup as desktop):

```
today
| ● Dungeon generation overhaul        P1 |
|   MOD-23  |||  [Task] [v0.3]            |

proposal
|▌● Dungeon generation overhaul        P1 |
|▌  ◖MOD·23▸  |||  [Task] [v0.3]          |
```

### Check against "looks like every other tool"

- First draft: colored status chips and a bold accent bar. That is the common
  Linear or Jira look, so it was dropped.
- Kept: the tag shape. No other tracker draws the ID as an object, and it
  carries the 札 idea without a logo or a new font.
- Dropped: a per-priority background tint on the whole row. It fights the
  selection highlight and the finished-row dimming.
- Dropped: emoji or icon fonts for priority. They differ per OS.

## How the owner uses it

Nothing to learn or configure. The owner opens Tasks as before and sees the
ID drawn as a tag and a colored stripe on the urgent rows (P0 to P2). Clicking
the ID, the priority text, the status mark and the row works as it does today.
Copying an ID gives the plain text `MOD-23`. Preferences (theme, colors, fonts,
font size) apply as before, the tag and stripe follow the chosen theme.

## Constraints

- Works in light, dark and the user's color and font settings. No raw hex in
  the new CSS, only tokens.
- `--font-scale` scales the tag. No fixed pixel text sizes.
- Color is not the only carrier of meaning: the priority text and the status
  shapes stay.
- Selected, focused and finished rows keep their current treatment, the stripe
  sits inside the row border so it does not shift the layout.
- Touch targets are unchanged (the tag is not a new control).

## Plan outline

The plan (`docs/superpowers/plans/<date>-fuda-visual-direction.md`) is written
when this spec is accepted. Its tasks, one commit each:

1. A shared `TaskId` component (tag, prefix and number, copy-safe text) with a
   test that the text content is the plain ID. Use it in the list row, the
   detail header, children, relations and the pull request list.
2. The priority stripe on `TaskRow`, with a test per priority.
3. The 12px status mark and the Done check.
4. Update `docs/web-ui.md` (list row, detail header) and check light, dark,
   phone and a custom font in screenshots.
