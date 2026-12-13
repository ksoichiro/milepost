import type { APIRequestContext, Page } from "@playwright/test";
import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { expect, test } from "./fixtures";

function serverUrl(): string {
  return (
    process.env.MILEPOST_E2E_URL ??
    readFileSync(resolve(import.meta.dirname, "../test-results/e2e-url.txt"), "utf8")
  );
}

const headers = { "X-Milepost-Actor": "e2e" };

// Created through the API so each flow owns its tasks and a retry never meets
// the state an earlier attempt left behind.
async function createTask(
  request: APIRequestContext,
  title: string,
  extra: Record<string, string> = {},
): Promise<string> {
  const response = await request.post(`${serverUrl()}/api/v1/projects/MOD/tasks`, {
    headers,
    data: { title, ...extra },
  });
  expect(response.ok()).toBeTruthy();
  return (await response.json()).display_id as string;
}

async function getTask(request: APIRequestContext, id: string) {
  const response = await request.get(`${serverUrl()}/api/v1/tasks/${id}`);
  expect(response.ok()).toBeTruthy();
  return (await response.json()) as { status_name: string; priority: string };
}

// The checks are kept only for rows still in the list, so ticking before the
// filtered list has replaced the unfiltered one loses them and the bulk bar
// never shows. Wait until just the filtered rows are listed.
async function filterTo(page: Page, stamp: string, rows: number): Promise<void> {
  const filter = page.getByRole("searchbox", { name: "Filter" });
  await filter.fill(stamp);
  await filter.press("Enter");
  await expect(page.locator('[role="option"][data-task-id]')).toHaveCount(rows);
}

test("tasks: bulk status change is undone from the toast", async ({ page, request }, testInfo) => {
  const stamp = `e2e bulk ${Date.now()}-${testInfo.retry}`;
  const first = await createTask(request, `${stamp} a`);
  const second = await createTask(request, `${stamp} b`);
  const before = (await getTask(request, first)).status_name;
  expect(before).not.toBe("In Progress");

  await page.goto("/p/MOD");
  // The list is virtualized, so the filter brings the two tasks on screen.
  await filterTo(page, stamp, 2);
  for (const id of [first, second]) {
    // The box is shown on hover only, but it is a real input.
    await page.getByRole("checkbox", { name: `Select ${id}` }).click({ force: true });
  }

  const bar = page.getByRole("toolbar", { name: "Bulk edit" });
  await expect(bar.getByText("2 selected")).toBeVisible();
  await bar.getByRole("button", { name: "Status" }).click();
  await page.getByRole("option", { name: "In Progress" }).click();

  await expect.poll(async () => (await getTask(request, first)).status_name).toBe("In Progress");
  expect((await getTask(request, second)).status_name).toBe("In Progress");

  const toast = page.getByRole("status").filter({ hasText: "Updated 2 tasks" });
  await toast.getByRole("button", { name: "Undo" }).click();
  await expect.poll(async () => (await getTask(request, first)).status_name).toBe(before);
  expect((await getTask(request, second)).status_name).toBe(before);

  // The bar still offers "Clear selection", which empties the set.
  await bar.getByRole("button", { name: "Clear selection" }).click();
  await expect(bar).toHaveCount(0);
});

test("tasks: Undo is refused when the task changed elsewhere meanwhile", async ({
  page,
  request,
}, testInfo) => {
  const title = `e2e undo ${Date.now()}-${testInfo.retry}`;
  const id = await createTask(request, title, { priority: "P3" });

  await page.goto("/p/MOD");
  await page.getByRole("searchbox", { name: "Filter" }).fill(title);
  await page.getByRole("searchbox", { name: "Filter" }).press("Enter");
  const row = page.locator(`[role="option"][data-task-id]`).filter({ hasText: id });
  await row.click();
  await expect(row).toHaveAttribute("aria-selected", "true");

  // "p" opens the priority popover on the selected row, "1" picks P1.
  await page.keyboard.press("p");
  await page.keyboard.press("1");
  await expect.poll(async () => (await getTask(request, id)).priority).toBe("P1");
  const toast = page.getByRole("status").filter({ hasText: /priority/i });
  await expect(toast.getByRole("button", { name: "Undo" })).toBeVisible();

  // Another writer changes the task before Undo is pressed.
  const patched = await request.patch(`${serverUrl()}/api/v1/tasks/${id}`, {
    headers,
    data: { priority: "P2" },
  });
  expect(patched.ok()).toBeTruthy();

  await toast.getByRole("button", { name: "Undo" }).click();
  await expect(page.getByRole("alert")).toBeVisible();
  // The other writer's value stays.
  expect((await getTask(request, id)).priority).toBe("P2");
});

test("tasks: the filter box offers keys and values that the keyboard picks", async ({
  page,
  request,
}, testInfo) => {
  const stamp = `e2e suggest ${Date.now()}-${testInfo.retry}`;
  const open = await createTask(request, `${stamp} open`, { status: "In Progress" });
  const other = await createTask(request, `${stamp} other`);

  await page.goto("/p/MOD");
  const filter = page.getByRole("searchbox", { name: "Filter" });
  await filter.fill("cat");
  const list = page.getByRole("listbox", { name: "Filter suggestions" });
  await expect(list.getByRole("option", { name: "category:" })).toBeVisible();
  // ArrowDown highlights the first key and Enter takes it; its values follow.
  await filter.press("ArrowDown");
  await filter.press("Enter");
  await expect(list.getByRole("option", { name: "in_progress" })).toBeVisible();
  await filter.pressSequentially("in_p");
  await filter.press("ArrowDown");
  await filter.press("Enter");
  await expect(filter).toHaveValue("category:in_progress ");
  // With the list closed, Enter applies the query.
  await filter.press("Enter");

  await expect(page).toHaveURL(/category%3Ain_progress/);
  await expect(page.getByRole("option").filter({ hasText: open })).toBeVisible();
  await expect(page.getByRole("option").filter({ hasText: other })).toHaveCount(0);
});

test("tasks: bulk label rows are styled options with an arrow cursor", async ({
  page,
  request,
}, testInfo) => {
  const stamp = `e2e bulk label row ${Date.now()}-${testInfo.retry}`;
  const ids = [await createTask(request, `${stamp} a`), await createTask(request, `${stamp} b`)];
  const label = `e2e-row-${Date.now()}-${testInfo.retry}`;
  const created = await request.post(`${serverUrl()}/api/v1/projects/MOD/labels`, {
    headers,
    data: { name: label },
  });
  expect(created.ok()).toBeTruthy();

  await page.goto("/p/MOD");
  await filterTo(page, stamp, 2);
  // The bar shows from two selected tasks on.
  for (const id of ids) {
    await page.getByRole("checkbox", { name: `Select ${id}` }).click({ force: true });
  }

  const bar = page.getByRole("toolbar", { name: "Bulk edit" });
  await bar.getByRole("button", { name: "Labels" }).click();
  await page.getByRole("combobox", { name: "Filter labels" }).fill(label);
  const option = page.getByRole("listbox", { name: "Labels" }).getByRole("option", { name: label });
  await option.hover();
  await expect(option).toHaveCSS("cursor", "default");
  await expect(option).not.toHaveCSS("padding-left", "0px");
  await expect(option).not.toHaveCSS("background-color", "rgba(0, 0, 0, 0)");
});

// The slots are shared with the other flows' sessions, so this stops at the
// dialog instead of starting: the start itself is covered by the unit tests.
test("tasks: Start agents opens one dialog for the ticked tasks", async ({
  page,
  request,
}, testInfo) => {
  const stamp = `e2e bulk agents ${Date.now()}-${testInfo.retry}`;
  const first = await createTask(request, `${stamp} a`);
  const second = await createTask(request, `${stamp} b`);

  await page.goto("/p/MOD");
  await filterTo(page, stamp, 2);
  for (const id of [first, second]) {
    await page.getByRole("checkbox", { name: `Select ${id}` }).click({ force: true });
  }

  await page
    .getByRole("toolbar", { name: "Bulk edit" })
    .getByRole("button", { name: "Start agents" })
    .click();
  const dialog = page.getByRole("dialog", { name: "Start agents on 2 tasks" });
  await expect(dialog).toBeVisible();
  const list = dialog.getByRole("list", { name: "Tasks" });
  await expect(list).toContainText(first);
  await expect(list).toContainText(second);

  await dialog.getByRole("button", { name: "Cancel" }).click();
  await expect(dialog).toHaveCount(0);
});
