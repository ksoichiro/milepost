import { expect, test } from "./fixtures";

// The production build registers a service worker, and requests it handles
// bypass page.route. Blocking it keeps the stubbed stylesheets reachable.
test.use({ serviceWorkers: "block" });

const OK_URL = "https://fonts.test/ok.css";
const MISSING_URL = "https://fonts.test/missing.css";

test("fonts: a stylesheet URL loads and a bad one shows the error", async ({ page }) => {
  await page.route(OK_URL, (route) =>
    route.fulfill({
      status: 200,
      contentType: "text/css",
      headers: { "access-control-allow-origin": "*" },
      body: '@font-face { font-family: "MilepostTest"; src: local("Arial"); }',
    }),
  );
  await page.route(MISSING_URL, (route) =>
    route.fulfill({
      status: 404,
      contentType: "text/css",
      headers: { "access-control-allow-origin": "*" },
      body: "",
    }),
  );

  await page.goto("/preferences");
  const input = page.getByLabel("Text font stylesheet URL");
  const link = page.locator('link[data-milepost-font="sans"]');
  const error = page.getByText("Could not load this stylesheet");

  // The typed URL is applied after a 500 ms wait, so these assertions poll.
  await input.fill(OK_URL);
  await expect(link).toHaveAttribute("href", OK_URL);
  await expect(error).toHaveCount(0);

  await input.fill(MISSING_URL);
  await expect(error).toBeVisible();

  await input.fill("");
  await expect(link).toHaveCount(0);
  await expect(error).toHaveCount(0);
});
