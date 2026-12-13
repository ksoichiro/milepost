import { devices, type APIRequestContext, type Page } from "@playwright/test";
import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { expect, test } from "./fixtures";
import { touchscreen } from "./touch";

// The owner's phone is an Android one, which this preset stands for.
test.use({ ...devices["Pixel 7"] });

function serverUrl(): string {
  return (
    process.env.MILEPOST_E2E_URL ??
    readFileSync(resolve(import.meta.dirname, "../test-results/e2e-url.txt"), "utf8")
  );
}

// A wide image like the two-shot sheets agents attach: fitted to a phone, it
// is much lower than the screen, so the top only shows after zooming in.
async function widePng(page: Page): Promise<Buffer> {
  const base64 = await page.evaluate(() => {
    const canvas = document.createElement("canvas");
    canvas.width = 1600;
    canvas.height = 600;
    const context = canvas.getContext("2d")!;
    context.fillStyle = "#3060c0";
    context.fillRect(0, 0, 1600, 600);
    context.fillStyle = "#ffffff";
    context.fillRect(0, 0, 1600, 60);
    return canvas.toDataURL("image/png").split(",")[1]!;
  });
  return Buffer.from(base64, "base64");
}

async function taskWithImageComment(request: APIRequestContext, image: Buffer): Promise<string> {
  const headers = { "X-Milepost-Actor": "e2e" };
  const created = await request.post(`${serverUrl()}/api/v1/projects/MOD/tasks`, {
    headers,
    data: { title: `image zoom ${Date.now()}` },
  });
  expect(created.ok()).toBeTruthy();
  const id = (await created.json()).display_id as string;
  const uploaded = await request.post(`${serverUrl()}/api/v1/tasks/${id}/images`, {
    headers: { ...headers, "Content-Type": "application/octet-stream" },
    data: image,
  });
  expect(uploaded.ok()).toBeTruthy();
  const imageId = (await uploaded.json()).id as string;
  const comment = await request.post(`${serverUrl()}/api/v1/tasks/${id}/comments`, {
    headers,
    data: { body: "", image_ids: [imageId] },
  });
  expect(comment.ok()).toBeTruthy();
  return id;
}

function pageScale(page: Page): Promise<number> {
  return page.evaluate(() => window.visualViewport?.scale ?? 1);
}

test("image dialog: a pinch on the header leaves the page unzoomed and the top is reachable", async ({
  page,
  request,
}) => {
  await page.goto("/");
  const id = await taskWithImageComment(request, await widePng(page));
  await page.goto(`/p/MOD/tasks/${id}`);
  const cdp = await page.context().newCDPSession(page);
  const pinch = (x: number, y: number) =>
    cdp.send("Input.synthesizePinchGesture", {
      x,
      y,
      scaleFactor: 2.5,
      gestureSourceType: "touch",
    });

  // The rest of the app stays zoomable; this also proves the gesture zooms.
  await pinch(200, 400);
  await expect.poll(() => pageScale(page)).toBeGreaterThan(1.5);

  const thumb = page.getByRole("button", { name: "Open image" });
  // A tap aims at layout coordinates, which miss on a zoomed page.
  await thumb.dispatchEvent("click");
  const dialog = page.getByRole("dialog");
  // The zoom the page had is dropped, so the full-screen dialog fits again.
  await expect.poll(() => pageScale(page)).toBe(1);

  const close = dialog.getByRole("button", { name: "Close" });
  const head = (await close.boundingBox())!;
  await pinch(head.x - 60, head.y + head.height / 2);
  await page.waitForTimeout(300);
  expect(await pageScale(page)).toBe(1);

  // At the maximum zoom the wide image is far taller than the area.
  for (let i = 0; i < 6; i++) await dialog.getByRole("button", { name: "Zoom in" }).tap();
  const image = dialog.getByRole("img", { name: "Attached image" });
  const area = (await image.locator("..").boundingBox())!;
  expect((await image.boundingBox())!.height).toBeGreaterThan(area.height);
  const finger = await touchscreen(page);
  const start = { x: area.x + area.width / 2, y: area.y + area.height / 2 };
  await finger.down(start);
  await finger.move({ x: start.x, y: start.y + area.height }, 10);
  await finger.up();

  // Panned as far down as it goes, the image's top edge meets the area's top.
  // offsetHeight is rounded to whole pixels and scaled by 8, hence the slack.
  await expect.poll(async () => (await image.boundingBox())!.y).toBeGreaterThanOrEqual(area.y);
  expect((await image.boundingBox())!.y).toBeLessThan(area.y + 8);
  await expect(close).toBeInViewport();
  await close.tap();
  await expect(dialog).toHaveCount(0);
});
