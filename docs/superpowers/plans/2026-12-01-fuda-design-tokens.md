# Web UI Design Tokens Implementation Plan

**Goal:** Replace the literal radius, spacing, text size, control height, shadow, z-index, page width and breakpoint values in the CSS Modules with tokens, keeping the current look.

**Architecture:** `tokens.css` gets one `:root` block of theme-independent tokens. Each task replaces one property across all CSS Modules using the mapping table in the spec. A Vitest guard counts the remaining literals and its recorded numbers only go down.

**Tech Stack:** CSS Modules, Vitest, Playwright (screenshots for the check).

**Spec:** `docs/superpowers/specs/2026-12-01-fuda-design-tokens-design.md`

## Work

One commit per task. A task changes values by the spec's table and nothing else.

- [x] Add the theme-independent tokens (radius, space, text, weight, control, shadow, z, page width) and the breakpoint comment to `tokens.css`. Write `web/src/styles/tokens.test.ts` with the current counts as its ceilings, and see it pass.
- [ ] Replace `border-radius` values. Lower the ceiling to zero for radius.
- [ ] Replace `gap`, `padding` and `margin` values. List the dimension literals that stay (icon columns, indents) in the test's exception list. Lower the ceiling.
- [ ] Replace `font-size` and `font-weight` values, including the fixed and `em` ones named in the spec, and make the screen titles and section headings follow the heading rule. Update the headings of Settings, Preferences and Schedules.
- [ ] Replace control heights (button, input, `min-height` under `pointer: coarse`) with the `--control-*` tokens.
- [ ] Replace the three `box-shadow` values with `--shadow-popover` and `--shadow-bar-up`.
- [ ] Replace `z-index` values with the `--z-*` layers. Open a dialog with a select inside, a toast, the project menu and the offline badge to confirm the order did not change.
- [ ] Set the page width tiers: `--page-form` on Settings and Preferences, `--page-list` on Milestones, Labels, Schedules, Branches and Refine. Check that the Settings rows with a button still fit on one line at 640px, and widen the form tier if they do not (change the spec in the same commit). Keep Ask as a workspace.
- [ ] Move the `@media` widths to the two breakpoints (`MilestoneRow.module.css` first) and drop the `--font-mono` fallbacks. Add the breakpoint check to the guard.
- [ ] Update `docs/web-ui.md` where it states a width, size or layout that changed (Settings, Preferences and the shared page layout). Add a short "Design tokens" note for contributors that says to pick a step and not a value, and points to the spec.
- [ ] Take before and after screenshots of Tasks, a task detail, Settings, Preferences, Schedules, Refine and Ask at desktop and phone width, light and dark. Compare and list each visible difference in the pull request.
- [ ] Run `make ci` and `make web-e2e`, and review the complete diff. Confirm the guard's ceilings are zero apart from the listed exceptions.

## Notes

- Do not change a value the table does not map. Ask the owner when a literal has no row.
- A task is done when the guard counts for its property are zero. The ceilings in the test are the only record of progress, so do not tick a box while the number is above zero.
- Tasks can be split across several pull requests by property. Merge order does not matter because each rewrites different declarations, but conflicts in the same file are likely, so rebase before each.
