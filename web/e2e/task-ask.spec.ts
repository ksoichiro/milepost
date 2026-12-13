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

const timeout = { timeout: 20_000 };
const titlePrefix = "task ask flow";

// Hosts outlive the server, and the teardown only finishes task sessions, so
// a chat left behind by a failed attempt is deleted here (which stops its host).
async function deleteLeftoverChats(request: APIRequestContext): Promise<void> {
  const response = await request.get(`${serverUrl()}/api/v1/projects/MOD/chats`);
  if (!response.ok()) return;
  const { items } = (await response.json()) as { items?: { id: string; title: string }[] };
  for (const chat of items ?? []) {
    if (!chat.title.startsWith(titlePrefix)) continue;
    await request.delete(`${serverUrl()}/api/v1/agent-sessions/${chat.id}`, {
      headers: { "X-Milepost-Actor": "e2e" },
    });
  }
}

test.afterEach(async ({ request }) => {
  await deleteLeftoverChats(request);
});

test("task ask: start from the task, approve, reload, list and label", async ({
  page,
  request,
}, testInfo) => {
  const title = `${titlePrefix} ${Date.now()}-${testInfo.retry}`;
  const created = await request.post(`${serverUrl()}/api/v1/projects/MOD/tasks`, {
    headers: { "X-Milepost-Actor": "e2e" },
    data: { title },
  });
  expect(created.ok()).toBeTruthy();
  const id = (await created.json()).display_id as string;

  await page.goto(`/p/MOD/tasks/${id}`);
  // The shortcut acts only once the task has loaded.
  await expect(page.getByRole("button", { name: "Start agent" })).toBeVisible();
  await page.keyboard.press("q");
  const ask = page.getByRole("region", { name: "Ask", exact: true });
  await expect(ask).toBeVisible();

  await ask.getByRole("textbox", { name: "Question" }).fill(`${title} STUB-APPROVE`);
  await ask.getByRole("button", { name: "Send", exact: true }).click();

  await expect(page.getByText("Needs you").first()).toBeVisible(timeout);
  await page.getByRole("button", { name: "Allow", exact: true }).click();
  await expect(page.getByText("Your turn").first()).toBeVisible(timeout);

  // The chat is found again by the task after a fresh load.
  await page.reload();
  await expect(page.getByRole("region", { name: "Ask", exact: true })).toBeVisible(timeout);
  await expect(page.getByText("Your turn").first()).toBeVisible(timeout);

  // A chat about a task is not an agent session of that task.
  await page.goto("/p/MOD");
  // The list is virtualized and the new task sits far down it.
  await page.getByRole("searchbox", { name: "Filter" }).fill(title);
  const row = page.getByRole("option").filter({ hasText: id });
  await expect(row).toBeVisible(timeout);
  await expect(row.locator('[title^="Agent:"]')).toHaveCount(0);

  await page.goto("/p/MOD/ask");
  const chats = page.getByRole("list", { name: "Chats" });
  await expect(
    chats.getByRole("listitem").filter({ hasText: titlePrefix }).getByRole("link", { name: id }),
  ).toBeVisible(timeout);
});

// 1x1 PNG: small enough that the client sends it as picked.
const png = Buffer.from(
  "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR4nGP4z8DwHwAFAAH/iZk9HQAAAABJRU5ErkJggg==",
  "base64",
);

test("task ask: an image attached to the first question reaches the agent and survives a reload", async ({
  page,
  request,
}, testInfo) => {
  const title = `${titlePrefix} image ${Date.now()}-${testInfo.retry}`;
  const created = await request.post(`${serverUrl()}/api/v1/projects/MOD/tasks`, {
    headers: { "X-Milepost-Actor": "e2e" },
    data: { title },
  });
  expect(created.ok()).toBeTruthy();
  const id = (await created.json()).display_id as string;

  await page.goto(`/p/MOD/tasks/${id}`);
  await expect(page.getByRole("button", { name: "Start agent" })).toBeVisible();
  await page.keyboard.press("q");
  const ask = page.getByRole("region", { name: "Ask", exact: true });
  await expect(ask).toBeVisible();

  await ask.getByRole("textbox", { name: "Question" }).fill(`${title} look`);
  const chooserPromise = page.waitForEvent("filechooser");
  await ask.getByRole("button", { name: "Attach images", exact: true }).click();
  const chooser = await chooserPromise;
  await chooser.setFiles({ name: "shot.png", mimeType: "image/png", buffer: png });
  await expect(ask.getByRole("button", { name: "Remove shot.png" })).toBeVisible();
  await expect(ask.getByText("Uploading…")).toHaveCount(0, timeout);
  await ask.getByRole("button", { name: "Send", exact: true }).click();

  const reply = page.getByText(`Stub reply to: ${title} look (1 image)`);
  await expect(reply).toBeVisible(timeout);
  await expect(page.getByRole("button", { name: "Open image" }).locator("img")).toBeVisible(
    timeout,
  );

  await page.reload();
  await expect(reply).toBeVisible(timeout);
  await expect(page.getByRole("button", { name: "Open image" }).locator("img")).toBeVisible(
    timeout,
  );
});
