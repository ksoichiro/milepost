import { expect, openProject, test } from "./fixtures";

test("settings: reorder a status and complete a milestone", async ({ page }) => {
  await openProject(page);

  // Status order drives the group order of the status grouping.
  await page.goto("/p/MOD?group=status");
  const headers = page.locator("[data-group]");
  await expect(headers.first()).toBeVisible();
  const before = await headers.allInnerTexts();
  expect(before.length).toBeGreaterThan(1);

  await page.goto("/p/MOD/settings");
  const statuses = page.getByRole("list", { name: "Statuses" });
  await expect(statuses).toBeVisible();
  const items = statuses.getByRole("listitem");
  const firstName = await items.first().getByLabel("Name").inputValue();
  await items.first().getByRole("button", { name: "Move down" }).click();
  await expect(items.nth(1).getByLabel("Name")).toHaveValue(firstName);

  await page.goto("/p/MOD?group=status");
  await expect(headers.first()).toBeVisible();
  const after = await headers.allInnerTexts();
  expect(after).not.toEqual(before);

  await page.goto("/p/MOD/milestones");
  const complete = page.getByRole("button", { name: "Complete" });
  const open = await complete.count();
  expect(open).toBeGreaterThan(0);
  await complete.first().click();
  await expect(page.getByRole("button", { name: "Complete" })).toHaveCount(open - 1);
  // Completed milestones move into a collapsed section.
  await page.getByText("Completed (1)").click();
  await expect(page.getByRole("button", { name: "Reopen" })).toHaveCount(1);
});
