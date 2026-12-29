import { expect, test } from "./fixtures";

test("preferences: exported settings come back after the browser storage is cleared", async ({
  page,
}, testInfo) => {
  await page.goto("/preferences");
  await page.getByLabel("Actor name").fill("exporter");
  await page.getByRole("radio", { name: "Dark" }).check();

  const downloading = page.waitForEvent("download");
  await page.getByRole("button", { name: "Export settings" }).click();
  const download = await downloading;
  expect(download.suggestedFilename()).toMatch(/^milepost-preferences-.*\.json$/);
  const path = testInfo.outputPath("settings.json");
  await download.saveAs(path);

  await page.evaluate(() => localStorage.clear());
  await page.reload();
  await expect(page.getByLabel("Actor name")).toHaveValue("owner");

  const choosing = page.waitForEvent("filechooser");
  await page.getByRole("button", { name: "Import settings" }).click();
  await (await choosing).setFiles(path);

  await expect(page.getByText("Settings imported from settings.json.")).toBeVisible();
  await expect(page.getByLabel("Actor name")).toHaveValue("exporter");
  await expect(page.locator("html")).toHaveAttribute("data-theme", "dark");
});

test("preferences: a section opened by its URL stays at the top while the settings load", async ({
  page,
}) => {
  // Late settings make the sections above grow after the first scroll.
  await page.route("**/api/v1/settings", async (route) => {
    await new Promise((resolve) => setTimeout(resolve, 1000));
    await route.continue();
  });
  const top = () =>
    page.locator("#work-kinds").evaluate((section) => section.getBoundingClientRect().top);
  const loaded = page.waitForResponse("**/api/v1/settings");

  await page.goto("/preferences#work-kinds");
  await loaded;
  await expect(page.getByLabel("Claude Code refine model")).toBeEnabled();

  await expect.poll(async () => Math.abs(await top())).toBeLessThan(80);
});
