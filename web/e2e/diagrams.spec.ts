import { devices, type APIRequestContext, type Locator, type Page } from "@playwright/test";
import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { expect, test } from "./fixtures";

function serverUrl(): string {
  return (
    process.env.MILEPOST_E2E_URL ??
    readFileSync(resolve(import.meta.dirname, "../test-results/e2e-url.txt"), "utf8")
  );
}

const chart = [
  "```mermaid",
  "pie title Tasks by status",
  '  "Done" : 12',
  '  "In progress" : 3',
  "```",
].join("\n");

// Everything an agent could try: HTML in a label, a click handler and a
// javascript: link. None of it may run.
const hostile = [
  "```mermaid",
  "flowchart TD",
  '  A["<img src=x onerror=window.pwned=1>"] --> B',
  "  click A call pwn()",
  '  click B "javascript:window.pwned=1"',
  "```",
].join("\n");

const broken = "Before\n\n```mermaid\nflowchart TD\n  A -->\n```\n\nAfter the broken one";

async function taskWithComments(request: APIRequestContext, bodies: string[]): Promise<string> {
  const headers = { "X-Milepost-Actor": "e2e" };
  const created = await request.post(`${serverUrl()}/api/v1/projects/MOD/tasks`, {
    headers,
    data: { title: `diagrams ${Date.now()}` },
  });
  expect(created.ok()).toBeTruthy();
  const id = (await created.json()).display_id as string;
  for (const body of bodies) {
    const comment = await request.post(`${serverUrl()}/api/v1/tasks/${id}/comments`, {
      headers,
      data: { body },
    });
    expect(comment.ok()).toBeTruthy();
  }
  return id;
}

// The share of the drawn pixels that have a color. A diagram that lost its
// styles still decodes and has a size, but it is black.
async function colorShare(diagram: Locator): Promise<number> {
  return diagram.evaluate(async (img: HTMLImageElement) => {
    await img.decode();
    const canvas = document.createElement("canvas");
    canvas.width = img.naturalWidth;
    canvas.height = img.naturalHeight;
    const context = canvas.getContext("2d")!;
    context.drawImage(img, 0, 0);
    const { data } = context.getImageData(0, 0, canvas.width, canvas.height);
    let drawn = 0;
    let colored = 0;
    for (let i = 0; i < data.length; i += 4) {
      if (data[i + 3]! < 128) continue;
      drawn++;
      const rgb = [data[i]!, data[i + 1]!, data[i + 2]!];
      if (Math.max(...rgb) - Math.min(...rgb) > 8) colored++;
    }
    return drawn === 0 ? 0 : colored / drawn;
  });
}

async function expectDiagrams(page: Page, id: string) {
  await page.addInitScript(() => {
    (window as unknown as { pwn: () => void }).pwn = () => {
      (window as unknown as { pwned: number }).pwned = 1;
    };
  });
  await page.goto(`/p/MOD/tasks/${id}`);

  const diagrams = page.getByRole("img", { name: "Diagram" });
  await expect(diagrams).toHaveCount(2);
  for (const diagram of await diagrams.all()) {
    await expect(diagram).toBeVisible();
    // The SVG decoded and has a size, so the image is not a broken icon.
    await expect
      .poll(() => diagram.evaluate((img: HTMLImageElement) => img.complete && img.naturalWidth))
      .toBeGreaterThan(0);
    const box = (await diagram.boundingBox())!;
    expect(box.width).toBeGreaterThan(20);
    expect(box.width).toBeLessThanOrEqual(page.viewportSize()!.width);
    expect(await colorShare(diagram)).toBeGreaterThan(0.5);
  }

  // The broken fence stays a code block and the text after it still renders.
  await expect(page.locator("pre code.language-mermaid", { hasText: "A -->" })).toBeVisible();
  await expect(page.getByText("Could not draw this diagram")).toHaveCount(1);
  await expect(page.getByText("After the broken one")).toBeVisible();

  // Clicking the diagram cannot reach the page either.
  await diagrams.last().click();
  expect(
    await page.evaluate(() => (window as unknown as { pwned?: number }).pwned),
  ).toBeUndefined();
  expect(
    await page
      .locator("main svg[id^='milepost-mermaid'], body > [id^='dmilepost-mermaid']")
      .count(),
  ).toBe(0);
}

test("diagrams: a mermaid fence in a comment is drawn, safely", async ({ page, request }) => {
  const id = await taskWithComments(request, [chart, hostile, broken]);
  await expectDiagrams(page, id);
});

// The owner's phone is a Pixel; a device preset would need a file of its own.
test("diagrams: a mermaid fence fits a phone", async ({ page, request }) => {
  await page.setViewportSize(devices["Pixel 7"].viewport);
  const id = await taskWithComments(request, [chart, hostile, broken]);
  await expectDiagrams(page, id);
});

// Everything an agent's HTML could try from inside the frame. The frame writes
// each outcome into its own body, so the test reads it back.
const probe = [
  "```html",
  '<h1 id="title">Hello frame</h1>',
  '<div id="tall" style="height:3000px"></div>',
  '<img src="https://example.invalid/x.png" alt="external">',
  '<pre id="out"></pre>',
  "<script>",
  'const out = document.getElementById("out");',
  "const log = (k, v) => { out.textContent += k + '=' + v + '\\n'; };",
  'try { localStorage.getItem("x"); log("storage", "reached"); } catch { log("storage", "blocked"); }',
  'try { log("parent", typeof parent.document.body); } catch { log("parent", "blocked"); }',
  'try { parent.pwned = 1; log("pwn", "reached"); } catch { log("pwn", "blocked"); }',
  'fetch("/api/v1/projects").then(() => log("fetch", "reached"), () => log("fetch", "blocked"));',
  "</script>",
  "```",
].join("\n");

test("html: a fence is drawn in an isolated frame", async ({ page, request }) => {
  const id = await taskWithComments(request, [probe, "```html\n<b>second</b>\n```", broken]);
  await page.goto(`/p/MOD/tasks/${id}`);

  const frames = page.locator("iframe[title='HTML']");
  await expect(frames).toHaveCount(2);
  const frame = page.frameLocator("iframe[title='HTML']").first();
  await expect(frame.locator("#title")).toHaveText("Hello frame");
  await expect(frame.locator("#out")).toContainText("fetch=blocked");
  const out = (await frame.locator("#out").textContent())!;
  expect(out).toContain("storage=blocked");
  expect(out).toContain("parent=blocked");
  expect(out).toContain("pwn=blocked");
  expect(
    await page.evaluate(() => (window as unknown as { pwned?: number }).pwned),
  ).toBeUndefined();

  // The frame grew to the content but stops at 80% of the viewport and scrolls.
  const viewport = page.viewportSize()!;
  await expect
    .poll(async () => (await frames.first().boundingBox())!.height)
    .toBeGreaterThan(viewport.height * 0.5);
  expect((await frames.first().boundingBox())!.height).toBeLessThanOrEqual(
    viewport.height * 0.8 + 2,
  );
  // A short block is as tall as its content, not the cap.
  await expect.poll(async () => (await frames.last().boundingBox())!.height).toBeLessThan(120);
  // The rest of the comment still renders.
  await expect(page.getByText("After the broken one")).toBeVisible();
});

test("html: the frame follows the theme", async ({ page, request }) => {
  const id = await taskWithComments(request, ["```html\n<p id='p'>themed</p>\n```"]);
  await page.goto(`/p/MOD/tasks/${id}`);
  const frame = page.frameLocator("iframe[title='HTML']");
  const background = () =>
    frame.locator("body").evaluate((el) => getComputedStyle(el).backgroundColor);
  await expect(frame.locator("#p")).toBeVisible();
  const light = await background();

  await page.evaluate(() => document.documentElement.setAttribute("data-theme", "dark"));
  await expect.poll(background).not.toBe(light);
});

// An Ask chat draws the diagrams of the agent's reply. The stub echoes the
// question, so the reply carries the fence. The source is a reply a real
// agent wrote: Japanese labels, <br/> and a labelled dotted link.
const askChart = [
  "diagrams ask",
  "",
  "```mermaid",
  "flowchart LR",
  "  D[①スケジュール定義<br/>各テーマのリポジトリ内] --> T[②いつ動くか<br/>誰が tick するか]",
  "  T --> R[③実行<br/>無人の Claude Code]",
  "  O -.実行済みの判断.-> T",
  "```",
].join("\n");

test("diagrams: a mermaid fence in an Ask reply is drawn", async ({ page, request }) => {
  await page.goto("/p/MOD/ask");
  await page.getByRole("textbox", { name: "Question" }).fill(askChart);
  await page.getByRole("button", { name: "Send", exact: true }).click();
  await expect(page).toHaveURL(/\/p\/MOD\/ask\/[^/?]+$/, { timeout: 20_000 });
  const chat = page.url().split("/").pop()!;
  try {
    const diagram = page.getByRole("img", { name: "Diagram" });
    await expect(diagram.first()).toBeVisible({ timeout: 20_000 });
    await expect
      .poll(() =>
        diagram.first().evaluate((img: HTMLImageElement) => img.complete && img.naturalWidth),
      )
      .toBeGreaterThan(0);
  } finally {
    await request.delete(`${serverUrl()}/api/v1/agent-sessions/${chat}`, {
      headers: { "X-Milepost-Actor": "e2e" },
    });
  }
});
