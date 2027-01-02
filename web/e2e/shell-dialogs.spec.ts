import type { Page } from "@playwright/test";
import { expect, openProject, test } from "./fixtures";

// The command palette and the shortcut overlay are chunks of their own, loaded
// right after the first render.
const paletteChunk = /\/assets\/CommandPalette-[^/]+\.js$/;
const overlayChunk = /\/assets\/ShortcutOverlay-[^/]+\.js$/;

const palette = (page: Page) => page.getByRole("dialog", { name: "Command palette" });
const overlay = (page: Page) => page.getByRole("dialog", { name: "Keyboard shortcuts" });

// mod is Ctrl here on every host: the Desktop Chrome device reports Windows.
for (const { name, open, dialog, text } of [
  { name: "mod+k", open: "Control+k", dialog: palette, text: "" },
  { name: "mod+shift+k", open: "Control+Shift+k", dialog: palette, text: ">" },
  { name: "?", open: "?", dialog: overlay, text: null },
]) {
  test(`shell dialogs: the first ${name} of a page opens its dialog`, async ({ page }) => {
    await openProject(page);
    await page.keyboard.press(open);
    await expect(dialog(page)).toBeVisible();
    if (text !== null) {
      const input = dialog(page).getByRole("combobox");
      await expect(input).toBeFocused();
      await expect(input).toHaveValue(text);
    }
    await page.keyboard.press("Escape");
    await expect(dialog(page)).toHaveCount(0);
  });
}

test("shell dialogs: the Search button opens the palette and gets the focus back", async ({
  page,
}) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await openProject(page);
  const search = page.getByRole("button", { name: "Search", exact: true });
  await search.click();
  await expect(palette(page).getByRole("combobox")).toBeFocused();
  await page.keyboard.press("Escape");
  await expect(palette(page)).toHaveCount(0);
  await expect(search).toBeFocused();
});

for (const { name, chunk, open, dialog } of [
  { name: "palette", chunk: paletteChunk, open: "Control+k", dialog: palette },
  { name: "overlay", chunk: overlayChunk, open: "?", dialog: overlay },
]) {
  test(`shell dialogs: a key pressed before the ${name} has loaded is not lost`, async ({
    page,
  }) => {
    let release = () => {};
    const held = new Promise<void>((resolve) => (release = resolve));
    let requested = false;
    await page.route(chunk, async (route) => {
      requested = true;
      await held;
      await route.continue();
    });
    // The list renders while the chunk is still on its way.
    await openProject(page);
    await expect.poll(() => requested).toBe(true);
    await page.keyboard.press(open);
    await expect(dialog(page)).toHaveCount(0);

    release();
    await expect(dialog(page)).toBeVisible();
  });
}
