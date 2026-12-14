import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { type Page } from "@playwright/test";
import { expect, test } from "./fixtures";

function serverUrl(): string {
  return (
    process.env.MILEPOST_E2E_URL ??
    readFileSync(resolve(import.meta.dirname, "../test-results/e2e-url.txt"), "utf8")
  );
}

// Records a short WebM of a square moving across a canvas, in the page, so the
// test needs no binary fixture. Playwright's Chromium decodes WebM but not
// H.264, which is why the clip is not an MP4.
async function recordWebm(page: Page): Promise<Buffer> {
  const base64 = await page.evaluate(async () => {
    const canvas = document.createElement("canvas");
    canvas.width = 320;
    canvas.height = 240;
    const context = canvas.getContext("2d")!;
    const recorder = new MediaRecorder(canvas.captureStream(30), { mimeType: "video/webm" });
    const chunks: Blob[] = [];
    recorder.ondataavailable = (event) => chunks.push(event.data);
    const stopped = new Promise<void>((done) => (recorder.onstop = () => done()));
    recorder.start();
    const started = performance.now();
    await new Promise<void>((done) => {
      function draw() {
        const t = (performance.now() - started) / 1000;
        context.fillStyle = "#fff";
        context.fillRect(0, 0, 320, 240);
        context.fillStyle = "#d00";
        context.fillRect(10 + t * 250, 90, 50, 50);
        if (t < 1.2) requestAnimationFrame(draw);
        else done();
      }
      draw();
    });
    recorder.stop();
    await stopped;
    const bytes = new Uint8Array(await new Blob(chunks).arrayBuffer());
    let binary = "";
    for (const byte of bytes) binary += String.fromCharCode(byte);
    return btoa(binary);
  });
  return Buffer.from(base64, "base64");
}

test("a video attached to a comment becomes four frame thumbnails", async ({ page, request }) => {
  await page.goto("/");
  const created = await request.post(`${serverUrl()}/api/v1/projects/MOD/tasks`, {
    headers: { "X-Milepost-Actor": "e2e" },
    data: { title: `video frames ${Date.now()}` },
  });
  expect(created.ok()).toBeTruthy();
  const id = (await created.json()).display_id as string;
  const webm = await recordWebm(page);

  await page.goto(`/p/MOD/tasks/${id}`);
  await page
    .locator('input[type="file"]')
    .last()
    .setInputFiles({ name: "move.webm", mimeType: "video/webm", buffer: webm });

  for (let n = 1; n <= 4; n += 1) {
    await expect(page.getByRole("img", { name: `move-frame-${n}.jpg` })).toBeVisible();
  }
  await expect(page.getByText("Uploading…")).toHaveCount(0);

  const comment = page.getByRole("textbox", { name: "Comment" });
  await comment.fill("see the frames");
  await comment.press("ControlOrMeta+Enter");
  // The comment keeps the four frames as images. A thumbnail fetches only when
  // it is near the viewport, and until then it is a "Loading image…" box, not
  // an "Open image" button. The frames can sit below the fold, so scroll each
  // box that is still loading into view instead of waiting for it to come by.
  const thumbnails = page.getByRole("button", { name: "Open image" });
  await expect(async () => {
    const loading = page.getByText("Loading image…");
    for (const box of await loading.all()) await box.scrollIntoViewIfNeeded();
    await expect(thumbnails).toHaveCount(4, { timeout: 1_000 });
  }).toPass({ timeout: 20_000 });
});
