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

test("labels: picker rows are styled options with an arrow cursor and a hover background", async ({
  page,
}) => {
  await openProject(page);
  await page.goto("/p/MOD/tasks/MOD-1");
  const detail = page.getByRole("region", { name: "Task MOD-1" });
  await expect(detail.getByRole("textbox", { name: "Task title" })).toBeVisible();

  await detail.getByRole("button", { name: /^Labels:/ }).click();
  // A filter no label matches leaves the single "Create" row.
  await page.getByRole("combobox", { name: "Filter or create a label" }).fill(`row-${Date.now()}`);
  const option = page.getByRole("option", { name: /^Create / });
  await option.hover();
  // Same as the status and priority popovers: an arrow, not a text cursor.
  await expect(option).toHaveCSS("cursor", "default");
  await expect(option).not.toHaveCSS("padding-left", "0px");
  await expect(option).toHaveAttribute("data-active", "true");
  await expect(option).not.toHaveCSS("background-color", "rgba(0, 0, 0, 0)");
});
