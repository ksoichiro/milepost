import { devices, type Page } from "@playwright/test";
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
  await expect(page.getByRole("region", { name: "Description" })).toBeVisible();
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

test("phone: the history buttons lead the bar and step back and forward", async ({ page }) => {
  await openProject(page);
  const bar = page.getByRole("banner").first();
  const back = bar.getByRole("button", { name: "Go back" });
  const forward = bar.getByRole("button", { name: "Go forward" });
  const menu = bar.getByRole("button", { name: "Project menu" });
  const [backBox, menuBox] = [await back.boundingBox(), await menu.boundingBox()];
  expect(backBox!.x).toBeLessThan(menuBox!.x);

  await rows(page).first().click();
  await expect(page).toHaveURL(/\/tasks\//);

  await back.click();
  await expect(page).not.toHaveURL(/\/tasks\//);
  await expect(rows(page).first()).toBeVisible();

  await forward.click();
  await expect(page).toHaveURL(/\/tasks\//);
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

// A task long enough to scroll, with a pull request row as wide as the ones
// agents record (repository, branch, session ID, status), which is wider than a
// phone.
async function taskWithWideRow(page: Page): Promise<string> {
  const headers = { "X-Milepost-Actor": "e2e" };
  const body = Array.from({ length: 80 }, (_, i) => `Line ${i + 1}`).join("\n");
  const created = await page.request.post("/api/v1/projects/MOD/tasks", {
    headers,
    data: { title: `wide row ${Date.now()}`, body },
  });
  expect(created.ok()).toBeTruthy();
  const id = (await created.json()).display_id as string;
  const linked = await page.request.post(`/api/v1/tasks/${id}/pull-requests`, {
    headers,
    data: {
      url: "https://github.com/example/some-repository/pull/12345",
      branch: "feature/a-rather-long-branch-name",
      agent_id: "01M836XHD8Y0ZFJ21WH422XCMD",
    },
  });
  expect(linked.ok()).toBeTruthy();
  return id;
}

// Scrolls the page to the end and checks that the bar keeps to its edge of
// what is on screen and the detail header stays reachable. Mobile browsers
// widen the layout viewport to fit content wider than the screen, and
// position: sticky then holds to that larger box, partly off screen.
async function expectBarsOnScreen(page: Page, edge: "top" | "bottom"): Promise<void> {
  await expect(page.getByRole("region", { name: "Pull requests" })).toBeVisible();
  const overflow = await page.evaluate(
    () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
  );
  expect(overflow).toBeLessThanOrEqual(0);

  await page.evaluate(() => window.scrollTo(0, document.documentElement.scrollHeight));
  // Measured against what is on screen (the visual viewport), not the layout
  // viewport that boundingBox and sticky positioning go by.
  const onScreen = (el: Element) => {
    const screen = window.visualViewport!;
    const r = el.getBoundingClientRect();
    return { top: r.top - screen.offsetTop, bottom: r.bottom - screen.offsetTop };
  };
  const placed = {
    scrolled: await page.evaluate(() => window.scrollY),
    height: await page.evaluate(() => window.visualViewport!.height),
    bar: await page.getByRole("banner").first().evaluate(onScreen),
    title: await page.getByRole("textbox", { name: "Task title" }).evaluate(onScreen),
  };
  expect(placed.scrolled).toBeGreaterThan(300);
  if (edge === "top") {
    expect(Math.abs(placed.bar.top)).toBeLessThanOrEqual(1);
  } else {
    expect(Math.abs(placed.bar.bottom - placed.height)).toBeLessThanOrEqual(1);
  }
  expect(placed.title.top).toBeGreaterThanOrEqual(0);
  expect(placed.title.bottom).toBeLessThanOrEqual(placed.height);
}

test("phone: a row wider than the screen leaves the top bar and header on screen", async ({
  page,
}) => {
  await openProject(page);
  const id = await taskWithWideRow(page);
  await page.goto(`/p/MOD/tasks/${id}?tab=detail`);
  await expectBarsOnScreen(page, "top");
});

// A fenced code block with one line far wider than the screen, like a warning
// message pasted as a single line. It must wrap inside the pane instead of
// widening the page.
test("phone: a long code line does not widen the page", async ({ page }) => {
  await openProject(page);
  const long = "world.structures.forgotten_library is disabled: ".repeat(12).trim();
  const body = ["Intro", "", "```", long, "```", "", "After"].join("\n");
  const created = await page.request.post("/api/v1/projects/MOD/tasks", {
    headers: { "X-Milepost-Actor": "e2e" },
    data: { title: `long code ${Date.now()}`, body },
  });
  expect(created.ok()).toBeTruthy();
  const id = (await created.json()).display_id as string;
  await page.goto(`/p/MOD/tasks/${id}?tab=detail`);
  await expect(page.getByText("After")).toBeVisible();
  const overflow = await page.evaluate(
    () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
  );
  expect(overflow).toBeLessThanOrEqual(0);
});

test("phone: the detail header stays below the top bar while scrolling", async ({ page }) => {
  await openProject(page);
  await rows(page).first().click();
  await expect(page).toHaveURL(/\/tasks\//);

  const topbar = await page.getByRole("banner").first().boundingBox();
  expect(topbar).not.toBeNull();
  await expectHeaderPinned(page, topbar!.height);
});

test("phone: every action of the detail header is on screen and Move opens", async ({ page }) => {
  await openProject(page);
  await page.goto("/p/MOD/tasks/MOD-2?tab=detail");
  const names = ["Back", "Start agent", "Refine", "Copy ID", "Move"];
  const width = page.viewportSize()!.width;
  for (const name of names) {
    const button = page.getByRole("button", { name, exact: true });
    // Polled because Start agent appears only once the agent status has loaded,
    // which moves the buttons after it.
    await expect
      .poll(async () => {
        const box = await button.boundingBox();
        return box !== null && box.x >= 0 && box.x + box.width <= width;
      })
      .toBe(true);
  }

  await page.getByRole("button", { name: "Move", exact: true }).click({ timeout: 5000 });
  await expect(page.getByRole("dialog", { name: /^Move/ })).toBeVisible();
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

test("phone: label picker rows in the bottom sheet are at least 40px tall", async ({ page }) => {
  await openProject(page);
  await page.goto("/p/MOD/tasks/MOD-1?tab=detail");
  await page.getByRole("button", { name: /^Labels:/ }).click();
  const sheet = page.getByRole("dialog", { name: "Labels" });
  await sheet.getByRole("combobox", { name: "Filter or create a label" }).fill(`row-${Date.now()}`);
  const box = await sheet.getByRole("option", { name: /^Create / }).boundingBox();
  expect(box!.height).toBeGreaterThanOrEqual(40);
});

test.describe("phone: the bar at the bottom", () => {
  test.beforeEach(async ({ page }) => {
    // Set before the app loads, as the Preferences screen would keep it.
    await page.addInitScript(() => {
      const key = Object.keys(localStorage).find((k) => k.endsWith("milepost.preferences.v1"));
      const stored = key === undefined ? {} : JSON.parse(localStorage.getItem(key) ?? "{}");
      localStorage.setItem(
        key ?? "milepost.preferences.v1",
        JSON.stringify({ ...stored, topbarBottom: true }),
      );
    });
  });

  test("the bar sits at the bottom edge and the project menu opens upward", async ({ page }) => {
    await openProject(page);
    const viewport = page.viewportSize();
    const bar = await page.getByRole("banner").first().boundingBox();
    expect(bar).not.toBeNull();
    expect(bar!.y + bar!.height).toBeGreaterThanOrEqual(viewport!.height - 1);

    const trigger = page.getByRole("button", { name: "Project menu" });
    await trigger.click();
    const menu = page.getByRole("menu");
    await expect(menu).toBeVisible();
    const menuBox = await menu.boundingBox();
    expect(menuBox!.y + menuBox!.height).toBeLessThanOrEqual(bar!.y + 1);
  });

  test("the history buttons keep their place before the project menu", async ({ page }) => {
    await openProject(page);
    const bar = page.getByRole("banner").first();
    const back = await bar.getByRole("button", { name: "Go back" }).boundingBox();
    const menu = await bar.getByRole("button", { name: "Project menu" }).boundingBox();
    expect(back!.x).toBeLessThan(menu!.x);
  });

  test("the floating buttons and toast stay above the bar", async ({ page }) => {
    await openProject(page);
    const bar = await page.getByRole("banner").first().boundingBox();
    const fab = page.getByRole("button", { name: "New task" });
    const fabBox = await fab.boundingBox();
    expect(fabBox!.y + fabBox!.height).toBeLessThanOrEqual(bar!.y);
    await fab.click({ trial: true, timeout: 2000 });

    await page.route("**/api/v1/projects/*/tasks", (route) =>
      route.request().method() === "POST"
        ? route.fulfill({ status: 500, contentType: "application/json", body: "{}" })
        : route.fallback(),
    );
    await fab.click();
    const title = page.getByRole("textbox", { name: "Title" });
    await title.fill("Never created");
    await title.press("Enter");
    const toasts = page.getByRole("list", { name: "Notifications" });
    await expect(toasts).toBeVisible();
    const toastBox = await toasts.boundingBox();
    expect(toastBox!.y + toastBox!.height).toBeLessThanOrEqual(bar!.y);
  });

  test("the detail header sticks to the top of the window", async ({ page }) => {
    await openProject(page);
    await rows(page).first().click();
    await expect(page).toHaveURL(/\/tasks\//);
    await expectHeaderPinned(page, 0);
  });

  test("a row wider than the screen leaves the bar and header on screen", async ({ page }) => {
    await openProject(page);
    const id = await taskWithWideRow(page);
    await page.goto(`/p/MOD/tasks/${id}?tab=detail`);
    await expectBarsOnScreen(page, "bottom");
  });

  test("the Ask tab has no page scroll and its dock sits above the bar", async ({ page }) => {
    await openProject(page);
    await rows(page).first().click();
    await expect(page).toHaveURL(/\/tasks\//);
    await page.getByRole("tab", { name: "Ask" }).click();

    const question = page.getByRole("textbox", { name: "Question" });
    await expect(question).toBeInViewport();
    const bar = await page.getByRole("banner").first().boundingBox();
    const box = await question.boundingBox();
    expect(box!.y + box!.height).toBeLessThanOrEqual(bar!.y);
    const overflow = await page.evaluate(
      () => document.documentElement.scrollHeight - window.innerHeight,
    );
    expect(overflow).toBeLessThanOrEqual(1);
  });
});

test("phone: a long project list scrolls inside the project menu", async ({ page }) => {
  // Fake extra projects in the list response instead of creating them, which
  // would stay in the database shared by every spec.
  await page.route("**/api/v1/projects", async (route) => {
    if (route.request().method() !== "GET") return route.fallback();
    const response = await route.fetch();
    const list = (await response.json()) as Array<Record<string, unknown>>;
    const extra = Array.from({ length: 14 }, (_, i) => ({
      ...list[0],
      id: `fake-${i}`,
      prefix: `FK${String.fromCharCode(65 + i)}`,
      name: `Extra project ${i}`,
      inbox: false,
    }));
    await route.fulfill({ response, json: [...list, ...extra] });
  });
  await openProject(page);
  await page.getByRole("banner").first().getByRole("button", { name: "Project menu" }).click();
  const menu = page.getByRole("menu");
  await expect(menu).toBeVisible();
  const viewport = page.viewportSize()!;
  const box = await menu.boundingBox();
  expect(box!.y + box!.height).toBeLessThanOrEqual(viewport.height);

  const settings = menu.getByRole("menuitem", { name: /Settings/ });
  await settings.scrollIntoViewIfNeeded();
  const settingsBox = await settings.boundingBox();
  expect(settingsBox!.y + settingsBox!.height).toBeLessThanOrEqual(viewport.height);
});

test("phone: a Preferences section opened by its URL is not hidden under the bar", async ({
  page,
}) => {
  await page.goto("/preferences#work-kinds");
  await expect(page.getByLabel("Claude Code refine model")).toBeEnabled();
  const heading = page.getByRole("heading", { level: 2, name: "Work kinds" });
  await expect(heading).toBeInViewport();

  const bar = await page.getByRole("banner").boundingBox();
  const barEnd = (bar?.y ?? 0) + (bar?.height ?? 0);
  await expect.poll(async () => (await heading.boundingBox())?.y).toBeGreaterThanOrEqual(barEnd);
  expect((await heading.boundingBox())?.y).toBeLessThan(barEnd + 60);
});

test("phone: long paths and versions wrap inside Preferences", async ({ page }) => {
  // Neither value has a space to wrap at.
  const path = `/Users/someone/${"a-long-directory-name/".repeat(6)}claude`;
  const version = `2.0.0-${"build".repeat(20)}`;
  await page.route("**/api/v1/binaries", async (route) => {
    const response = await route.fetch();
    const body = await response.json();
    body.binaries = [{ name: "claude", available: true, path, version }];
    await route.fulfill({ response, json: body });
  });
  await page.route("**/api/v1/runners", async (route) => {
    const response = await route.fetch();
    const body = await response.json();
    body[0].capabilities.tools = { claude: { found: true, version, signed_in: true } };
    await route.fulfill({ response, json: body });
  });
  await page.goto("/preferences#runners");

  const binary = page.getByRole("group", { name: "Claude Code", exact: true });
  const tools = page.getByRole("list", { name: "Tools of This server" });
  for (const text of [
    binary.getByText(path),
    binary.getByText(version),
    tools.getByText(`claude ${version}`),
  ]) {
    await expect(text).toBeVisible();
    // The painted text, which can be wider than the box of its element.
    const right = await text.evaluate((element) => {
      const range = document.createRange();
      range.selectNodeContents(element);
      const parent = element.parentElement!.getBoundingClientRect();
      return range.getBoundingClientRect().right - parent.right;
    });
    expect(right).toBeLessThanOrEqual(1);
  }
});
