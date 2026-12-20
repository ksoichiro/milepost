import { expect, test } from "./fixtures";

test("the PWA does not answer OAuth navigations with its app shell", async ({ page }) => {
  await page.goto("/");
  await page.waitForFunction(() => navigator.serviceWorker.controller !== null);

  // Ensure the worker really does serve the app shell on ordinary navigation.
  const app = await page.reload();
  expect(app?.fromServiceWorker()).toBe(true);

  // These routes must reach the server even when OAuth is disabled on the
  // test instance. Its network fallback may still be HTML in that case.
  for (const path of [
    "/oauth/authorize?client_id=test",
    "/.well-known/oauth-authorization-server",
    "/.well-known/oauth-protected-resource/mcp",
  ]) {
    const response = await page.goto(path);
    expect(response?.fromServiceWorker(), path).toBe(false);
  }
});
