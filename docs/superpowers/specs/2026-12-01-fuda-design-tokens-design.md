# Web UI design tokens

## Problem

`web/src/styles/tokens.css` defines colors and fonts only. Corner radius,
spacing, text size, control height, shadow, stacking order and page width are
written as literals in each CSS Module, so the same kind of part looks
different from screen to screen. Colors are already in order: no raw hex
value lives outside `tokens.css`, and `color-mix` is used in 31 places on top
of the tokens.

This spec names the missing tokens, fixes their values, and maps every value
in use today to one of them. It keeps the current look. A new look (accent
color, typeface, how IDs and priorities are drawn) is a separate proposal and
out of scope here.

## What the code has today

Counts come from the 100 CSS files under `web/src` on 2026-12-01.

| Item | Values in use |
|---|---|
| border-radius | 18 kinds. 4px x122, 6px x42, 8px x13, 50% x13, then 3, 7, 2, 12, 9, 20, 14, 10, 1, 999px and top-only forms |
| font-size | 15 kinds. 12px x125, 13px x83, 11px x38, 16px x12, 14px x12, 18px x10, 10px x8, 15px x6, all as `calc(Npx * var(--font-scale))`. Outside the scale: 0.85em x2, 1.2em, 1.4em, 1.6em, and fixed 16px, 12px, 10px |
| font-weight | 600 x49, 700 x5 |
| gap | 8px x89, 4px x50, 6px x46, 2px x21, 12px x19, 16px x9, and 10, 3, 24 and mixed pairs |
| padding | 8px x97, 4px x75, 6px x65, 12px x47, 16px x35, 2px x32, 10px x28, and 1, 3, 5, 14, 24, 28, 40 |
| control height | buttons 24, 28, 30, 34, 35. Inputs 22, 28, 30, 34. Touch targets 40 and 44 |
| page max-width | 880 (Labels, Schedules, Refine, Milestones, Branches), 720 (Settings), 560 (Preferences). Ask is left-aligned with no limit |
| screen title and section heading | Refine 14px/600, Schedules 14px/700, Settings 15px/700, Preferences 16px/700 |
| shadow | 3 kinds: `0 4px 12px /20%`, `0 4px 16px /18%`, `0 -4px 8px /8%` |
| z-index | 15 kinds from 1 to 71, no names |
| breakpoint | 767, 768, 1023, 1024px, plus 640px in `MilestoneRow.module.css` |
| `--font-mono` fallback | three spellings in `UpdaterSection`, `ScheduleRow`, `MessageBox` |
| transition | none |

## Decisions

### Names and rules

- One scale per property, named by step, not by use (`--space-3`, not
  `--gap-toolbar`). A part picks the step that fits and does not invent a
  value.
- The values on the scale are the ones already dominant, so most files change
  by renaming only. A value between two steps moves to the nearest one, and
  a tie moves up.
- Tokens that do not change per theme go in a new `:root` block at the top of
  `tokens.css`, before the color blocks. Text sizes include `--font-scale`, so
  a part never writes `calc(... * var(--font-scale))` itself.
- `@media` conditions cannot read a custom property, so breakpoints are
  documented in a comment in `tokens.css` and checked by the guard below.

### Radius

| Token | Value | Replaces |
|---|---|---|
| `--radius-sm` | 4px | 4px, 3px, 2px, 1px |
| `--radius-md` | 6px | 6px |
| `--radius-lg` | 8px | 8px, 7px, 9px |
| `--radius-xl` | 12px | 12px, 10px, 14px |
| `--radius-pill` | 999px | 999px, 20px |
| `--radius-round` | 50% | 50% |

Top-only forms such as `12px 12px 0 0` use the same token for the rounded
corners (`var(--radius-xl) var(--radius-xl) 0 0`). A `0` radius stays `0`.

### Spacing

One scale for gap, padding and margin.

| Token | Value | Replaces |
|---|---|---|
| `--space-1` | 2px | 2px |
| `--space-2` | 4px | 4px, 3px |
| `--space-3` | 6px | 6px, 5px |
| `--space-4` | 8px | 8px |
| `--space-5` | 12px | 12px, 10px |
| `--space-6` | 16px | 16px, 14px |
| `--space-7` | 24px | 24px |

A 1px value is an optical hairline correction and stays a literal. Layout
sizes such as a 28px icon column or a 40px indent are dimensions, not spacing,
and also stay literals. The guard lists them.

### Text

| Token | Value | Replaces |
|---|---|---|
| `--text-2xs` | 10px | 10px |
| `--text-xs` | 11px | 11px |
| `--text-sm` | 12px | 12px |
| `--text-md` | 13px | 13px |
| `--text-lg` | 14px | 14px |
| `--text-xl` | 16px | 16px, 15px |
| `--text-2xl` | 18px | 18px |

All are `calc(Npx * var(--font-scale))`. The fixed 16px, 12px and 10px in
`AttachmentList.module.css` and `chat.module.css`, and the 0.85em in
`Select.module.css` and `MergeReviewLink.module.css`, move to the nearest
token so they follow the font scale like the rest. The 1.2em, 1.4em and 1.6em
values size an icon or glyph relative to its text and stay as they are.

Weights: `--weight-normal` 400 and `--weight-strong` 600. The five 700s move to
600.

Headings: the title of a screen is `--text-2xl` with `--weight-strong`. A
section heading inside a screen is `--text-lg` with `--weight-strong`. Settings
(15px) and Preferences (16px) section headings become 14px, Schedules goes from
700 to 600.

### Control height

| Token | Value | Replaces |
|---|---|---|
| `--control-sm` | 24px | 22px, 24px |
| `--control-md` | 28px | 26px, 28px, 30px |
| `--control-lg` | 34px | 32px, 34px, 35px |
| `--control-touch` | 44px | 40px, 44px |

Buttons and inputs on the same row share one step. `--control-md` is the
default and `--control-lg` is for the form screens (Settings, Preferences).
`--control-touch` is the `min-height` under `@media (pointer: coarse)`. The 40px
touch targets grow to 44px, the size of the larger ones already in use, so a
phone has one touch size.

The duplicated button rules (`.button` and `.saveButton` in
`PreferencesScreen.module.css`, `.button` in `AppLayout.module.css`, and
similar) are not merged by this spec. They read the tokens above, so they
agree in size. Merging them into a shared component is a separate cleanup.

### Shadow

| Token | Value | Use |
|---|---|---|
| `--shadow-popover` | `0 4px 12px rgb(0 0 0 / 20%)` | popovers and pickers (the 16px/18% one joins it) |
| `--shadow-bar-up` | `0 -4px 8px rgb(0 0 0 / 8%)` | a bar pinned to the bottom edge |

`inset` accent bars and focus rings are part of a state, not an elevation, and
stay in their modules.

### Stacking order

Included now, because stacking bugs were repeated (a panel under a task row, a
toast over the add button). The layers keep the order already in use, so
nothing changes on screen.

| Token | Value | Parts (today's value) |
|---|---|---|
| `--z-raised` | 1 | local stacking inside one part (1, 2, 5). The bulk bar is `+ 1`, to stay above the sticky group headers |
| `--z-sticky` | 10 | sticky bars, the add button, the bottom bar |
| `--z-popover` | 20 | popovers, toolbar menus, usage meters |
| `--z-dialog` | 30 | dialog backdrop. The panel is `calc(var(--z-dialog) + 1)` |
| `--z-menu` | 40 | project menu, refine menu, chat popovers |
| `--z-toast` | 50 | toast, the preferences and layout overlays now at 50 |
| `--z-dialog-top` | 60 | start dialog, toolbar action, rail and refine indicator above content. The image viewer is `+ 1` |
| `--z-picker` | 65 | pickers and selects opened inside a dialog. Their list is `+ 1` |
| `--z-system` | 70 | token prompt and the offline queue badge. Their panel is `+ 1` |

A new part picks the lowest layer that is above what it must cover and does not
add a number. The step between layers is 10 so a layer can be added later.

### Page width

Two tiers, not one value. A form is easier to read narrow, and a list needs
width.

| Token | Value | Screens |
|---|---|---|
| `--page-form` | 640px | Settings, Preferences |
| `--page-list` | 880px | Milestones, Labels, Schedules, Branches, Refine |

Both are centered with `margin: 0 auto` and the same horizontal padding, so the
left edge no longer jumps between the screens of one project. Settings goes
from 720px to 640px and Preferences from 560px to 640px. Its rows with a button
(Local repository path, Remote URL) must still fit on one line at 640px.

Ask is a workspace, a chat list beside a conversation, and fills the width from
the left like the task list. A workspace has no page width. This is the rule
that covers Ask: a screen with one column is centered at a tier width, and a
screen with two panes fills the space.

### Breakpoints

Two, written as the conditions already used most:

- phone: `(max-width: 767px)`
- wide: `(min-width: 1024px)`

`(min-width: 768px)` and `(max-width: 1023px)` are the complements of those two
and stay valid. The `(width <= 640px)` in `MilestoneRow.module.css` moves to
the phone condition, so the row folds between 641px and 767px as well.

### Smaller fixes

- `--font-mono` is always read as `var(--font-mono)`. It is defined on `:root`,
  so the fallback in `UpdaterSection`, `ScheduleRow` and `MessageBox` is dead
  and goes.
- Motion tokens are left out. There is no `transition` in the CSS today, so
  there is nothing to align.

## Guard against drift

A Vitest test, `web/src/styles/tokens.test.ts`, reads the CSS Modules and counts
literals the tokens replace: `border-radius`, `gap`, `padding`, `margin`,
`font-size`, `font-weight`, `box-shadow` and `z-index` values that are not
`var(...)` or `0`, plus `max-width` of a page container and `@media` widths
other than the two breakpoints. It fails when a count rises above the number
recorded in the test, and it prints the offending file and line. The number is
lowered in the same commit as each replacement task, and reaches zero (with a
short exception list for the literals named above) when the last task is done.

A ratchet needs no new dependency and no config in the lint pipeline, and
`make web-test` already runs it. stylelint was considered and not taken: it adds
a dependency and a config for one rule family, and it cannot compare against a
shrinking baseline without extra code.

## How the owner uses it

There is no new screen, command or setting. The owner sees the change as screens
that line up. After the last task they should see:

- the left edge of Settings, Preferences, Schedules, Labels, Milestones,
  Branches and Refine at only two positions, one for forms and one for lists
- the same button and input height in a row, on desktop and on a phone
- one touch size on a phone
- section headings of one size and weight on all screens

Visible changes by design: Settings and Preferences are 640px wide, their
section headings are 14px, some 700 weights become 600, and a few controls move
by up to 2px to the nearest height step. Nothing else should move. If a screen
looks different beyond that, it is a bug in a replacement task.

## Order of work

Replace by property, not by screen, so each pull request is checked with one
rule and can be reviewed by reading the table. The plan
(`docs/superpowers/plans/2026-12-01-fuda-design-tokens.md`) lists the tasks.

## Out of scope

- A new look (accent color, typeface, ID and priority style).
- Merging duplicated button rules into one component.
- Undefined variables (`--muted`, `--success`, `--warning-bg`), which are
  fixed on their own.
- Motion and transitions.
