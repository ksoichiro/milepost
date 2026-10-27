import { expect, expectHeaderPinned, openProject, rows, selectedRow, test } from "./fixtures";

test("detail: edit the body, copy IDs, create a task at the top of the group", async ({
  page,
  context,
}, testInfo) => {
  // Unique per attempt: the database keeps what an earlier attempt created.
  const title = `Created by the end-to-end flow ${Date.now()}-${testInfo.retry}`;
  await context.grantPermissions(["clipboard-read", "clipboard-write"]);
  await openProject(page);

  await page.keyboard.press("j");
  await page.keyboard.press("Enter");
  await expect(page).toHaveURL(/\/tasks\//);
  const id = /\/tasks\/([^/?]+)/.exec(page.url())?.[1];
  expect(id).toBeTruthy();

  const body = page.getByRole("textbox", { name: "Body", exact: true });
  await body.fill("Written by the end-to-end flow.");
  await expect(page.getByText("Saved", { exact: true })).toBeVisible();

  // Typing in the body must not trigger shortcuts; leave the field first.
  await page.getByRole("heading", { name: "Description" }).click();
  await page.keyboard.press("y");
  await expect.poll(() => page.evaluate(() => navigator.clipboard.readText())).toMatch(/^MOD-\d+$/);

  await page.keyboard.press("Shift+Y");
  await expect.poll(() => page.evaluate(() => navigator.clipboard.readText())).toMatch(/MOD-\d+/);
  expect(await page.evaluate(() => navigator.clipboard.readText())).not.toMatch(/^MOD-\d+$/);

  // "c" creates in the selected row's group, above its other rows.
  await page.keyboard.press("c");
  const input = page.getByRole("textbox", { name: /^New task in / });
  await expect(input).toBeVisible();
  await input.fill(title);
  await input.press("Enter");
  await expect(input).toBeHidden();

  const created = rows(page).filter({ hasText: title });
  await expect(created).toHaveCount(1);
  const group = page.getByRole("group").filter({ has: created });
  await expect(group.getByRole("option").first()).toContainText(title);
});

test("detail: the header stays in view while the detail scrolls", async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 480 });
  await openProject(page);
  await page.keyboard.press("j");
  await page.keyboard.press("Enter");
  await expect(page).toHaveURL(/\/tasks\//);

  await expectHeaderPinned(page, 0);
});

test("detail: opening and closing a task leaves the list where it was scrolled", async ({
  page,
}) => {
  await page.setViewportSize({ width: 1280, height: 480 });
  await openProject(page);
  const list = page.getByRole("region", { name: "Task list" });

  // Short of the bottom, where the list could not keep its rows in place
  // should it get shorter.
  await list.evaluate((el) => {
    el.scrollTop = el.scrollHeight - el.clientHeight - 150;
  });
  await expect.poll(() => list.evaluate((el) => el.scrollTop)).toBeGreaterThan(100);

  // A row already in view, so clicking it does not scroll the list.
  const box = await list.boundingBox();
  expect(box).not.toBeNull();
  await page.mouse.click(box!.x + 80, box!.y + box!.height - 40);
  // Compared on screen rather than by scrollTop: the toolbar above the rows
  // may wrap differently as the list narrows and widens (it does on Linux),
  // and the browser's scroll anchoring then shifts scrollTop to keep the rows
  // where they were.
  const rowTop = async () => (await selectedRow(page).boundingBox())!.y;
  const before = await rowTop();

  await page.keyboard.press("Enter");
  await expect(page).toHaveURL(/\/tasks\//);
  await expect(page.getByRole("textbox", { name: "Task title" })).toBeVisible();
  expect(await rowTop()).toBeCloseTo(before, 0);
  expect(await page.evaluate(() => window.scrollY)).toBe(0);

  await page.keyboard.press("Escape");
  await expect(page).not.toHaveURL(/\/tasks\//);
  expect(await rowTop()).toBeCloseTo(before, 0);
});
