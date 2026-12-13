import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { expect, test } from "./fixtures";

function serverUrl(): string {
  return (
    process.env.MILEPOST_E2E_URL ??
    readFileSync(resolve(import.meta.dirname, "../test-results/e2e-url.txt"), "utf8")
  );
}

test("move to project: the task gets a new ID and the old one still opens it", async ({
  page,
  request,
}, testInfo) => {
  // Created through the API so a retry never meets a task an earlier attempt moved.
  const title = `move flow ${Date.now()}-${testInfo.retry}`;
  const response = await request.post(`${serverUrl()}/api/v1/projects/MOD/tasks`, {
    headers: { "X-Milepost-Actor": "e2e" },
    data: { title },
  });
  expect(response.ok()).toBeTruthy();
  const oldId = (await response.json()).display_id as string;

  await page.goto(`/p/MOD/tasks/${oldId}`);
  await expect(page.getByRole("textbox", { name: "Task title" })).toHaveValue(title);
  await page.getByRole("button", { name: "Move", exact: true }).click();
  const dialog = page.getByRole("dialog", { name: `Move ${oldId} to another project` });
  await dialog.getByRole("combobox", { name: "Project" }).click();
  await page.getByRole("option", { name: /TOYS/ }).click();
  await dialog.getByRole("button", { name: "Move", exact: true }).click();

  await expect(page).toHaveURL(/\/p\/TOYS\/tasks\/TOYS-\d+/);
  const newId = /\/tasks\/(TOYS-\d+)/.exec(page.url())?.[1];
  expect(newId).toBeTruthy();
  await expect(page.getByRole("textbox", { name: "Task title" })).toHaveValue(title);

  // A link with the old ID lands on the task under its new ID.
  await page.goto(`/p/MOD/tasks/${oldId}`);
  await expect(page).toHaveURL(new RegExp(`/p/TOYS/tasks/${newId}`));
  await expect(page.getByRole("textbox", { name: "Task title" })).toHaveValue(title);
});
