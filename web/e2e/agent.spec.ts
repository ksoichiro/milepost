import type { APIRequestContext, Page } from "@playwright/test";
import { appendFileSync, readFileSync } from "node:fs";
import { resolve } from "node:path";
import { expect, test } from "./fixtures";
import { agentTasksFile } from "./global-setup";
import { fakeSpeech } from "./speech";

function serverUrl(): string {
  return (
    process.env.MILEPOST_E2E_URL ??
    readFileSync(resolve(import.meta.dirname, "../test-results/e2e-url.txt"), "utf8")
  );
}

// Created through the API so each flow owns its task and a retry never
// meets the state an earlier attempt left behind.
async function createTask(request: APIRequestContext, title: string): Promise<string> {
  const response = await request.post(`${serverUrl()}/api/v1/projects/MOD/tasks`, {
    headers: { "X-Milepost-Actor": "e2e" },
    data: { title },
  });
  expect(response.ok()).toBeTruthy();
  const id = (await response.json()).display_id as string;
  // The teardown finishes these sessions: hosts outlive the server.
  appendFileSync(agentTasksFile, `${id}\n`);
  return id;
}

async function startAgent(page: Page, id: string, prompt: string): Promise<void> {
  await page.goto(`/p/MOD/tasks/${id}`);
  // The shortcut acts only once the task has loaded.
  await expect(page.getByRole("button", { name: "Start agent" })).toBeVisible();
  await page.keyboard.press("Shift+A");
  await page.getByRole("textbox", { name: "Prompt" }).fill(prompt);
  await page.getByRole("button", { name: "Start", exact: true }).click();
}

const timeout = { timeout: 20_000 };

// The attention list is polled every 10 seconds and react-query ignores a
// synthetic focus event, so a reload is what makes a flow see the server's
// state now instead of sitting through a cycle. Retried because the first
// reload can land before the server has recorded the change.
async function eventually(page: Page, check: () => Promise<void>): Promise<void> {
  await expect(async () => {
    await page.reload();
    await check();
  }).toPass({ timeout: 20_000, intervals: [250, 500, 1000] });
}

test("agent: approve, answer a question, merge and finish", async ({ page, request }, testInfo) => {
  const id = await createTask(request, `agent flow ${Date.now()}-${testInfo.retry}`);
  await startAgent(page, id, "STUB-APPROVE");

  await expect(page.getByLabel("Needs you", { exact: true }).first()).toBeVisible(timeout);
  // Other flows may leave sessions waiting too, so look for this task's row.
  // The attention list is polled, so the indicator can lag the tab.
  const waiting = page.getByRole("button", { name: /waiting for you$/ });
  await eventually(page, () => expect(waiting).toBeVisible({ timeout: 1000 }));
  await waiting.click(timeout);
  await expect(
    page
      .getByRole("list", { name: "Sessions waiting for you" })
      .getByRole("link", { name: new RegExp(`${id}.*Approval needed`) }),
  ).toBeVisible();
  await page.keyboard.press("Escape");
  await page.getByRole("button", { name: "Allow", exact: true }).click();
  await expect(page.getByText("Your turn").first()).toBeVisible(timeout);

  await page.getByRole("textbox", { name: "Message to the agent" }).fill("STUB-ASK");
  await page.getByRole("button", { name: "Send", exact: true }).click();
  await expect(page.getByText("Which color?")).toBeVisible(timeout);
  await page.getByRole("button", { name: "Blue", exact: true }).click();
  await page.getByRole("button", { name: "Submit", exact: true }).click();
  await expect(page.getByText("Chosen: Blue")).toBeVisible(timeout);

  // The turn dividers come from the stored result events.
  await expect(page.getByText("Turn done").first()).toBeVisible(timeout);

  await page.getByRole("button", { name: "Finish", exact: true }).click();
  await page.getByRole("button", { name: "Finish without merging" }).click();
  // The dialog closes when the server accepts the job, and the outcome arrives
  // later as a second toast.
  await expect(page.getByRole("dialog")).toHaveCount(0, timeout);
  await expect(
    page.getByRole("status").filter({ hasText: `Finishing ${id} in the background` }),
  ).toBeVisible(timeout);
  await expect(
    page.getByRole("status").filter({ hasText: new RegExp(`^Finished ${id}`) }),
  ).toBeVisible(timeout);

  await page.getByRole("button", { name: /Job history/ }).click();
  // The start job is in the history too, so look at the finish row.
  await expect(
    page
      .getByRole("listitem")
      .filter({ hasText: "finish" })
      .getByText("succeeded", { exact: true }),
  ).toBeVisible(timeout);

  const response = await request.get(`${serverUrl()}/api/v1/tasks/${id}`);
  expect(response.ok()).toBeTruthy();
  expect((await response.json()).status_category).toBe("done");
  await expect(page.getByText("Your turn")).toHaveCount(0);
  await expect(page.getByLabel("Needs you", { exact: true })).toHaveCount(0);
  await expect(page.getByLabel("Your turn", { exact: true })).toHaveCount(0);
});

test("agent: a reload mid-session shows the same timeline", async ({ page, request }, testInfo) => {
  const id = await createTask(request, `agent reload ${Date.now()}-${testInfo.retry}`);
  await startAgent(page, id, "hello stub");
  await expect(page.getByText("Stub reply to: hello stub")).toBeVisible(timeout);
  await expect(page.getByText("Your turn").first()).toBeVisible(timeout);

  await page.reload();
  await expect(page.getByText("Stub reply to: hello stub")).toBeVisible(timeout);
  await expect(page.getByText("Your turn").first()).toBeVisible(timeout);

  // Hosts outlive the server, so end the session instead of leaving it.
  await page.getByRole("button", { name: "Finish", exact: true }).click();
  await page.getByRole("button", { name: "Finish without merging" }).click();
  await expect(page.getByRole("status").filter({ hasText: "Finished" })).toBeVisible(timeout);
});

test("agent: on a phone with the bar at the bottom the dock ends right above it", async ({
  page,
  request,
}, testInfo) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await page.addInitScript(() => {
    const key = Object.keys(localStorage).find((k) => k.endsWith("milepost.preferences.v1"));
    const stored = key === undefined ? {} : JSON.parse(localStorage.getItem(key) ?? "{}");
    localStorage.setItem(
      key ?? "milepost.preferences.v1",
      JSON.stringify({ ...stored, topbarBottom: true }),
    );
  });
  const id = await createTask(request, `agent phone bar ${Date.now()}-${testInfo.retry}`);
  await startAgent(page, id, "hello stub");
  await expect(page.getByText("Your turn").first()).toBeVisible(timeout);

  const bar = await page.getByRole("banner").first().boundingBox();
  const send = await page.getByRole("button", { name: "Send", exact: true }).boundingBox();
  expect(bar).not.toBeNull();
  expect(send).not.toBeNull();
  // Only the dock's padding and the page margin sit between them.
  const gap = bar!.y - (send!.y + send!.height);
  expect(gap).toBeGreaterThanOrEqual(0);
  expect(gap).toBeLessThan(40);

  await page.getByRole("button", { name: "Finish", exact: true }).click();
  await page.getByRole("button", { name: "Finish without merging" }).click();
  await expect(page.getByRole("status").filter({ hasText: "Finished" })).toBeVisible(timeout);
});

test("agent: a long conversation opens at its end", async ({ page, request }, testInfo) => {
  const id = await createTask(request, `agent long ${Date.now()}-${testInfo.retry}`);
  await startAgent(page, id, "STUB-LONG");
  await expect(page.getByLabel("Needs you", { exact: true }).first()).toBeVisible(timeout);

  await page.reload();
  await expect(page.getByRole("button", { name: "Allow", exact: true })).toBeVisible(timeout);
  await expect(page.getByText("Filler 450", { exact: true })).toBeVisible(timeout);

  // The stub reports context usage, so nothing pages back in the background:
  // only the newest page is loaded and the first filler is not.
  const first = page.getByText("Filler 1", { exact: true });
  await expect(first).toHaveCount(0);

  // Scrolling to the top loads the earlier pages. The row at the top of the
  // view must stay where it was instead of jumping with the new content.
  const timeline = page.getByTestId("timeline");
  // Offset of a filler row from the top of the view; null when it is absent.
  const offsetOf = (text: string) =>
    timeline.evaluate((el, wanted) => {
      const row = [...el.querySelectorAll("*")].find(
        (node) => node.children.length === 0 && node.textContent === wanted,
      );
      return row ? row.getBoundingClientRect().top - el.getBoundingClientRect().top : null;
    }, text);
  // One synchronous step: scroll up, then note the row at the top and the
  // height, before any request can answer.
  const start = await timeline.evaluate((el) => {
    const height = el.scrollHeight;
    el.scrollTop = 0;
    const top = el.getBoundingClientRect().top;
    const row = [...el.querySelectorAll("*")].find(
      (node) =>
        node.children.length === 0 &&
        /^Filler \d+$/.test(node.textContent ?? "") &&
        node.getBoundingClientRect().bottom > top,
    );
    return {
      height,
      text: row?.textContent ?? "",
      offset: row ? row.getBoundingClientRect().top - top : null,
    };
  });
  expect(start.text).not.toBe("");
  const topText = start.text;
  const before = start.offset;
  const heightBefore = start.height;
  // The first earlier page arrives: the content grows, the row stays put.
  await expect
    .poll(() => timeline.evaluate((el) => el.scrollHeight), timeout)
    .toBeGreaterThan(heightBefore);
  const after = await offsetOf(topText);
  expect(after).not.toBeNull();
  expect(Math.abs((after ?? 0) - (before ?? 0))).toBeLessThan(2);

  // The page after it holds the first filler; each page needs another scroll.
  await expect(async () => {
    await timeline.evaluate((el) => {
      el.scrollTop = 0;
    });
    await expect(first).toBeAttached({ timeout: 1_000 });
  }).toPass(timeout);

  await page.getByRole("button", { name: "Allow", exact: true }).click();
  await expect(page.getByText("Your turn").first()).toBeVisible(timeout);

  // Hosts outlive the server, so end the session instead of leaving it.
  await page.getByRole("button", { name: "Finish", exact: true }).click();
  await page.getByRole("button", { name: "Finish without merging" }).click();
  await expect(page.getByRole("status").filter({ hasText: "Finished" })).toBeVisible(timeout);
});

test("agent: a usage limit shows the resume card and the list time until cancelled", async ({
  page,
  request,
}, testInfo) => {
  const id = await createTask(request, `agent limit ${Date.now()}-${testInfo.retry}`);
  await startAgent(page, id, "hello");
  await expect(page.getByText("Your turn").first()).toBeVisible(timeout);

  await page.getByRole("textbox", { name: "Message to the agent" }).fill("STUB-LIMIT");
  await page.getByRole("button", { name: "Send", exact: true }).click();
  // Exact: the turn error in the timeline also contains "usage limit reached".
  await expect(page.getByText("Usage limit reached", { exact: true })).toBeVisible(timeout);
  await expect(page.getByText(/^Resumes automatically at .* \(in .*\)\.$/)).toBeVisible(timeout);
  await expect(page.getByText(/^⏱ /).first()).toBeVisible(timeout);

  await page.getByRole("button", { name: "Cancel auto-resume" }).click();
  await expect(page.getByText("Usage limit reached", { exact: true })).toHaveCount(0, timeout);
  await expect(page.getByText(/^⏱ /)).toHaveCount(0, timeout);

  await page.getByRole("button", { name: "Finish", exact: true }).click();
  await page.getByRole("button", { name: "Finish without merging" }).click();
  await expect(page.getByRole("status").filter({ hasText: "Finished" })).toBeVisible(timeout);
});

// 1x1 PNG: small enough that the client sends it as picked.
const png = Buffer.from(
  "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR4nGP4z8DwHwAFAAH/iZk9HQAAAABJRU5ErkJggg==",
  "base64",
);

async function finishAgent(page: Page): Promise<void> {
  // The reply text arrives before the turn ends. Finishing mid-turn makes the
  // server stop a busy host, which can outlast the wait below on a loaded
  // machine, so let the session settle first.
  await expect(page.getByText("Your turn").first()).toBeVisible(timeout);
  // Hosts outlive the server, so end the session instead of leaving it.
  await page.getByRole("button", { name: "Finish", exact: true }).click();
  await page.getByRole("button", { name: "Finish without merging" }).click();
  await expect(page.getByRole("status").filter({ hasText: "Finished" })).toBeVisible(timeout);
}

test("agent: an image picked with the file picker is sent and survives a reload", async ({
  page,
  request,
}, testInfo) => {
  const id = await createTask(request, `agent image pick ${Date.now()}-${testInfo.retry}`);
  await startAgent(page, id, "hello");
  await expect(page.getByText("Your turn").first()).toBeVisible(timeout);

  // The task description has its own hidden file input, so go through the
  // button of the agent input box instead of matching every file input.
  const chooserPromise = page.waitForEvent("filechooser");
  await page.getByRole("button", { name: "Attach images", exact: true }).click();
  const chooser = await chooserPromise;
  await chooser.setFiles({
    name: "shot.png",
    mimeType: "image/png",
    buffer: png,
  });
  await expect(page.getByRole("button", { name: "Remove shot.png" })).toBeVisible();
  await expect(page.getByText("Uploading…")).toHaveCount(0, timeout);
  await page.getByRole("textbox", { name: "Message to the agent" }).fill("look at this");
  await page.getByRole("button", { name: "Send", exact: true }).click();

  await expect(page.getByText("Stub reply to: look at this (1 image)")).toBeVisible(timeout);
  const thumb = page.getByRole("button", { name: "Open image" });
  await expect(thumb.locator("img")).toBeVisible(timeout);
  // The attachment is cleared from the input box once sent.
  await expect(page.getByRole("button", { name: "Remove shot.png" })).toHaveCount(0);

  await page.reload();
  await expect(page.getByText("Stub reply to: look at this (1 image)")).toBeVisible(timeout);
  await expect(page.getByRole("button", { name: "Open image" }).locator("img")).toBeVisible(
    timeout,
  );

  await finishAgent(page);
});

test("agent: an image dropped on the input box is sent without text", async ({
  page,
  request,
}, testInfo) => {
  const id = await createTask(request, `agent image drop ${Date.now()}-${testInfo.retry}`);
  await startAgent(page, id, "hello");
  await expect(page.getByText("Your turn").first()).toBeVisible(timeout);

  const box = page.getByRole("textbox", { name: "Message to the agent" });
  const dataTransfer = await page.evaluateHandle((base64) => {
    const bytes = Uint8Array.from(atob(base64), (c) => c.charCodeAt(0));
    const transfer = new DataTransfer();
    transfer.items.add(new File([bytes], "dropped.png", { type: "image/png" }));
    return transfer;
  }, png.toString("base64"));
  await box.dispatchEvent("dragover", { dataTransfer });
  await box.dispatchEvent("drop", { dataTransfer });

  await expect(page.getByRole("button", { name: "Remove dropped.png" })).toBeVisible();
  await expect(page.getByText("Uploading…")).toHaveCount(0, timeout);
  await page.getByRole("button", { name: "Send", exact: true }).click();

  await expect(page.getByText("Stub reply to: (1 image)")).toBeVisible(timeout);
  await expect(page.getByRole("button", { name: "Open image" }).locator("img")).toBeVisible(
    timeout,
  );

  await finishAgent(page);
});

test("agent: reply suggestions answer a plain-text question with one tap", async ({
  page,
  request,
}, testInfo) => {
  const id = await createTask(request, `agent suggestions ${Date.now()}-${testInfo.retry}`);
  await startAgent(page, id, "STUB-CHOICES");
  await expect(page.getByText("Which one do you prefer?")).toBeVisible(timeout);
  await expect(page.getByText("Your turn").first()).toBeVisible(timeout);

  const strip = page.getByRole("group", { name: "Reply options" });
  await expect(strip.getByRole("button")).toHaveText(["1. Red", "2. Blue"]);
  await strip.getByRole("button", { name: "1. Red", exact: true }).click();

  // The stub echoes the owner's text, so the reply proves what was sent. Its
  // answer has no list, so the strip is gone once the new turn ends.
  await expect(page.getByText("Stub reply to: 1. Red")).toBeVisible(timeout);
  await expect(strip).toHaveCount(0, timeout);

  await finishAgent(page);
});

test("agent: the working agents indicator shows while a turn runs and goes when it ends", async ({
  page,
  request,
}, testInfo) => {
  const id = await createTask(request, `working indicator ${Date.now()}-${testInfo.retry}`);
  await startAgent(page, id, "STUB-SLOW");

  // Flows run one at a time and the others leave no running turn behind.
  const indicator = page.getByRole("button", { name: "1 agent working" });
  await eventually(page, () => expect(indicator).toBeVisible({ timeout: 1000 }));
  await indicator.click();
  await expect(
    page.getByRole("list", { name: "Agents working" }).getByRole("link", { name: new RegExp(id) }),
  ).toBeVisible();
  await page.keyboard.press("Escape");

  // The Interrupt button re-renders with every stub event and never settles
  // for a click, so end the turn through the API.
  const task = await request.get(`${serverUrl()}/api/v1/tasks/${id}`);
  const sid = ((await task.json()).agent_sessions as { id: string }[])[0]?.id;
  const interrupt = await request.post(`${serverUrl()}/api/v1/agent-sessions/${sid}/interrupt`, {
    headers: { "X-Milepost-Actor": "e2e" },
  });
  expect(interrupt.ok()).toBeTruthy();
  await expect(page.getByText("Your turn").first()).toBeVisible(timeout);
  await eventually(page, () => expect(indicator).toHaveCount(0, { timeout: 1000 }));
});

test("agent: start an independent review while the implementation session is live", async ({
  page,
  request,
}, testInfo) => {
  const id = await createTask(request, `review flow ${Date.now()}-${testInfo.retry}`);
  await startAgent(page, id, "hello stub");
  await expect(page.getByText("Your turn").first()).toBeVisible(timeout);
  await page.getByRole("button", { name: "Review", exact: true }).click();
  const dialog = page.getByRole("dialog", { name: "Review changes" });
  await expect(dialog.getByRole("textbox", { name: "Prompt" })).toHaveValue(
    /Try to disprove/,
    timeout,
  );
  await dialog.getByRole("button", { name: "Cancel" }).click();
  await page.keyboard.press("Control+k");
  const palette = page.getByRole("dialog", { name: "Command palette" });
  await palette.getByRole("combobox").fill(">Review this task's changes");
  await palette.getByRole("option", { name: "Review this task's changes" }).click();
  await expect(dialog).toBeVisible();
  await dialog.getByRole("textbox", { name: "Prompt" }).fill("review flow stub");
  await dialog.getByRole("button", { name: "Start review" }).click();
  await expect(page.getByRole("tab", { name: /^Ask/ })).toHaveAttribute(
    "aria-selected",
    "true",
    timeout,
  );
  await expect(page.getByText("Stub reply to: review flow stub")).toBeVisible(timeout);
  const chats = await request.get(`${serverUrl()}/api/v1/projects/MOD/chats?task=${id}`);
  const { items } = (await chats.json()) as { items: { id: string }[] };
  expect(items).toHaveLength(1);
  await request.delete(`${serverUrl()}/api/v1/agent-sessions/${items[0].id}`, {
    headers: { "X-Milepost-Actor": "e2e" },
  });
});

test("agent: dictation fills the message box and sends nothing", async ({
  page,
  request,
}, testInfo) => {
  await fakeSpeech(page, "spoken words");
  const id = await createTask(request, `agent dictation ${Date.now()}-${testInfo.retry}`);
  await startAgent(page, id, "hello");
  await expect(page.getByText("Your turn").first()).toBeVisible(timeout);

  const box = page.getByRole("textbox", { name: "Message to the agent" });
  await page.getByRole("button", { name: "Dictate" }).click();
  await expect(box).toHaveValue("spoken words");
  await page.getByRole("button", { name: "Dictate" }).click();
  await expect(page.getByRole("button", { name: "Dictate" })).toHaveAttribute(
    "aria-pressed",
    "false",
  );
  await expect(box).toHaveValue("spoken words");

  await finishAgent(page);
});
