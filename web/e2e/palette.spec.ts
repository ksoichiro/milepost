import type { Page } from "@playwright/test";
import { expect, test } from "./fixtures";

const bgOf = (page: Page) =>
  page.evaluate(() => getComputedStyle(document.documentElement).getPropertyValue("--bg").trim());

async function choosePalette(page: Page, value: string) {
  await page.getByRole("combobox", { name: "Palette" }).click();
  await page.locator(`[role=option][data-value="${value}"]`).click();
}

test("palette: a choice recolors the page and survives a reload", async ({ page }) => {
  await page.emulateMedia({ colorScheme: "dark" });
  await page.goto("/preferences");

  await choosePalette(page, "gruvbox");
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

test("palette: a flavor switches to its theme's light variant with the OS", async ({ page }) => {
  await page.emulateMedia({ colorScheme: "dark" });
  await page.goto("/preferences");

  await choosePalette(page, "catppuccin-macchiato");
  await expect(page.locator("html")).toHaveAttribute("data-palette", "catppuccin-macchiato");
  expect(await bgOf(page)).toBe("#24273a");

  // Latte, the light flavor of Catppuccin, not the default light colors.
  await page.emulateMedia({ colorScheme: "light" });
  await expect.poll(() => bgOf(page)).toBe("#eff1f5");

  await page.reload({ waitUntil: "domcontentloaded" });
  await expect(page.locator("html")).toHaveAttribute("data-palette", "catppuccin-macchiato");
  expect(await bgOf(page)).toBe("#eff1f5");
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
  await page.getByRole("button", { name: "Import", exact: true }).click();
  await expect(page.locator("html")).toHaveAttribute("data-palette", `imported:${url}`);
  expect(await bgOf(page)).toBe("#1d2021");
  await expect(page.getByRole("combobox", { name: "Palette" })).toHaveAttribute(
    "data-value",
    `imported:${url}`,
  );

  // The colors are stored, so the reload does not fetch the scheme again.
  await page.reload({ waitUntil: "domcontentloaded" });
  await expect(page.locator("html")).toHaveAttribute("data-palette", `imported:${url}`);
  expect(await bgOf(page)).toBe("#1d2021");
  expect(requests).toBe(1);

  await page.getByText("Imported palettes (1)").click();
  await page.getByRole("button", { name: "Remove Hard" }).click();
  await expect(page.locator("html")).not.toHaveAttribute("data-palette");
});

test("palette: a scheme picked from the tinted-theming list is imported", async ({ page }) => {
  await page.emulateMedia({ colorScheme: "dark" });
  const colors = ["2e3440", "3b4252", "434c5e", "4c566a", "d8dee9", "e5e9f0", "eceff4", "8fbcbb"]
    .concat(["bf616a", "d08770", "ebcb8b", "a3be8c", "88c0d0", "81a1c1", "b48ead", "5e81ac"])
    .map((hex, index) => `  base0${index.toString(16).toUpperCase()}: "#${hex}"`);
  const cors = { "access-control-allow-origin": "*" };
  let listRequests = 0;
  await page.route("https://api.github.com/repos/tinted-theming/schemes/contents/**", (route) => {
    listRequests += 1;
    const dir = route.request().url().includes("/base24") ? "base24" : "base16";
    const names = dir === "base16" ? ["gruvbox-dark-hard", "nord"] : ["nord"];
    return route.fulfill({
      json: names.map((name) => ({ name: `${name}.yaml`, type: "file", path: `${dir}/${name}` })),
      headers: cors,
    });
  });
  const raw = "https://raw.githubusercontent.com/tinted-theming/schemes/spec-0.11/base16/nord.yaml";
  // Every file, so the swatches of the other entries stay off the network too.
  await page.route("https://raw.githubusercontent.com/**", (route) =>
    route.fulfill({
      body: `system: "base16"\nname: "Nord"\npalette:\n${colors.join("\n")}\n`,
      headers: cors,
    }),
  );
  await page.goto("/preferences");

  await page.getByRole("button", { name: "Browse tinted-theming schemes" }).click();
  await page.getByLabel("Search schemes").fill("nor");
  const list = page.getByRole("list", { name: "Schemes" });
  await expect(list.getByRole("button")).toHaveCount(2);
  const nord = list.getByRole("button", { name: "nord", exact: true });
  // The swatch starts with the background color, once the entry is in view.
  await expect(nord.locator("[data-swatch] span").first()).toHaveCSS(
    "background-color",
    "rgb(46, 52, 64)",
  );
  await nord.click();

  await expect(page.locator("html")).toHaveAttribute("data-palette", `imported:${raw}`);
  expect(await bgOf(page)).toBe("#2e3440");
  await page.getByText("Imported palettes (1)").click();
  await expect(page.getByRole("list", { name: "Imported palettes" })).toContainText("Nord");
  // One request per directory, made when the list was opened.
  expect(listRequests).toBe(2);
});
