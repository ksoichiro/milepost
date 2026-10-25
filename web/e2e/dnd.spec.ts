import { expect, openProject, test } from "./fixtures";

test("drag: move a task into another priority group and keep it after reload", async ({ page }) => {
  await openProject(page);
  const p0 = page.getByRole("group", { name: "P0" });
  const p1 = page.getByRole("group", { name: "P1" });
  await expect(p0).toBeVisible();

  // The last row of P1 and the first row of P0, as triage.spec.ts picks them.
  const source = p1.getByRole("option").last();
  const taskId = await source.getAttribute("data-task-id");
  expect(taskId).toBeTruthy();
  const dragged = page.locator(`[role="option"][data-task-id="${taskId}"]`);
  const target = p0.getByRole("option").first();

  const from = await source.boundingBox();
  const to = await target.boundingBox();
  if (from === null || to === null) throw new Error("rows have no layout box");
  const startX = from.x + from.width / 2;
  const startY = from.y + from.height / 2;

  await source.hover();
  await page.mouse.down();
  // The first move clears the 6px activation distance before heading to the
  // target, so dnd-kit sees a drag and not a click.
  await page.mouse.move(startX, startY - 10, { steps: 3 });
  await page.mouse.move(startX, to.y + to.height / 2 - 4, { steps: 10 });
  await page.mouse.up();

  const first = p0.getByRole("option").first();
  await expect(first).toHaveAttribute("data-task-id", taskId as string);
  await expect(first.getByLabel("Priority P0")).toHaveText("P0");
  await expect(dragged).toHaveAttribute("aria-selected", "true");

  await page.reload();
  const reloaded = page.getByRole("group", { name: "P0" }).getByRole("option").first();
  await expect(reloaded).toHaveAttribute("data-task-id", taskId as string);
});
