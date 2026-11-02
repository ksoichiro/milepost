# fuda fonts: plan

Spec: `docs/superpowers/specs/2026-10-24-fuda-web-design.md` (4.13, "Fonts").

- [x] Task 1: lib. `web/src/lib/fonts.ts` (`fontStack`, `applyFonts`),
  `fontSans`, `fontMono` and `fontSize` in `preferences.ts`. Tests:
  `web/src/lib/fonts.test.ts`, `web/src/lib/preferences.test.ts`.
- [x] Task 2: styles. `tokens.css` defines `--font-sans`, `--font-mono`,
  `--font-scale`; every CSS Module `font-family` reads the tokens and every
  px `font-size` becomes `calc(Npx * var(--font-scale))`.
- [x] Task 3: page. Applied in `main.tsx` and `AppLayout.tsx`; a Fonts section
  in `PreferencesScreen.tsx`. Tests: `PreferencesScreen.test.tsx`.
