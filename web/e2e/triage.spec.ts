import { expect, openProject, rows, test } from "./fixtures";

test("triage: set priority from the keyboard on a non-P0 task, reveal finished rows", async ({
  page,
}) => {
  await openProject(page);
  const p0 = page.getByRole("group", { name: "P0" });
  await expect(p0).toBeVisible();

  // A deliberate pick: the last row of P1, so the change is visible and no
  // other flow's data matters. After a retry another P1 row is still there.
  const row = page.getByRole("group", { name: "P1" }).getByRole("option").last();
  const taskId = await row.getAttribute("data-task-id");
  expect(taskId).toBeTruthy();
  const target = page.locator(`[role="option"][data-task-id="${taskId}"]`);
  await expect(p0.locator(`[data-task-id="${taskId}"]`)).toHaveCount(0);

  // A click selects the row without opening the detail on a wide screen.
  await target.click();
  await expect(target).toHaveAttribute("aria-selected", "true");

  // "p" opens the priority popover on the selected row, "0" picks P0.
  await page.keyboard.press("p");
  await page.keyboard.press("0");

  await expect(p0.locator(`[data-task-id="${taskId}"]`)).toHaveCount(1);
  await expect(target).toHaveAttribute("aria-selected", "true");

  const before = await rows(page).count();
  await page.keyboard.press("h");
  await expect(page).toHaveURL(/done=true/);
  await expect(rows(page)).not.toHaveCount(before);
  await expect(page.locator('[role="option"][data-finished]').first()).toBeVisible();
});
