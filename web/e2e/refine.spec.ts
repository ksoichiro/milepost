import type { APIRequestContext } from "@playwright/test";
import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { expect, test } from "./fixtures";

function serverUrl(): string {
  return (
    process.env.FUDA_E2E_URL ??
    readFileSync(resolve(import.meta.dirname, "../test-results/e2e-url.txt"), "utf8")
  );
}

// Created through the API so each flow owns its task and a retry never
// meets the state an earlier attempt left behind.
async function createTask(
  request: APIRequestContext,
  title: string,
  body: string,
): Promise<string> {
  const response = await request.post(`${serverUrl()}/api/v1/projects/MOD/tasks`, {
    headers: { "X-Fuda-Actor": "e2e" },
    data: { title, body },
  });
  expect(response.ok()).toBeTruthy();
  return (await response.json()).display_id as string;
}

test("refine: run, see the progress badge, apply the proposal", async ({
  page,
  request,
}, testInfo) => {
  const original = "time dimension crashes the game";
  const id = await createTask(request, `crash time ${Date.now()}-${testInfo.retry}`, original);
  await page.goto(`/p/MOD/tasks/${id}`);

  await page.getByRole("button", { name: "Refine", exact: true }).click();
  // The stub sleeps 1s, so the badge is there for the first polls.
  await expect(page.getByRole("button", { name: "1 refining" }).first()).toBeVisible();

  await expect(page.getByRole("heading", { name: "Refine proposal" })).toBeVisible({
    timeout: 15_000,
  });
  await page.getByRole("button", { name: "Apply", exact: true }).click();

  const title = "Crash when entering the time dimension";
  await expect(page.getByRole("textbox", { name: "Task title" })).toHaveValue(title);
  await expect(page.getByRole("option").filter({ hasText: title })).toHaveCount(1);

  // The body is a textarea until previewed. The preview folds the old body
  // into a <details> block.
  await page.getByRole("button", { name: "Preview" }).click();
  const fold = page.getByRole("group").filter({ hasText: "Original text" });
  await expect(fold).toBeVisible();
  await expect(page.getByText("<details>")).toHaveCount(0);
  await expect(page.getByText(original, { exact: true })).toBeHidden();
  await fold.getByText("Original text", { exact: true }).click();
  await expect(page.getByText(original, { exact: true })).toBeVisible();
});

test("refine: a failed run shows the failure card with Retry", async ({
  page,
  request,
}, testInfo) => {
  const id = await createTask(
    request,
    `STUB-FAIL ${Date.now()}-${testInfo.retry}`,
    "this run is made to fail",
  );
  await page.goto(`/p/MOD/tasks/${id}`);

  await page.getByRole("button", { name: "Refine", exact: true }).click();
  await expect(page.getByRole("heading", { name: "Refine failed" })).toBeVisible({
    timeout: 15_000,
  });
  await expect(page.getByRole("button", { name: "Retry" })).toBeVisible();
});
