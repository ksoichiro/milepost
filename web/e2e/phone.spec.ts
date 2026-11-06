import { devices } from "@playwright/test";
import { expect, expectHeaderPinned, openProject, rows, test } from "./fixtures";

// The device preset names WebKit as its browser; the flows run on Chromium.
const iphone: Partial<(typeof devices)[string]> = { ...devices["iPhone 14"] };
delete iphone.defaultBrowserType;
test.use(iphone);

test("phone: stacked rows, detail page, back, floating button", async ({ page }, testInfo) => {
  // Unique per attempt: the database keeps what an earlier attempt created.
  const created = `Created on the phone ${Date.now()}-${testInfo.retry}`;
  await openProject(page);

  const first = rows(page).first();
  await expect(first).toHaveAttribute("data-layout", "stacked");

  await first.click();
  await expect(page).toHaveURL(/\/tasks\//);
  await expect(page.getByRole("textbox", { name: "Body", exact: true })).toBeVisible();
  // The list is replaced by the detail below 1024px.
  await expect(rows(page)).toHaveCount(0);

  await page.goBack();
  await expect(page).not.toHaveURL(/\/tasks\//);
  await expect(rows(page).first()).toBeVisible();

  await page.getByRole("button", { name: "New task" }).click();
  const title = page.getByRole("textbox", { name: "Title" });
  await expect(title).toBeVisible();
  await title.fill(created);
  await title.press("Enter");
  await expect(rows(page).filter({ hasText: created })).toHaveCount(1);
});

test("phone: a toast that stays leaves the floating button reachable", async ({ page }) => {
  await openProject(page);
  // A failed create raises an error toast, which stays until dismissed.
  await page.route("**/api/v1/projects/*/tasks", (route) =>
    route.request().method() === "POST"
      ? route.fulfill({ status: 500, contentType: "application/json", body: "{}" })
      : route.fallback(),
  );
  const fab = page.getByRole("button", { name: "New task" });
  await fab.click();
  const title = page.getByRole("textbox", { name: "Title" });
  await title.fill("Never created");
  await title.press("Enter");
  const toasts = page.getByRole("list", { name: "Notifications" });
  await expect(toasts).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(title).toBeHidden();

  const toastBox = await toasts.boundingBox();
  const fabBox = await fab.boundingBox();
  expect(toastBox).not.toBeNull();
  expect(fabBox).not.toBeNull();
  expect(toastBox!.y + toastBox!.height).toBeLessThanOrEqual(fabBox!.y);
  // Throws when another element would receive the tap.
  await fab.click({ trial: true, timeout: 2000 });

  // The Ask button stacked above it stays reachable too.
  const ask = page.getByRole("link", { name: "Ask about this project" });
  const askBox = await ask.boundingBox();
  expect(askBox).not.toBeNull();
  expect(askBox!.y + askBox!.height).toBeLessThanOrEqual(fabBox!.y - 12);
  expect(toastBox!.y + toastBox!.height).toBeLessThanOrEqual(askBox!.y);
  await ask.click({ trial: true, timeout: 2000 });
});

test("phone: the detail header stays below the top bar while scrolling", async ({ page }) => {
  await openProject(page);
  await rows(page).first().click();
  await expect(page).toHaveURL(/\/tasks\//);

  const topbar = await page.getByRole("banner").first().boundingBox();
  expect(topbar).not.toBeNull();
  await expectHeaderPinned(page, topbar!.height);
});

test("phone: the Ask tab has no page scroll, only the timeline scrolls", async ({ page }) => {
  await openProject(page);
  await rows(page).first().click();
  await expect(page).toHaveURL(/\/tasks\//);
  await page.getByRole("tab", { name: "Ask" }).click();

  const question = page.getByRole("textbox", { name: "Question" });
  await expect(question).toBeInViewport();
  // The page fits the window, so a swipe cannot move the header or the dock.
  const overflow = await page.evaluate(
    () => document.documentElement.scrollHeight - window.innerHeight,
  );
  expect(overflow).toBeLessThanOrEqual(1);
});
