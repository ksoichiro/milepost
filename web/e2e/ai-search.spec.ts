import { expect, openProject, test } from "./fixtures";

// Each search runs the stub claude twice (translate, then judge), a second each.
const searchTimeout = { timeout: 20_000 };

test("AI search: picks with reasons, save as a chip, run it again from the chip and the palette", async ({
  page,
}) => {
  await openProject(page);
  // A name no earlier attempt of a retried test can have left behind.
  const name = `ai-${Date.now()}`;
  const reason = page.getByText("It reworks the boss arena.");

  await page.getByRole("button", { name: "AI search", exact: true }).click();
  const row = page.getByRole("region", { name: "AI search" });
  await row
    .getByRole("textbox", { name: "Describe the tasks to find" })
    .fill("P0 tasks about the boss");
  await row.getByRole("button", { name: "Search", exact: true }).click();

  // The filter part goes to the filter box, the rest is judged by the AI.
  await expect(reason).toBeVisible(searchTimeout);
  await expect(page).toHaveURL(/q=priority%3AP0/);
  await expect(page.getByText("Rework the boss arena trigger")).toBeVisible();
  await expect(page.getByText("Crash when opening the map near the portal")).toHaveCount(0);
  await expect(row.getByText("Judged by reading the tasks: about the boss")).toBeVisible();

  await row.getByRole("button", { name: "Save", exact: true }).click();
  await row.getByRole("textbox", { name: "Search name" }).fill(name);
  await row.getByRole("button", { name: "Save", exact: true }).click();
  await expect(row.getByText("Saved.")).toBeVisible();
  const chip = page.getByRole("button", { name, exact: true });
  await expect(chip).toBeVisible();

  // Closing the row brings the whole list back.
  await row.getByRole("button", { name: "Close AI search" }).click();
  await expect(row).toHaveCount(0);
  await page.goto("/p/MOD");
  await expect(page.getByText("Crash when opening the map near the portal")).toBeVisible();

  // The chip runs the AI again.
  await chip.click();
  await expect(reason).toBeVisible(searchTimeout);
  await expect(page).toHaveURL(/ai=/);
  await expect(chip).toHaveAttribute("aria-pressed", "true");

  // So does the palette, from another page.
  await page.goto("/p/MOD/labels");
  await expect(page.getByRole("heading", { name: /Labels/ })).toBeVisible();
  await page.keyboard.press("Control+k");
  const palette = page.getByRole("dialog", { name: "Command palette" });
  await palette.getByRole("combobox").fill(`>${name}`);
  await palette.getByRole("option", { name: `Filter: ${name}` }).click();
  await expect(page).toHaveURL(/\/p\/MOD\?.*ai=/);
  await expect(reason).toBeVisible(searchTimeout);

  await page.getByRole("button", { name: "Edit" }).click();
  await page.getByRole("button", { name: `Delete ${name}` }).click();
  await expect(page.getByRole("button", { name, exact: true })).toHaveCount(0);

  // The Refine screen sums up the recorded runs.
  await page.goto("/p/MOD/refine");
  const conditions = page.getByRole("list", { name: "Conditions" });
  await expect(conditions.getByText("P0 tasks about the boss").first()).toBeVisible();
  await expect(conditions.getByText("priority:P0").first()).toBeVisible();
  const picked = page.getByRole("list", { name: "AI picked searches" });
  await expect(picked.getByText("Judged: about the boss").first()).toBeVisible();
  await picked.getByText("Picked tasks").first().click();
  await expect(picked.getByText("It reworks the boss arena.").first()).toBeVisible();
});
