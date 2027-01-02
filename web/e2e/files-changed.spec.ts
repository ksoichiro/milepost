import type { APIRequestContext, Page } from "@playwright/test";
import { appendFileSync, mkdirSync, rmSync, writeFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { expect, test } from "./fixtures";
import { agentTasksFile } from "./global-setup";

const timeout = { timeout: 20_000 };

// A session of its own, whose worktree gets the changes the stub agent does not
// make: one file modified in the middle, one deleted, one added.
async function startSessionWithChanges(
  page: Page,
  request: APIRequestContext,
  title: string,
): Promise<{ task: string; worktree: string }> {
  const created = await request.post("/api/v1/projects/MOD/tasks", {
    headers: { "X-Milepost-Actor": "e2e" },
    data: { title },
  });
  expect(created.ok()).toBeTruthy();
  const task = (await created.json()).display_id as string;
  // The teardown finishes these sessions: hosts outlive the server.
  appendFileSync(agentTasksFile, `${task}\n`);

  await page.goto(`/p/MOD/tasks/${task}`);
  await expect(page.getByRole("button", { name: "Start agent" })).toBeVisible();
  await page.keyboard.press("Shift+A");
  await page.getByRole("textbox", { name: "Prompt" }).fill("hello stub");
  await page.getByRole("button", { name: "Start", exact: true }).click();
  await expect(page.getByText("Your turn").first()).toBeVisible(timeout);

  const detail = await (await request.get(`/api/v1/tasks/${task}`)).json();
  const worktree = detail.agent_sessions[0].worktree_path as string;
  writeRule(worktree, "Rule twenty");
  rmSync(join(worktree, "README.md"));
  mkdirSync(dirname(join(worktree, "src/arena.ts")), { recursive: true });
  writeFileSync(join(worktree, "src/arena.ts"), "export const phases = 3;\n");
  await page.reload();
  return { task, worktree };
}

// rules.txt comes from the scratch repository of global-setup.ts.
function writeRule(worktree: string, text: string): void {
  const lines = Array.from({ length: 40 }, (_, i) => (i === 19 ? text : `Rule ${i + 1}`));
  writeFileSync(join(worktree, "rules.txt"), `${lines.join("\n")}\n`);
}

test("files changed: read, split, expand, mark as viewed and go back", async ({
  page,
  request,
}, testInfo) => {
  const { task, worktree } = await startSessionWithChanges(
    page,
    request,
    `files changed ${Date.now()}-${testInfo.retry}`,
  );
  await page.getByRole("button", { name: "Changes (3)" }).click(timeout);
  await page.getByRole("link", { name: "View all changes" }).click();

  await expect(page.getByRole("heading", { name: "Files changed" })).toBeVisible();
  await expect(page.getByText("3 files", { exact: true })).toBeVisible();
  await expect(page.getByText("0/3 viewed")).toBeVisible();

  const rules = page.getByRole("region", { name: "rules.txt", exact: true });
  await expect(rules.getByText("Rule twenty")).toBeVisible();
  await expect(rules.getByText("Rule 20", { exact: true })).toBeVisible();
  await expect(rules.getByText("Rule 1", { exact: true })).toHaveCount(0);
  await rules.getByRole("button", { name: "Show 16 unchanged lines" }).click();
  await expect(rules.getByText("Rule 1", { exact: true })).toBeVisible();

  // In split the old line is left of the new one, on the same row.
  await page.getByRole("button", { name: "Split" }).click();
  const before = await rules.getByText("Rule 20", { exact: true }).boundingBox();
  const after = await rules.getByText("Rule twenty").boundingBox();
  expect(before!.x).toBeLessThan(after!.x);
  expect(Math.abs(before!.y - after!.y)).toBeLessThan(2);

  // A deleted file starts collapsed and still has its old lines.
  const readme = page.getByRole("region", { name: "README.md", exact: true });
  await readme.getByRole("button", { name: "Expand README.md" }).click();
  await expect(readme.getByText("Demo repository")).toBeVisible();

  await rules.getByRole("checkbox", { name: "Viewed" }).check();
  await expect(page.getByText("1/3 viewed")).toBeVisible();
  await expect(rules.getByText("Rule twenty")).toHaveCount(0);

  // The mark and the layout outlive a reload, and the mark goes when the file
  // changes.
  await page.reload();
  await expect(page.getByText("1/3 viewed")).toBeVisible();
  await expect(page.getByRole("button", { name: "Split" })).toHaveAttribute("aria-pressed", "true");
  writeRule(worktree, "Rule score");
  await page.getByRole("button", { name: "Refresh" }).click();
  await expect(page.getByText("0/3 viewed")).toBeVisible();
  await expect(rules.getByText("Rule score")).toBeVisible();

  await page.getByRole("link", { name: "Back to Agent" }).click();
  await expect(page).toHaveURL(new RegExp(`/tasks/${task}\\?.*tab=agent`));
});

test("all files: read one that did not change and go back to the changes", async ({
  page,
  request,
}, testInfo) => {
  await startSessionWithChanges(page, request, `all files ${Date.now()}-${testInfo.retry}`);
  await page.getByRole("button", { name: "Changes (3)" }).click(timeout);
  await page.getByRole("link", { name: "Browse all files" }).click();

  // The deleted README.md is not in the worktree.
  await expect(page.getByText("3 files", { exact: true })).toBeVisible();
  const tree = page.getByRole("navigation", { name: "Files" });
  await expect(tree.getByText("README.md")).toHaveCount(0);
  await tree.getByRole("button", { name: "docs" }).click();
  await tree.getByRole("button", { name: "scoring.md" }).click();
  const scoring = page.getByRole("region", { name: "docs/scoring.md", exact: true });
  await expect(scoring.getByText("Ten points a round.")).toBeVisible();
  await expect(scoring.getByText("Not changed")).toBeVisible();

  // The file outlives a reload, and its directory is open.
  await page.reload();
  await expect(scoring.getByText("Ten points a round.")).toBeVisible();
  await expect(tree.getByRole("button", { name: "scoring.md" })).toBeVisible();

  await page.getByRole("button", { name: "Changes", exact: true }).click();
  await expect(page.getByText("0/3 viewed")).toBeVisible();
  await expect(scoring).toHaveCount(0);
  await expect(page).not.toHaveURL(/list=|file=/);
});

test("all files: on a phone a file is found by its name", async ({ page, request }, testInfo) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await startSessionWithChanges(page, request, `all files phone ${Date.now()}-${testInfo.retry}`);
  await page.getByRole("button", { name: "Changes (3)" }).click(timeout);
  await page.getByRole("link", { name: "View all changes" }).click();
  await page.getByRole("button", { name: "All files" }).click();
  await page.getByRole("button", { name: "Files", exact: true }).click();
  const sheet = page.getByRole("dialog", { name: "Files" });
  await sheet.getByRole("searchbox", { name: "Filter files" }).fill("scoring");
  await sheet.getByRole("button", { name: "scoring.md" }).click();
  await expect(sheet).toHaveCount(0);
  const scoring = page.getByRole("region", { name: "docs/scoring.md", exact: true });
  await expect(scoring.getByText("Ten points a round.")).toBeInViewport();
  const overflow = await page.evaluate(
    () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
  );
  expect(overflow).toBe(0);
});

test("files changed: on a phone a file is picked from the sheet", async ({
  page,
  request,
}, testInfo) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await startSessionWithChanges(
    page,
    request,
    `files changed phone ${Date.now()}-${testInfo.retry}`,
  );
  await page.getByRole("button", { name: "Changes (3)" }).click(timeout);
  await page.getByRole("link", { name: "View all changes" }).click();
  await expect(page.getByText("0/3 viewed")).toBeVisible();

  await page.getByRole("button", { name: "Files", exact: true }).click();
  const sheet = page.getByRole("dialog", { name: "Files" });
  await sheet.getByRole("searchbox", { name: "Filter files" }).fill("arena");
  await expect(sheet.getByText("rules.txt")).toHaveCount(0);
  await sheet.getByRole("button", { name: /arena\.ts/ }).click();
  await expect(sheet).toHaveCount(0);
  await expect(page).toHaveURL(/file=src(%2F|\/)arena\.ts/);
  const arena = page.getByRole("region", { name: "src/arena.ts", exact: true });
  await expect(arena.getByText("phases")).toBeInViewport();

  // Split scrolls inside the card, never the page.
  await page.getByRole("button", { name: "Split" }).click();
  const overflow = await page.evaluate(
    () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
  );
  expect(overflow).toBe(0);
});

test("files changed: comments on lines go to the agent as one message", async ({
  page,
  request,
}, testInfo) => {
  const { task } = await startSessionWithChanges(
    page,
    request,
    `files changed comments ${Date.now()}-${testInfo.retry}`,
  );
  await page.getByRole("button", { name: "Changes (3)" }).click(timeout);
  await page.getByRole("link", { name: "View all changes" }).click();

  const rules = page.getByRole("region", { name: "rules.txt", exact: true });
  await rules.getByRole("button", { name: "Comment on old line 20" }).click();
  await rules.getByRole("textbox", { name: "Comment on old line 20" }).fill("Why was it changed?");
  await rules.getByRole("button", { name: "Add comment" }).click();

  // Split on a phone scrolls sideways, and the editor stays in the visible part.
  await page.setViewportSize({ width: 390, height: 844 });
  await page.getByRole("button", { name: "Split" }).click();
  await rules.getByRole("button", { name: "Comment on line 21", exact: true }).click();
  const field = rules.getByRole("textbox", { name: "Comment on line 21" });
  await field.fill("Keep this one.");
  const box = await field.boundingBox();
  expect(box!.x).toBeGreaterThanOrEqual(0);
  expect(box!.x + box!.width).toBeLessThanOrEqual(390);
  await page.reload();
  await expect(field).toHaveValue("Keep this one.");

  await page.getByRole("button", { name: "Comments (2)" }).click();
  const list = page.getByRole("dialog", { name: "Comments for the agent" });
  await expect(list.getByText("Why was it changed?")).toBeVisible();
  await list.getByRole("button", { name: "Send to agent" }).click();
  await expect(list).toHaveCount(0, timeout);
  await expect(page.getByRole("button", { name: /^Comments/ })).toHaveCount(0);

  await page.getByRole("link", { name: "Back to Agent" }).click();
  await expect(page).toHaveURL(new RegExp(`/tasks/${task}\\?.*tab=agent`));
  const message = page.getByText("rules.txt, old line 20:").first();
  await expect(message).toContainText("> Rule 20", timeout);
  await expect(message).toContainText("rules.txt, line 21:");
});
