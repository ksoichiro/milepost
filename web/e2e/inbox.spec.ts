import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { expect, rowOf, test } from "./fixtures";

function serverUrl(): string {
  return (
    process.env.MILEPOST_E2E_URL ??
    readFileSync(resolve(import.meta.dirname, "../test-results/e2e-url.txt"), "utf8")
  );
}

const headers = { "X-Milepost-Actor": "e2e" };

test("inbox: flag a project, add from the palette, sort out, move back and sort", async ({
  page,
  request,
}, testInfo) => {
  // A retry finds the project an earlier attempt created. The prefix sorts
  // after MOD, which "/" opens for the other specs.
  const created = await request.post(`${serverUrl()}/api/v1/projects`, {
    headers,
    data: { prefix: "XIN", name: "Inbox" },
  });
  expect([201, 409]).toContain(created.status());

  try {
    await page.goto("/p/XIN/settings");
    const flag = page.getByRole("checkbox", { name: "Use as inbox" });
    // Controlled by the saved project, so it turns on once the server answers.
    await flag.click();
    await expect(flag).toBeChecked();
    await expect(page.getByRole("button", { name: "Archive project" })).toBeDisabled();

    // From another project's page, without switching to the inbox.
    const title = `inbox flow ${Date.now()}-${testInfo.retry}`;
    await page.goto("/p/MOD");
    await expect(page.getByRole("option").first()).toBeVisible();
    await page.getByRole("button", { name: /^Search/ }).click();
    await page.getByRole("option", { name: "Add to inbox" }).click();
    const sheet = page.getByRole("dialog", { name: "New task in Inbox" });
    await sheet.getByLabel("Title").fill(title);
    await sheet.getByLabel("Title").press("Enter");
    await expect(sheet).toBeHidden();
    await expect(page).toHaveURL(/\/p\/MOD/);

    // The rail's project menu lists the inbox first.
    await page.getByRole("navigation", { name: "Projects" }).getByRole("button").click();
    const menu = page.getByRole("menu");
    await expect(menu.getByRole("menuitem").first()).toHaveAttribute("href", /\/p\/XIN$/);
    await page.keyboard.press("Escape");

    const found = await request.get(`${serverUrl()}/api/v1/search`, {
      params: { q: title },
    });
    expect(found.ok()).toBeTruthy();
    const { hits } = (await found.json()) as {
      hits: { task: { display_id: string; prefix: string } }[];
    };
    const id = hits.find((hit) => hit.task.prefix === "XIN")?.task.display_id;
    expect(id).toBeTruthy();
    const moved = await request.post(`${serverUrl()}/api/v1/tasks/${id}/project`, {
      headers,
      data: { project: "TOYS" },
    });
    expect(moved.ok()).toBeTruthy();
    const newId = (await moved.json()).task.display_id as string;

    await page.goto("/p/XIN");
    const sorted = page.getByRole("region", { name: "Sorted recently" });
    await expect(sorted).toContainText(`${id} → ${newId}`);
    await sorted.getByRole("button", { name: `Move ${newId} back to the inbox` }).click();
    await expect(sorted.getByText(title)).toBeHidden();
    // Back in the inbox under a new ID.
    await expect(page.getByRole("option").filter({ hasText: title })).toBeVisible();
    await expect(rowOf(page, id ?? "")).toHaveCount(0);

    // Sorting it moves it out again, rewritten (the stub claude picks TOYS).
    const back = page.getByRole("option").filter({ hasText: title });
    await back.getByRole("button", { name: /^Sort / }).click();
    // The list polls a running sort every 3 seconds.
    await expect(back).toHaveCount(0, { timeout: 15_000 });
    await expect(sorted).toContainText("Sorted toy request");
  } finally {
    // Later specs open "/" and expect MOD, the first project by prefix.
    await request.patch(`${serverUrl()}/api/v1/projects/XIN`, {
      headers,
      data: { inbox: false },
    });
  }
});
