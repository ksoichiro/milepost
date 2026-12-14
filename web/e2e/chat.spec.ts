import type { APIRequestContext } from "@playwright/test";
import { devices } from "@playwright/test";
import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { expect, openProject, test } from "./fixtures";
import { fakeSpeech } from "./speech";

function serverUrl(): string {
  return (
    process.env.MILEPOST_E2E_URL ??
    readFileSync(resolve(import.meta.dirname, "../test-results/e2e-url.txt"), "utf8")
  );
}

const timeout = { timeout: 20_000 };
const titlePrefix = "chat flow";

// Hosts outlive the server, and the teardown only finishes task sessions, so
// a chat left behind by a failed attempt is deleted here (which stops its host).
async function deleteLeftoverChats(request: APIRequestContext): Promise<void> {
  const response = await request.get(`${serverUrl()}/api/v1/projects/MOD/chats`);
  if (!response.ok()) return;
  const { items } = (await response.json()) as { items?: { id: string; title: string }[] };
  for (const chat of items ?? []) {
    if (!chat.title.startsWith(titlePrefix) && !chat.title.startsWith("Suggest ideas")) continue;
    await request.delete(`${serverUrl()}/api/v1/agent-sessions/${chat.id}`, {
      headers: { "X-Milepost-Actor": "e2e" },
    });
  }
}

test.afterEach(async ({ request }) => {
  await deleteLeftoverChats(request);
});

test("chat: start, approve, reopen, rename and delete", async ({ page }, testInfo) => {
  const title = `${titlePrefix} ${Date.now()}-${testInfo.retry} STUB-APPROVE`;
  const renamed = `${titlePrefix} renamed ${Date.now()}-${testInfo.retry}`;

  // Wider screens show the form beside the list while no chat is open.
  await page.goto("/p/MOD/ask");
  await page.getByRole("textbox", { name: "Question" }).fill(title);
  await page.getByRole("button", { name: "Send", exact: true }).click();
  await expect(page).toHaveURL(/\/p\/MOD\/ask\/[^/?]+$/, timeout);
  const chatUrl = page.url();

  await expect(page.getByLabel("Needs you", { exact: true }).first()).toBeVisible(timeout);
  await page.getByRole("button", { name: "Allow", exact: true }).click();
  await expect(page.getByText("Your turn").first()).toBeVisible(timeout);

  // Reopened from the list after a fresh load of the Ask page.
  await page.goto("/p/MOD/ask");
  const chats = page.getByRole("list", { name: "Chats" });
  await chats.getByRole("link", { name: new RegExp(title) }).click();
  await expect(page).toHaveURL(chatUrl);
  await expect(page.getByText("Your turn").first()).toBeVisible(timeout);

  await page.getByRole("button", { name: `Actions for ${title}` }).click();
  await page.getByRole("menuitem", { name: "Rename" }).click();
  const field = page.getByRole("textbox", { name: "Chat title" });
  await field.fill(renamed);
  await field.press("Enter");
  await expect(chats.getByRole("link", { name: new RegExp(renamed) })).toBeVisible(timeout);

  page.once("dialog", (dialog) => void dialog.accept());
  await page.getByRole("toolbar", { name: "Chat" }).getByRole("button", { name: "Delete" }).click();
  await expect(page).toHaveURL(/\/p\/MOD\/ask$/, timeout);
  await expect(chats.getByRole("link", { name: new RegExp(renamed) })).toHaveCount(0, timeout);
});

test("chat: the search box narrows the list to one chat", async ({ page }, testInfo) => {
  const stamp = `${Date.now()}-${testInfo.retry}`;
  const wanted = `${titlePrefix} find ${stamp} STUB`;
  const other = `${titlePrefix} other ${stamp} STUB`;
  for (const title of [other, wanted]) {
    await page.goto("/p/MOD/ask");
    await page.getByRole("textbox", { name: "Question" }).fill(title);
    await page.getByRole("button", { name: "Send", exact: true }).click();
    await expect(page).toHaveURL(/\/p\/MOD\/ask\/[^/?]+$/, timeout);
  }
  const chats = page.getByRole("list", { name: "Chats" });
  await expect(chats.getByRole("link", { name: new RegExp(other) })).toBeVisible(timeout);
  await page.getByRole("searchbox", { name: "Search chats" }).fill(`find ${stamp}`);
  await expect(chats.getByRole("link", { name: new RegExp(other) })).toHaveCount(0, timeout);
  await chats.getByRole("link", { name: new RegExp(wanted) }).click();
  await expect(page).toHaveURL(/\/p\/MOD\/ask\/[^/?]+$/, timeout);
});

test("chat: Suggest ideas starts a chat from the chosen direction", async ({ page }) => {
  await page.goto("/p/MOD/ask");
  await page.getByRole("button", { name: "Suggest ideas" }).click();
  await page
    .getByRole("group", { name: "Direction" })
    .getByRole("button", { name: "Usability" })
    .click();
  await expect(page).toHaveURL(/\/p\/MOD\/ask\/[^/?]+$/, timeout);
  await expect(page.getByText("Suggest ideas: Usability").first()).toBeVisible(timeout);
});

test("chat: the palette command opens the form with the directions", async ({ page }) => {
  await openProject(page);
  await page.keyboard.press("Control+k");
  const palette = page.getByRole("dialog", { name: "Command palette" });
  await palette.getByRole("combobox").fill(">Suggest ideas");
  await palette.getByRole("option", { name: "Suggest ideas for this project" }).click();
  await expect(page).toHaveURL(/\/p\/MOD\/ask\?new=true&suggest=true$/);
  await expect(page.getByRole("group", { name: "Direction" })).toBeVisible();
});

test("chat: the rail's Ask item shows Needs you while Tasks is open", async ({
  page,
}, testInfo) => {
  const title = `${titlePrefix} rail ${Date.now()}-${testInfo.retry} STUB-APPROVE`;

  await page.goto("/p/MOD/ask");
  await page.getByRole("textbox", { name: "Question" }).fill(title);
  await page.getByRole("button", { name: "Send", exact: true }).click();
  await expect(page).toHaveURL(/\/p\/MOD\/ask\/[^/?]+$/, timeout);
  await expect(page.getByLabel("Needs you", { exact: true }).first()).toBeVisible(timeout);

  // The badge comes from the attention list, so it shows on pages that never
  // load the chats.
  await page.goto("/p/MOD");
  const ask = page.getByRole("navigation", { name: "Project sections" }).getByRole("link", {
    name: /^Ask/,
  });
  await expect(ask.getByLabel(/^Needs you: \d+$/)).toBeVisible(timeout);

  await ask.click();
  await page
    .getByRole("list", { name: "Chats" })
    .getByRole("link", { name: new RegExp(title) })
    .click();
  await page.getByRole("button", { name: "Allow", exact: true }).click();
  await expect(page.getByText("Your turn").first()).toBeVisible(timeout);

  // The answer still waits for the owner, so the badge stays until the chat is
  // marked done. Asserting a count of 0 right after a page load would pass
  // before the attention list had arrived, and fail once it had.
  await page.goto("/p/MOD");
  await expect(ask.getByLabel(/^Needs you: \d+$/)).toBeVisible(timeout);
  await ask.click();
  await page
    .getByRole("list", { name: "Chats" })
    .getByRole("link", { name: new RegExp(title) })
    .click();
  await page
    .getByRole("toolbar", { name: "Chat" })
    .getByRole("button", { name: "Mark done", exact: true })
    .click();
  await expect(ask.getByLabel(/^Needs you: \d+$/)).toHaveCount(0, timeout);
});

test.describe("phone", () => {
  // The device preset names WebKit as its browser; the flows run on Chromium.
  const iphone: Partial<(typeof devices)[string]> = { ...devices["iPhone 14"] };
  delete iphone.defaultBrowserType;
  test.use(iphone);

  test("chat: the floating button opens the new-chat form", async ({ page }) => {
    await openProject(page);

    await page.getByRole("link", { name: "Ask about this project" }).click();
    await expect(page).toHaveURL(/\/p\/MOD\/ask\?new=true$/);
    await expect(page.getByRole("textbox", { name: "Question" })).toBeVisible();
    // The Ask pages leave the button out.
    await expect(page.getByRole("link", { name: "Ask about this project" })).toHaveCount(0);
  });
});

test("chat: on a phone with the bar at the bottom the message box stays above it", async ({
  page,
}, testInfo) => {
  // Short, so the conversation overflows and the dock has to stay above the bar.
  await page.setViewportSize({ width: 390, height: 420 });
  await page.addInitScript(() => {
    const key = Object.keys(localStorage).find((k) => k.endsWith("milepost.preferences.v1"));
    const stored = key === undefined ? {} : JSON.parse(localStorage.getItem(key) ?? "{}");
    localStorage.setItem(
      key ?? "milepost.preferences.v1",
      JSON.stringify({ ...stored, topbarBottom: true }),
    );
  });
  const title = `${titlePrefix} phone bar ${Date.now()}-${testInfo.retry}`;
  // A phone shows one pane at a time, so open the form directly.
  await page.goto("/p/MOD/ask?new=true");
  await page.getByRole("textbox", { name: "Question" }).fill(title);
  await page.getByRole("button", { name: "Send", exact: true }).click();
  await expect(page).toHaveURL(/\/p\/MOD\/ask\/[^/?]+$/, timeout);
  await expect(page.getByText("Your turn").first()).toBeVisible(timeout);

  // The pane scrolls inside itself, so the window has nothing to scroll.
  await page.evaluate(() => window.scrollTo(0, 0));
  const overflow = await page.evaluate(
    () => document.documentElement.scrollHeight - window.innerHeight,
  );
  expect(overflow).toBeLessThanOrEqual(0);
  const bar = await page.getByRole("banner").first().boundingBox();
  const send = await page.getByRole("button", { name: "Send", exact: true }).boundingBox();
  expect(bar).not.toBeNull();
  expect(send).not.toBeNull();
  const gap = bar!.y - (send!.y + send!.height);
  expect(gap).toBeGreaterThanOrEqual(0);
  expect(gap).toBeLessThan(40);
});

// A phone shows the Ask view like the task's conversation tabs: the window
// does not scroll, only the timeline or the list does, so the chat toolbar and
// the list heading stay below (or above) the bar.
test.describe("phone pinned", () => {
  // Requests the service worker handles bypass page.route (the chat list).
  test.use({ serviceWorkers: "block" });

  for (const topbarBottom of [false, true]) {
    test(`chat: on a phone the toolbar and the list heading stay in view (bar ${
      topbarBottom ? "bottom" : "top"
    })`, async ({ page }, testInfo) => {
      await page.setViewportSize({ width: 390, height: 664 });
      await page.addInitScript((bottom) => {
        const key = Object.keys(localStorage).find((k) => k.endsWith("milepost.preferences.v1"));
        const stored = key === undefined ? {} : JSON.parse(localStorage.getItem(key) ?? "{}");
        localStorage.setItem(
          key ?? "milepost.preferences.v1",
          JSON.stringify({ ...stored, topbarBottom: bottom }),
        );
      }, topbarBottom);
      const title = `${titlePrefix} phone pinned ${Date.now()}-${testInfo.retry} STUB-LONG`;
      await page.goto("/p/MOD/ask?new=true");
      await page.getByRole("textbox", { name: "Question" }).fill(title);
      await page.getByRole("button", { name: "Send", exact: true }).click();
      await expect(page).toHaveURL(/\/p\/MOD\/ask\/[^/?]+$/, timeout);
      await expect(page.getByText("Filler 450", { exact: true })).toBeVisible(timeout);

      const bar = await page.getByRole("banner").first().boundingBox();
      expect(bar).not.toBeNull();
      const viewport = page.viewportSize()!;
      // The top edge the content can use, and the bottom one.
      const top = topbarBottom ? 0 : bar!.y + bar!.height;
      const bottom = topbarBottom ? bar!.y : viewport.height;

      await page.mouse.wheel(0, 100_000);
      await page.evaluate(() => window.scrollTo(0, document.documentElement.scrollHeight));
      expect(await page.evaluate(() => window.scrollY)).toBe(0);
      const toolbar = page.getByRole("toolbar", { name: "Chat" });
      const deleteBox = await toolbar.getByRole("button", { name: "Delete" }).boundingBox();
      expect(deleteBox).not.toBeNull();
      expect(deleteBox!.y).toBeGreaterThanOrEqual(top);
      const send = await page.getByRole("button", { name: "Send", exact: true }).boundingBox();
      expect(send).not.toBeNull();
      expect(send!.y + send!.height).toBeLessThanOrEqual(bottom);

      // Enough chats that the list is taller than the window.
      await page.route("**/api/v1/projects/MOD/chats", async (route) => {
        const response = await route.fetch();
        const body = (await response.json()) as { items: { id: string; title: string }[] };
        const [first] = body.items;
        const items = Array.from({ length: 40 }, (_, i) => ({
          ...first,
          id: `${first.id}-${i}`,
          title: `${titlePrefix} copy ${i}`,
        }));
        await route.fulfill({ response, json: { ...body, items } });
      });
      await page.goto("/p/MOD/ask");
      const chats = page.getByRole("list", { name: "Chats" });
      await expect(chats.getByRole("link", { name: /copy 39/ })).toBeAttached(timeout);
      await chats.getByRole("link", { name: /copy 39/ }).scrollIntoViewIfNeeded();
      expect(await page.evaluate(() => window.scrollY)).toBe(0);
      const heading = await page.getByRole("heading", { name: "Ask", exact: true }).boundingBox();
      const add = await page.getByRole("button", { name: "New chat" }).boundingBox();
      expect(heading).not.toBeNull();
      expect(add).not.toBeNull();
      expect(heading!.y).toBeGreaterThanOrEqual(top);
      // On a phone "New chat" is a FAB that stays inside the window.
      expect(add!.y).toBeGreaterThanOrEqual(top);
      expect(add!.y + add!.height).toBeLessThanOrEqual(bottom);
      expect(add!.x + add!.width).toBeLessThanOrEqual(viewport.width);
    });
  }
});

test("chat: dictation fills the question and does not start the chat", async ({ page }) => {
  await fakeSpeech(page, "spoken question");
  await page.goto("/p/MOD/ask");
  const box = page.getByRole("textbox", { name: "Question" });
  await page.getByRole("button", { name: "Dictate" }).click();
  await expect(box).toHaveValue("spoken question");
  await page.getByRole("button", { name: "Dictate" }).click();
  await expect(box).toHaveValue("spoken question");
  await expect(page).toHaveURL(/\/p\/MOD\/ask$/);
});
