import { expect, expectHeaderPinned, openBodyEditor, openProject, rows, test } from "./fixtures";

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

  const body = await openBodyEditor(page);
  await body.fill("Written by the end-to-end flow.");
  await expect(page.getByText("Saved", { exact: true })).toBeVisible();

  // Typing in the body must not trigger shortcuts; leave the field first.
  await page.getByRole("heading", { name: "Description" }).click();
  await page.keyboard.press("y");
  await expect.poll(() => page.evaluate(() => navigator.clipboard.readText())).toMatch(/^MOD-\d+$/);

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

test("detail: the header stays in view on a tablet", async ({ page }) => {
  await page.setViewportSize({ width: 800, height: 600 });
  await openProject(page);
  await page.keyboard.press("j");
  await page.keyboard.press("Enter");
  await expect(page).toHaveURL(/\/tasks\//);
  await expectHeaderPinned(page, 0);
});

test("detail: the header stays in view in full screen", async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 480 });
  await openProject(page);
  await page.keyboard.press("j");
  await page.keyboard.press("Enter");
  await page.getByRole("button", { name: "Full screen" }).click();
  await expectHeaderPinned(page, 0);
});

test("detail: the list toolbar stays on one line beside the detail", async ({ page }) => {
  // Narrow enough that the filter, the grouping and the toggle cannot fit
  // side by side in the list column once the detail is open, on any font.
  await page.setViewportSize({ width: 1100, height: 600 });
  await openProject(page);
  const filter = page.getByRole("searchbox", { name: "Filter" });
  const grouping = page.getByRole("group", { name: "Group by" });
  const firstRow = rows(page).first();
  const rowTop = async () => (await firstRow.boundingBox())!.y;
  const before = await rowTop();

  await page.keyboard.press("j");
  await page.keyboard.press("Enter");
  await expect(page).toHaveURL(/\/tasks\//);
  await expect(page.getByRole("textbox", { name: "Task title" })).toBeVisible();

  expect((await grouping.boundingBox())!.y).toBeLessThan(
    (await filter.boundingBox())!.y + (await filter.boundingBox())!.height,
  );
  expect(await rowTop()).toBe(before);
});

test("detail: opening and closing a task leaves the list where it was scrolled", async ({
  page,
}) => {
  // Wide enough that the toolbar above the rows stays on one line beside the
  // detail. Where it wraps (Linux fonts at 1280px), opening the detail pushes
  // the rows down by a line, which is not what this checks.
  await page.setViewportSize({ width: 1600, height: 480 });
  await openProject(page);
  const list = page.getByRole("region", { name: "Task list" });
  const listScroll = () => list.evaluate((el) => el.scrollTop);

  await list.evaluate((el) => {
    el.scrollTop = el.scrollHeight;
  });
  await expect.poll(listScroll).toBeGreaterThan(100);
  const before = await listScroll();

  // A row already in view, so clicking it does not scroll the list.
  const box = await list.boundingBox();
  expect(box).not.toBeNull();
  await page.mouse.click(box!.x + 80, box!.y + box!.height - 40);
  await page.keyboard.press("Enter");
  await expect(page).toHaveURL(/\/tasks\//);
  await expect(page.getByRole("textbox", { name: "Task title" })).toBeVisible();
  expect(await listScroll()).toBe(before);
  expect(await page.evaluate(() => window.scrollY)).toBe(0);

  await page.keyboard.press("Escape");
  await expect(page).not.toHaveURL(/\/tasks\//);
  expect(await listScroll()).toBe(before);
});

test("detail: full screen hides the list from the header button and the f key", async ({
  page,
}) => {
  await page.setViewportSize({ width: 1280, height: 700 });
  await openProject(page);
  await page.keyboard.press("j");
  await page.keyboard.press("Enter");
  await expect(page).toHaveURL(/\/tasks\//);
  const list = page.getByRole("listbox", { name: "Tasks" });
  const toggle = page.getByRole("button", { name: "Full screen" });
  await expect(list).toBeVisible();

  await toggle.click();
  await expect(list).toHaveCount(0);
  await expect(toggle).toHaveAttribute("aria-pressed", "true");

  // Still full screen on the next task, and f turns it off again.
  await page.keyboard.press("j");
  await expect(list).toHaveCount(0);
  await page.keyboard.press("f");
  await expect(list).toBeVisible();
  await expect(toggle).toHaveAttribute("aria-pressed", "false");
});

test("detail: the description renders Markdown where it is edited and saves the source as typed", async ({
  page,
}) => {
  await openProject(page);
  await page.keyboard.press("j");
  await page.keyboard.press("Enter");
  await expect(page).toHaveURL(/\/tasks\//);
  const id = /\/tasks\/([^/?]+)/.exec(page.url())?.[1];

  // The stamp makes the text differ from what an earlier attempt saved.
  const source = `# Live ${Date.now()}\n\nSome __bold__ and *slanted*  \n- [ ] open item\n\n\`\`\`go\nfunc main() {}\n\`\`\``;
  const body = await openBodyEditor(page);
  await body.fill(source);
  await expect(page.getByText("Saved", { exact: true })).toBeVisible();
  await page.getByRole("heading", { name: "Description" }).click();

  // Away from the cursor, markers are hidden and the text is styled.
  await expect(body.locator(".cm-md-h1")).toContainText("Live");
  await expect(body.locator(".cm-md-h1")).not.toContainText("#");
  await expect(body.locator(".cm-md-strong")).toHaveText("bold");
  await expect(body.getByRole("checkbox", { name: "Open item" })).toBeVisible();
  await expect(body.locator("pre code")).toContainText("func main() {}");

  // The source view shows the plain Markdown.
  await page.getByRole("button", { name: "Source" }).click();
  await expect(body).toContainText("__bold__");
  await page.getByRole("button", { name: "Source" }).click();

  const saved = await page.request.get(new URL(`/api/v1/tasks/${id}`, page.url()).href);
  expect(((await saved.json()) as { body: string }).body).toBe(source);
});
