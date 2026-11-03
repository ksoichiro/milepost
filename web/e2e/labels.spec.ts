import { expect, openProject, test } from "./fixtures";

test("labels: create from the picker, filter by the chip, delete on the Labels page", async ({
  page,
}) => {
  await openProject(page);
  // A name no earlier attempt of a retried test can have left behind.
  const name = `e2e-${Date.now()}`;

  await page.goto("/p/MOD/tasks/MOD-1");
  const detail = page.getByRole("region", { name: "Task MOD-1" });
  await expect(detail.getByRole("textbox", { name: "Task title" })).toBeVisible();

  await detail.getByRole("button", { name: /^Labels:/ }).click();
  await page.getByRole("combobox", { name: "Filter or create a label" }).fill(name);
  await page.keyboard.press("Enter");
  const chip = detail.getByRole("link", { name });
  await expect(chip).toBeVisible();

  // The chip opens the task list filtered by the label.
  await chip.click();
  await expect(page).toHaveURL(new RegExp(`q=label%3A${name}`));
  await expect(page.getByRole("option")).toHaveCount(1);

  await page.goto("/p/MOD/labels");
  const row = page.getByRole("listitem").filter({ has: page.getByRole("link", { name }) });
  await expect(row.getByText("1 open · 0 done")).toBeVisible();
  await row.getByRole("link", { name }).click();
  await expect(page).toHaveURL(new RegExp(`q=label%3A${name}`));

  await page.goto("/p/MOD/labels");
  await row.getByRole("button", { name: "Delete" }).click();
  await page.getByRole("alertdialog").getByRole("button", { name: "Delete label" }).click();
  await expect(row).toHaveCount(0);

  // The label is gone from the task too.
  await page.goto("/p/MOD/tasks/MOD-1");
  await expect(detail.getByRole("link", { name })).toHaveCount(0);
});
