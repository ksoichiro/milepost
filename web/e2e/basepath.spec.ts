import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { expect, test as base } from "@playwright/test";
import { rows } from "./fixtures";

// global-setup.ts publishes the second server (MILEPOST_BASE_PATH=/pv/); the file
// is the fallback should the environment variable not reach this worker.
function baseUrl(): string {
  return (
    process.env.MILEPOST_E2E_BASE_URL ??
    readFileSync(resolve(import.meta.dirname, "../test-results/e2e-base-url.txt"), "utf8")
  );
}

const test = base.extend({
  baseURL: async ({}, provide) => {
    await provide(baseUrl());
  },
});

test("opensUnderBase", async ({ page }) => {
  await page.goto(baseUrl());
  await expect(page).toHaveURL(/\/pv\/p\/MOD/);
  await expect(rows(page).first()).toBeVisible();
  // The badge is rendered twice and CSS hides one of them.
  await expect(page.locator('[data-testid="instance-badge"]:visible').first()).toHaveText("pv");
  await expect(page).toHaveTitle("Emberdeep · pv · milepost");
});

test("deepLinkReloads", async ({ page }) => {
  const origin = new URL(baseUrl()).origin;
  await page.goto(baseUrl());
  await expect(rows(page).first()).toBeVisible();

  // Let the service worker control the page so the reload goes through its
  // navigation fallback, which is what this flow guards.
  await page.evaluate(async () => {
    await navigator.serviceWorker.ready;
  });
  if (!(await page.evaluate(() => navigator.serviceWorker.controller !== null))) {
    await page.reload();
  }
  await expect
    .poll(() => page.evaluate(() => navigator.serviceWorker.controller !== null))
    .toBe(true);
  await expect(rows(page).first()).toBeVisible();

  await page.keyboard.press("j");
  await page.keyboard.press("Enter");
  await expect(page).toHaveURL(/\/pv\/.*tasks\//);
  const detailUrl = page.url();
  const title = page.getByRole("textbox", { name: "Task title", exact: true });
  await expect(title).toBeVisible();
  const text = await title.inputValue();

  const requested: string[] = [];
  page.on("request", (request) => requested.push(request.url()));
  await page.reload();
  await expect(page).toHaveURL(detailUrl);
  await expect(title).toBeVisible();
  await expect(title).toHaveValue(text);

  const outside = requested.filter((url) => {
    const parsed = new URL(url);
    return parsed.origin === origin && !parsed.pathname.startsWith("/pv/");
  });
  expect(outside).toEqual([]);
});

test("serviceWorkerScopedToBase", async ({ page }) => {
  await page.goto(baseUrl());
  await expect(rows(page).first()).toBeVisible();
  const scope = await page.evaluate(async () => (await navigator.serviceWorker.ready).scope);
  expect(scope).toBe(`${new URL(baseUrl()).origin}/pv/`);
});

test("storageNamespaced", async ({ page }) => {
  await page.goto(baseUrl());
  await expect(page).toHaveURL(/\/pv\/p\/MOD/);
  await expect(rows(page).first()).toBeVisible();
  await expect
    .poll(() => page.evaluate(() => Object.keys(localStorage)))
    .toContain("milepost.lastVisited.project@/pv/");
  const keys = await page.evaluate(() => Object.keys(localStorage));
  expect(keys).not.toContain("milepost.lastVisited.project");
});
