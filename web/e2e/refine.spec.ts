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

// Created through the API so each flow owns its task and a retry never
// meets the state an earlier attempt left behind.
async function createTask(
  request: APIRequestContext,
  title: string,
  body: string,
  project = "MOD",
): Promise<string> {
  const response = await request.post(`${serverUrl()}/api/v1/projects/${project}/tasks`, {
    headers: { "X-Milepost-Actor": "e2e" },
    data: { title, body },
  });
  expect(response.ok()).toBeTruthy();
  return (await response.json()).display_id as string;
}

// The manual Apply flow needs auto-apply off. MOD is shared with the specs
// running in parallel, so the flow gets a project of its own. Prefixes are
// letters only (a retry or a rerun must not collide) and the same stub title
// then never meets another task's row.
async function createManualProject(request: APIRequestContext): Promise<string> {
  let prefix = "R";
  for (let i = 0; i < 6; i++) prefix += String.fromCharCode(65 + Math.floor(Math.random() * 26));
  const response = await request.post(`${serverUrl()}/api/v1/projects`, {
    headers: { "X-Milepost-Actor": "e2e" },
    data: { prefix, name: `Refine manual ${prefix}`, refine_auto_apply: false },
  });
  expect(response.ok()).toBeTruthy();
  return prefix;
}

test("refine: run, see the progress badge, apply the proposal", async ({
  page,
  request,
}, testInfo) => {
  const original = "time dimension crashes the game";
  const project = await createManualProject(request);
  const id = await createTask(
    request,
    `crash time ${Date.now()}-${testInfo.retry}`,
    original,
    project,
  );
  await page.goto(`/p/${project}/tasks/${id}`);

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

  // The body opens as a preview, which folds the old body into a <details>
  // block.
  const fold = page.getByRole("group").filter({ hasText: "Original text" });
  await expect(fold).toBeVisible();
  await expect(page.getByText("<details>")).toHaveCount(0);
  await expect(page.getByText(original, { exact: true })).toBeHidden();
  await fold.getByText("Original text", { exact: true }).click();
  await expect(page.getByText(original, { exact: true })).toBeVisible();

  // A manual Apply is reviewed like an automatic one: once the stub's
  // questions are answered, Mark reviewed ends the review.
  await expect(page.getByRole("heading", { name: "Open questions (2)" })).toBeVisible();
  await page.getByRole("textbox", { name: "Answer Minecraft version" }).fill("1.21");
  await page
    .getByRole("button", { name: "Answer", description: "Minecraft version", exact: true })
    .click();
  await page.getByRole("button", { name: "Accept" }).click();
  await page.getByRole("button", { name: "Mark reviewed" }).click();
  await expect(page.getByRole("button", { name: "Mark reviewed" })).toHaveCount(0);
});

test("refine: auto-applied result, mark reviewed", async ({ page, request }, testInfo) => {
  const id = await createTask(
    request,
    `auto crash ${Date.now()}-${testInfo.retry}`,
    "time dimension crashes the game",
  );
  await page.goto(`/p/MOD/tasks/${id}`);

  await page.getByRole("button", { name: "Refine", exact: true }).click();

  // MOD auto-applies, so the stub's title lands without pressing Apply.
  await expect(page.getByRole("textbox", { name: "Task title" })).toHaveValue(
    "Crash when entering the time dimension",
    { timeout: 15_000 },
  );
  await expect(page.getByRole("heading", { name: "Refine proposal", exact: true })).toHaveCount(0);

  // Other tasks in MOD may carry the same stub title, so the row is told apart by ID.
  const marker = page
    .getByRole("option")
    .filter({ hasText: id })
    .getByLabel("Refine waiting for review");
  await expect(marker).toBeVisible();

  // The stub leaves a blank, so the box asks for it before review is possible.
  await expect(page.getByRole("heading", { name: "Open questions (2)" })).toBeVisible();
  await page.getByRole("textbox", { name: "Answer Minecraft version" }).fill("1.21");
  await page
    .getByRole("button", { name: "Answer", description: "Minecraft version", exact: true })
    .click();
  // Only the choice question names a recommendation, so only it has Accept.
  await expect(page.getByRole("button", { name: "Accept" })).toHaveCount(1);
  await page.getByRole("button", { name: "Accept" }).click();

  await page.getByRole("button", { name: "Mark reviewed" }).click();
  await expect(page.getByRole("button", { name: "Mark reviewed" })).toHaveCount(0);
  await expect(marker).toHaveCount(0);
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
