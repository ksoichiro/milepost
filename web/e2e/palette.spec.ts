import type { Page } from "@playwright/test";
import { expect, test } from "./fixtures";

const bgOf = (page: Page) =>
  page.evaluate(() => getComputedStyle(document.documentElement).getPropertyValue("--bg").trim());

test("palette: a choice recolors the page and survives a reload", async ({ page }) => {
  await page.emulateMedia({ colorScheme: "dark" });
  await page.goto("/preferences");

  await page.getByLabel("Palette").selectOption("gruvbox");
  await expect(page.locator("html")).toHaveAttribute("data-palette", "gruvbox");
  expect(await bgOf(page)).toBe("#282828");

  // "System" follows the OS: the light variant once the OS turns light.
  await page.emulateMedia({ colorScheme: "light" });
  await expect.poll(() => bgOf(page)).toBe("#fbf1c7");

  // Applied before the first render: right after load the palette is there.
  await page.reload({ waitUntil: "domcontentloaded" });
  await expect(page.locator("html")).toHaveAttribute("data-palette", "gruvbox");
  expect(await bgOf(page)).toBe("#fbf1c7");
});
