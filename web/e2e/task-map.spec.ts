import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { expect, test } from "./fixtures";

function serverUrl(): string {
  return (
    process.env.MILEPOST_E2E_URL ??
    readFileSync(resolve(import.meta.dirname, "../test-results/e2e-url.txt"), "utf8")
  );
}

test("task map: children of other projects show as one tree under the parent", async ({
  page,
  request,
}, testInfo) => {
  const stamp = `${Date.now()}-${testInfo.retry}`;
  const create = async (prefix: string, title: string, parent?: string) => {
    const response = await request.post(`${serverUrl()}/api/v1/projects/${prefix}/tasks`, {
      headers: { "X-Milepost-Actor": "e2e" },
      data: parent ? { title, parent } : { title },
    });
    expect(response.ok()).toBeTruthy();
    return (await response.json()).display_id as string;
  };
  const root = await create("MOD", `undertaking ${stamp}`);
  const impl = await create("TOYS", `toy impl ${stamp}`, root);
  const detail = await create("MOD", `detail ${stamp}`, impl);

  await page.goto(`/p/MOD/tasks/${root}`);
  const children = page.getByRole("region", { name: "Children" });
  const items = children.getByRole("listitem");
  await expect(items).toHaveCount(2);
  await expect(items.nth(0)).toContainText(impl);
  await expect(items.nth(1)).toContainText(detail);

  await children.getByRole("button", { name: new RegExp(`${impl}.*toy impl`) }).click();
  await expect(page).toHaveURL(new RegExp(`/p/TOYS/tasks/${impl}`));
  await expect(page.getByRole("textbox", { name: "Task title" })).toHaveValue(`toy impl ${stamp}`);
});

test("task map: the summary of an item shows on its row", async ({ page, request }, testInfo) => {
  const stamp = `${Date.now()}-${testInfo.retry}`;
  const headers = { "X-Milepost-Actor": "e2e" };
  const root = await request.post(`${serverUrl()}/api/v1/projects/MOD/tasks`, {
    headers,
    data: { title: `undertaking ${stamp}` },
  });
  expect(root.ok()).toBeTruthy();
  const rootId = (await root.json()).display_id as string;
  const item = await request.post(`${serverUrl()}/api/v1/projects/MOD/tasks`, {
    headers,
    data: { title: `question ${stamp}`, parent: rootId },
  });
  expect(item.ok()).toBeTruthy();
  const itemId = (await item.json()).display_id as string;

  // The summary is written in the item's own detail and read on the map.
  await page.goto(`/p/MOD/tasks/${itemId}`);
  const summary = page.getByRole("textbox", { name: "Summary" });
  await summary.fill(`asked the API team ${stamp}`);
  await summary.press("Enter");
  await expect
    .poll(async () => {
      const res = await request.get(`${serverUrl()}/api/v1/tasks/${itemId}`);
      return (await res.json()).summary as string;
    })
    .toBe(`asked the API team ${stamp}`);

  await page.goto(`/p/MOD/tasks/${rootId}`);
  const row = page.getByRole("region", { name: "Children" }).getByRole("listitem");
  await expect(row).toContainText(`asked the API team ${stamp}`);
});
