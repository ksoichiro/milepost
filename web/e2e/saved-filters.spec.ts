import { expect, openProject, test } from "./fixtures";

test("saved filters: save a query, recall it from the chip and the palette, delete it", async ({
  page,
}) => {
  await openProject(page);
  // A name no earlier attempt of a retried test can have left behind.
  const name = `e2e-${Date.now()}`;

  await page.goto("/p/MOD?q=priority%3AP0");
  await page.getByRole("button", { name: "Save filter" }).click();
  await page.getByRole("textbox", { name: "Filter name" }).fill(name);
  await page.getByRole("button", { name: "Save", exact: true }).click();
  const chip = page.getByRole("button", { name, exact: true });
  await expect(chip).toHaveAttribute("aria-pressed", "true");

  // The chip applies the query from an unfiltered list.
  await page.goto("/p/MOD");
  await page.getByRole("button", { name, exact: true }).click();
  await expect(page).toHaveURL(/q=priority%3AP0/);

  // The filter is on the server, so the palette offers it on another page.
  await page.goto("/p/MOD/labels");
  await expect(page.getByRole("heading", { name: /Labels/ })).toBeVisible();
  await page.keyboard.press("Control+k");
  const palette = page.getByRole("dialog", { name: "Command palette" });
  await palette.getByRole("combobox").fill(`>${name}`);
  await palette.getByRole("option", { name: `Filter: ${name}` }).click();
  await expect(page).toHaveURL(/q=priority%3AP0/);

  await page.getByRole("button", { name: "Edit" }).click();
  await page.getByRole("button", { name: `Delete ${name}` }).click();
  await expect(page.getByRole("button", { name, exact: true })).toHaveCount(0);
});
