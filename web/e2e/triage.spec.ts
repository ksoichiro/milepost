import { expect, openProject, rows, selectedDisplayId, selectedRow, test } from "./fixtures";

test("triage: land on MOD, set priority from the keyboard, reveal finished rows", async ({
  page,
}) => {
  await openProject(page);
  await expect(page.getByRole("group", { name: "P0" })).toBeVisible();

  await page.keyboard.press("j");
  await page.keyboard.press("j");
  await expect(selectedRow(page)).toHaveCount(1);
  const id = await selectedDisplayId(page);

  // "p" opens the priority popover on the selected row, "0" picks P0.
  await page.keyboard.press("p");
  await page.keyboard.press("0");

  const p0 = page.getByRole("group", { name: "P0" });
  await expect(p0.getByRole("option").filter({ hasText: id })).toHaveCount(1);
  await expect(selectedRow(page)).toContainText(id);

  const before = await rows(page).count();
  await page.keyboard.press("h");
  await expect(page).toHaveURL(/done=true/);
  await expect(rows(page)).not.toHaveCount(before);
  await expect(page.locator('[role="option"][data-finished]').first()).toBeVisible();
});
