import type { APIRequestContext } from "@playwright/test";
import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { expect, rowOf, test } from "./fixtures";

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

async function recordPullRequest(request: APIRequestContext, id: string, url: string) {
  const response = await request.post(`${serverUrl()}/api/v1/tasks/${id}/pull-requests`, {
    headers: { "X-Milepost-Actor": "e2e" },
    data: { url },
  });
  expect(response.ok()).toBeTruthy();
}

// The stub derives the GitHub status from the last digit of the number.
test("pr status: the list and the detail show what GitHub reports", async ({
  page,
  request,
}, testInfo) => {
  const id = await createTask(request, `pr status ${Date.now()}-${testInfo.retry}`);
  for (const n of [41, 42, 46]) {
    await recordPullRequest(request, id, `https://github.com/o/pr-status-e2e/pull/${n}`);
  }

  await page.goto("/p/MOD");
  const row = rowOf(page, id);
  const timeout = { timeout: 20_000 };
  await expect(row.getByRole("link", { name: "#41 ✓" })).toBeVisible(timeout);
  await expect(row.getByRole("link", { name: "#42 ✗" })).toBeVisible(timeout);
  await expect(row.getByRole("link", { name: "#46", exact: true })).toBeVisible(timeout);

  await page.goto(`/p/MOD/tasks/${id}`);
  const section = page.getByRole("region", { name: "Pull requests" });
  const merged = section.getByRole("listitem").filter({ hasText: "#46" });
  await expect(merged).toContainText("Merged", timeout);
  const passing = section.getByRole("listitem").filter({ hasText: "#41" });
  await expect(passing).toContainText("Watching, checked", timeout);
});

test("pr status: a pull request linked from the detail shows its status", async ({
  page,
  request,
}, testInfo) => {
  const id = await createTask(request, `pr add ${Date.now()}-${testInfo.retry}`);

  await page.goto(`/p/MOD/tasks/${id}`);
  const section = page.getByRole("region", { name: "Pull requests" });
  await section.getByRole("button", { name: "Add" }).click();
  await section.getByRole("textbox", { name: "Pull request URL" }).fill("https://github.com/o/r");
  await section.getByRole("button", { name: "Link" }).click();
  await expect(page.getByText(/not a pull request URL/)).toBeVisible();

  await section
    .getByRole("textbox", { name: "Pull request URL" })
    .fill("https://github.com/o/pr-add-e2e/pull/46");
  await section.getByRole("button", { name: "Link" }).click();

  await expect(section.getByRole("textbox", { name: "Pull request URL" })).toHaveCount(0);
  const merged = section.getByRole("listitem").filter({ hasText: "#46" });
  await expect(merged).toContainText("Merged", { timeout: 20_000 });
  await expect(merged).toContainText("checked");
});
