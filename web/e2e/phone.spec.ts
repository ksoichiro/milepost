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

test("phone: the detail header stays below the top bar while scrolling", async ({ page }) => {
  await openProject(page);
  await rows(page).first().click();
  await expect(page).toHaveURL(/\/tasks\//);

  const topbar = await page.getByRole("banner").first().boundingBox();
  expect(topbar).not.toBeNull();
  await expectHeaderPinned(page, topbar!.height);
});
