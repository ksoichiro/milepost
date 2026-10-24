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
  // Counts are read first and compared relatively, so a retry that finds an
  // earlier attempt's completed milestone still passes.
  const complete = page.getByRole("button", { name: "Complete", exact: true });
  await expect(complete.first()).toBeVisible();
  const open = await complete.count();
  const summary = page.getByText(/^Completed \(\d+\)$/);
  const doneBefore =
    (await summary.count()) === 0 ? 0 : Number(/\d+/.exec(await summary.innerText())?.[0]);
  await complete.first().click();
  await expect(complete).toHaveCount(open - 1);
  // Completed milestones move into a collapsed section.
  await expect(summary).toHaveText(`Completed (${doneBefore + 1})`);
  await summary.click();
  await expect(page.getByRole("button", { name: "Reopen", exact: true })).toHaveCount(
    doneBefore + 1,
  );
});
