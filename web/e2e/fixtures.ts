import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { expect, test as base, type Locator, type Page } from "@playwright/test";

// global-setup.ts publishes the server it started; the file is the fallback
// should the environment variable not reach this worker.
function serverUrl(): string {
  return (
    process.env.FUDA_E2E_URL ??
    readFileSync(resolve(import.meta.dirname, "../test-results/e2e-url.txt"), "utf8")
  );
}

export const test = base.extend({
  // baseURL cannot come from the config: the port is chosen at setup time.
  baseURL: async ({}, provide) => {
    await provide(serverUrl());
  },
});

export { expect };

export function rows(page: Page): Locator {
  return page.getByRole("option");
}

// The row showing this display ID (MOD-1 must not match MOD-10).
export function rowOf(page: Page, displayId: string): Locator {
  return rows(page).filter({ has: page.getByText(displayId, { exact: true }) });
}

export function selectedRow(page: Page): Locator {
  return page.locator('[role="option"][aria-selected="true"]');
}

// A fresh context has no remembered project, so "/" opens the first one by
// prefix order, which the seed makes MOD.
export async function openProject(page: Page): Promise<void> {
  await page.goto("/");
  await expect(page).toHaveURL(/\/p\/MOD/);
  await expect(rows(page).first()).toBeVisible();
}

export async function selectedDisplayId(page: Page): Promise<string> {
  const text = await selectedRow(page).innerText();
  const match = /[A-Z]+-\d+/.exec(text);
  if (match === null) throw new Error(`no display id in selected row: ${text}`);
  return match[0];
}
