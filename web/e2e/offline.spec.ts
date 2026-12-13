import type { APIRequestContext } from "@playwright/test";
import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { expect, test } from "./fixtures";

function serverUrl(): string {
  return (
    process.env.MILEPOST_E2E_URL ??
    readFileSync(resolve(import.meta.dirname, "../test-results/e2e-url.txt"), "utf8")
  );
}

async function createTask(request: APIRequestContext, title: string): Promise<string> {
  const response = await request.post(`${serverUrl()}/api/v1/projects/MOD/tasks`, {
    headers: { "X-Milepost-Actor": "e2e" },
    data: { title },
  });
  expect(response.ok()).toBeTruthy();
  return (await response.json()).display_id as string;
}

test("offline: an edit and a comment are queued, then sent when the connection returns", async ({
  page,
  context,
  request,
}, testInfo) => {
  const id = await createTask(request, `offline flow ${Date.now()}-${testInfo.retry}`);
  await page.goto(`/p/MOD/tasks/${id}`);
  await expect(page.getByRole("button", { name: /^Priority:/ })).toBeVisible();

  await context.setOffline(true);
  await expect(page.getByRole("status").filter({ hasText: "Offline" })).toBeVisible();

  await page.getByRole("button", { name: /^Priority:/ }).click();
  await page
    .getByRole("listbox", { name: "Priority" })
    .getByRole("option", { name: /^P1/ })
    .click();
  await page.getByRole("textbox", { name: "Comment" }).fill("Written without a connection");
  await page.getByRole("button", { name: "Post comment" }).click();

  const badge = page.getByRole("button", { name: "Queued changes: 2 queued" }).first();
  await expect(badge).toBeVisible();
  // The edit stays on screen while it waits.
  await expect(page.getByRole("button", { name: "Priority: P1" })).toBeVisible();

  await context.setOffline(false);
  await expect(page.getByRole("button", { name: /^Queued changes/ })).toHaveCount(0, {
    timeout: 30_000,
  });

  const task = await (await request.get(`${serverUrl()}/api/v1/tasks/${id}`)).json();
  expect(task.priority).toBe("P1");
  expect(task.comments.map((comment: { body: string }) => comment.body)).toContain(
    "Written without a connection",
  );
});
