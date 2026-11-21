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

test("palette: a base16 scheme imported from a URL applies after a reload", async ({ page }) => {
  await page.emulateMedia({ colorScheme: "dark" });
  const colors = ["1d2021", "3c3836", "504945", "665c54", "bdae93", "d5c4a1", "ebdbb2", "fbf1c7"]
    .concat(["fb4934", "fe8019", "fabd2f", "b8bb26", "8ec07c", "83a598", "d3869b", "d65d0e"])
    .map((hex, index) => `  base0${index.toString(16).toUpperCase()}: "#${hex}"`);
  const url = "https://schemes.example.test/hard.yaml";
  let requests = 0;
  await page.route(url, (route) => {
    requests += 1;
    return route.fulfill({
      body: `system: "base16"\nname: "Hard"\npalette:\n${colors.join("\n")}\n`,
      headers: { "access-control-allow-origin": "*" },
    });
  });
  await page.goto("/preferences");

  await page.getByLabel("base16 scheme URL").fill(url);
  await page.getByRole("button", { name: "Import" }).click();
  await expect(page.locator("html")).toHaveAttribute("data-palette", `imported:${url}`);
  expect(await bgOf(page)).toBe("#1d2021");
  await expect(page.getByLabel("Palette", { exact: true })).toHaveValue(`imported:${url}`);

  // The colors are stored, so the reload does not fetch the scheme again.
  await page.reload({ waitUntil: "domcontentloaded" });
  await expect(page.locator("html")).toHaveAttribute("data-palette", `imported:${url}`);
  expect(await bgOf(page)).toBe("#1d2021");
  expect(requests).toBe(1);

  await page.getByRole("button", { name: "Remove Hard" }).click();
  await expect(page.locator("html")).not.toHaveAttribute("data-palette");
});
