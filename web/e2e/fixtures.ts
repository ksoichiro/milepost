import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { expect, test as base, type Locator, type Page } from "@playwright/test";

// global-setup.ts publishes the server it started; the file is the fallback
// should the environment variable not reach this worker.
function serverUrl(): string {
  return (
    process.env.MILEPOST_E2E_URL ??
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

// The description is always one live Markdown editor.
export async function openBodyEditor(page: Page) {
  const body = page.getByRole("textbox", { name: "Body", exact: true });
  await expect(body).toBeVisible();
  return body;
}

// Fills the body so the detail scrolls, scrolls it to the bottom, then checks
// the title sits at `top` and nothing covers it. Wide screens scroll the
// detail pane, narrower ones the page.
export async function expectHeaderPinned(page: Page, top: number): Promise<void> {
  const body = await openBodyEditor(page);
  // The stamp keeps the text different from what an earlier test left in the
  // same task, which would save nothing and so never show "Saved".
  const lines = [`Pinned ${Date.now()}`, ...Array.from({ length: 80 }, (_, i) => `Line ${i + 1}`)];
  await body.fill(lines.join("\n"));
  await expect(page.getByText("Saved", { exact: true })).toBeVisible();
  await page.getByRole("heading", { name: "Description" }).click();

  const title = page.getByRole("textbox", { name: "Task title" });
  const scrolled = () =>
    title.evaluate((el) => {
      let scroller: Element | null = el.parentElement;
      while (scroller !== null && getComputedStyle(scroller).overflowY !== "auto") {
        scroller = scroller.parentElement;
      }
      scroller ??= document.documentElement;
      scroller.scrollTop = scroller.scrollHeight;
      return scroller.scrollTop;
    });
  await expect.poll(scrolled).toBeGreaterThan(300);

  const box = await title.boundingBox();
  expect(box).not.toBeNull();
  expect(box!.y).toBeGreaterThanOrEqual(top);
  expect(box!.y).toBeLessThan(top + 80);
  const covered = await title.evaluate((el) => {
    const r = el.getBoundingClientRect();
    return document.elementFromPoint(r.left + 8, r.top + r.height / 2) !== el;
  });
  expect(covered).toBe(false);
  await expect(page.getByRole("button", { name: "Copy ID" })).toBeInViewport();
  const tab = page.getByRole("tab", { name: "Detail" });
  const status = page.getByRole("button", { name: /^Status:/ });
  await expect(tab).toBeInViewport();
  await expect(status).toBeInViewport();
  await status.click();
  await expect(page.getByRole("dialog").last()).toBeVisible();
  await page.keyboard.press("Escape");
  await page.getByRole("tab", { name: "Ask" }).click();
  await expect(page.getByRole("tab", { name: "Ask" })).toHaveAttribute("aria-selected", "true");
}
