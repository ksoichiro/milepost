import { devices, type APIRequestContext, type Page } from "@playwright/test";
import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { expect, test } from "./fixtures";

function serverUrl(): string {
  return (
    process.env.FUDA_E2E_URL ??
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
  const headers = { "X-Fuda-Actor": "e2e" };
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
  }

  // The broken fence stays a code block and the text after it still renders.
  await expect(page.locator("pre code.language-mermaid", { hasText: "A -->" })).toBeVisible();
  await expect(page.getByText("After the broken one")).toBeVisible();

  // Clicking the diagram cannot reach the page either.
  await diagrams.last().click();
  expect(
    await page.evaluate(() => (window as unknown as { pwned?: number }).pwned),
  ).toBeUndefined();
  expect(
    await page.locator("main svg[id^='fuda-mermaid'], body > [id^='dfuda-mermaid']").count(),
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
