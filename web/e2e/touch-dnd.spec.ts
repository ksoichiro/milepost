import { devices, type Locator, type Page } from "@playwright/test";
import { expect, openProject, test } from "./fixtures";
import { touchscreen, type Point } from "./touch";

// The owner's phone is an Android one, which this preset stands for.
test.use({ ...devices["Pixel 7"] });

test.beforeEach(async ({ page }) => {
  await page.goto("/");
  // Without a coarse pointer the app shows no grips and the flows below would
  // test the mouse path; stop instead of falling back to it.
  expect(await page.evaluate(() => matchMedia("(pointer: coarse)").matches)).toBe(true);
});

function grip(row: Locator): Locator {
  return row.locator('[data-drag-handle="true"]');
}

async function center(target: Locator): Promise<Point> {
  const box = await target.boundingBox();
  if (box === null) throw new Error("no layout box");
  return { x: box.x + box.width / 2, y: box.y + box.height / 2 };
}

// How far the page and every scrolled element are scrolled, so the check does
// not depend on which element the phone layout scrolls.
function scrolled(page: Page): Promise<number> {
  return page.evaluate(() => {
    let total = window.scrollY;
    for (const el of document.querySelectorAll("*")) total += el.scrollTop;
    return total;
  });
}

test("touch: drag a task by its grip within a group and keep it after reload", async ({ page }) => {
  await openProject(page);
  const p2 = page.getByRole("group", { name: "P2" });
  // Earlier flows may have finished tasks in P2, which sort below the open
  // ones and cannot be dropped among them; the first two open rows can.
  const open = p2.locator('[role="option"]:not([data-finished])');
  const source = open.nth(1);
  const taskId = await source.getAttribute("data-task-id");
  expect(taskId).toBeTruthy();
  const target = open.first();
  await target.scrollIntoViewIfNeeded();
  // The source is the row below the target; scrolling only to the target can
  // leave it under the bottom edge of the screen, out of reach of the finger.
  await source.scrollIntoViewIfNeeded();

  const finger = await touchscreen(page);
  const start = await center(grip(source));
  const to = await center(target);
  await finger.down(start);
  // The first move clears the activation distance before heading up.
  await finger.move({ x: start.x, y: start.y - 10 }, 3);
  await finger.move({ x: start.x, y: to.y - 4 }, 10);
  // The overlay that follows the finger shows the whole task, not a box the
  // size of the grip that started the drag.
  const overlay = await page.locator("[class*=_overlay_]").boundingBox();
  const row = await target.boundingBox();
  expect(overlay?.width ?? 0).toBeGreaterThan((row?.width ?? 0) / 2);
  const moved = page.waitForResponse(
    (r) => r.request().method() === "POST" && r.url().includes("/move") && r.ok(),
  );
  await finger.up();
  await moved;

  await expect(p2.getByRole("option").first()).toHaveAttribute("data-task-id", taskId as string);
  await page.reload();
  await expect(page.getByRole("group", { name: "P2" }).getByRole("option").first()).toHaveAttribute(
    "data-task-id",
    taskId as string,
  );
});

test("touch: a swipe on a row's text scrolls and does not drag", async ({ page }) => {
  await openProject(page);
  const writes: string[] = [];
  page.on("request", (request) => {
    if (request.method() !== "GET") writes.push(`${request.method()} ${request.url()}`);
  });
  const before = await scrolled(page);

  const finger = await touchscreen(page);
  const title = page.getByRole("option").first().locator("[class*=title]").first();
  const start = await center(title);
  await finger.down(start);
  await finger.move({ x: start.x, y: start.y - 300 }, 10);
  await expect(page.locator("[data-dragging]")).toHaveCount(0);
  await finger.up();

  await expect.poll(() => scrolled(page)).toBeGreaterThan(before);
  expect(writes).toEqual([]);
});

test("touch: drag past the visible edge scrolls and drops where the line is", async ({ page }) => {
  await openProject(page);
  const source = page.getByRole("group", { name: "P0" }).getByRole("option").first();
  const taskId = await source.getAttribute("data-task-id");
  expect(taskId).toBeTruthy();
  const p3 = page.getByRole("group", { name: "P3" });
  const target = p3.getByRole("option").first();
  await expect(target).not.toBeInViewport();

  const finger = await touchscreen(page);
  const start = await center(grip(source));
  const viewport = page.viewportSize();
  if (viewport === null) throw new Error("no viewport");
  const edge = { x: start.x, y: viewport.height - 10 };
  await finger.down(start);
  await finger.move({ x: start.x, y: start.y + 10 }, 3);
  await finger.move(edge, 10);
  // Auto-scroll runs while the finger is held near the edge; small moves keep
  // dnd-kit measuring as it would under a real, slightly shaking finger.
  await expect
    .poll(
      async () => {
        await finger.move({ x: edge.x, y: edge.y - 1 });
        await finger.move(edge);
        const box = await target.boundingBox();
        return box !== null && box.y > 0 && box.y + box.height < viewport.height - 40;
      },
      { timeout: 10_000, intervals: [50] },
    )
    .toBe(true);
  // Let the auto-scroll come to rest before aiming, by leaving the edge.
  const middle = { x: edge.x, y: viewport.height / 2 };
  await finger.move(middle, 5);
  const to = await center(target);
  await finger.move({ x: start.x, y: to.y - 4 }, 5);
  const patched = page.waitForResponse(
    (r) => r.request().method() === "PATCH" && r.url().includes("/api/v1/tasks/") && r.ok(),
  );
  await finger.up();
  await patched;

  const first = p3.getByRole("option").first();
  await expect(first).toHaveAttribute("data-task-id", taskId as string);
  await expect(first.getByLabel("Priority P3")).toHaveText("P3");
  // The page stays where the task was dropped instead of jumping back to
  // where the drag started, so the moved task is still on screen.
  await expect(page.locator("[class*=_overlay_]")).toHaveCount(0);
  await expect(first).toBeInViewport();
});

test("touch: drag a status by its grip", async ({ page }) => {
  await page.goto("/p/MOD/settings");
  const statuses = page.getByRole("list", { name: "Statuses" });
  const items = statuses.getByRole("listitem");
  await expect(items.first()).toBeVisible();
  const lastName = await items.last().getByLabel("Name").inputValue();
  // The list starts near the bottom of the phone screen, and a touch outside
  // the viewport never reaches the page, so bring the last row into view.
  await items.last().scrollIntoViewIfNeeded();

  const finger = await touchscreen(page);
  const start = await center(grip(items.last()));
  const to = await center(items.first());
  await finger.down(start);
  await finger.move({ x: start.x, y: start.y - 10 }, 3);
  await finger.move({ x: start.x, y: to.y - 4 }, 10);
  const moved = page.waitForResponse(
    (r) => r.request().method() === "POST" && r.url().includes("/move") && r.ok(),
  );
  await finger.up();
  await moved;

  await expect(items.first().getByLabel("Name")).toHaveValue(lastName);
  await page.reload();
  await expect(
    page.getByRole("list", { name: "Statuses" }).getByRole("listitem").first().getByLabel("Name"),
  ).toHaveValue(lastName);
});
