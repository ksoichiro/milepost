import { expect, test } from "@playwright/test";
import { RunnerMachine, serverToken } from "./runner-machine";

let machine: RunnerMachine;
test.use({ actionTimeout: 10_000 });
const slow = { timeout: 30_000 };

test.beforeAll(async () => {
  machine = new RunnerMachine();
  await machine.start();
});
test.afterAll(() => machine.stop());

// The whole life of a runner from the browser: only the two runner commands are
// typed on the other machine.
test("runners: add one, start an agent on it, wait while it is away, finish", async ({ page }) => {
  test.setTimeout(180_000);
  await machine.api("POST", "/projects", { prefix: "ABC", name: "Demo" });
  await machine.api("POST", "/projects/ABC/tasks", { title: "First" });
  await machine.api("POST", "/projects/ABC/tasks", { title: "Second" });

  await page.goto(`${machine.url}/preferences#runners`);
  await page.getByRole("textbox", { name: "Access token" }).fill(serverToken);
  await page.getByRole("button", { name: "Save", exact: true }).click();
  await page.getByRole("button", { name: "Add runner" }).click();
  await page.getByRole("textbox", { name: "Name" }).fill("studio");
  await page.getByRole("button", { name: "Create" }).click();
  const dialog = page.getByRole("dialog", { name: "Connect studio" });
  await expect(dialog.getByText(`milepost runner register --url ${machine.url}/`)).toBeVisible();
  const code = await dialog.locator("code").nth(1).innerText();
  machine.register(code);
  machine.startRunner();
  await expect(dialog.getByRole("status")).toContainText("Online", slow);
  await dialog.getByRole("button", { name: "Done" }).click();
  const row = page
    .getByRole("list", { name: "Runners", exact: true })
    .getByRole("listitem", { name: "studio" });
  await expect(row).toContainText("claude 2.0.0", slow);
  await expect(row).toContainText(/CPU \d+%.*Memory [\d.]+ of [\d.]+ GB/, slow);
  const limit = row.getByRole("spinbutton", { name: "Most agents working at once on studio" });
  await limit.fill("1");
  await limit.press("Enter");
  await expect(row).toContainText("0 of 1 agents working");

  await page.goto(`${machine.url}/p/ABC/settings`);
  await page.getByRole("combobox", { name: "Add a runner to this project" }).click();
  await page.getByRole("option", { name: /studio/ }).click();
  await page.getByRole("textbox", { name: "Repository path on studio" }).fill(machine.repo);
  await page.getByRole("button", { name: "Add", exact: true }).click();
  await expect(page.getByText("Repository found")).toBeVisible(slow);

  await page.goto(`${machine.url}/p/ABC/tasks/ABC-1`);
  await page.getByRole("button", { name: "Start agent" }).click();
  await page.getByRole("textbox", { name: "Prompt" }).fill("STUB-ASK");
  await page.getByRole("button", { name: "Start", exact: true }).click();
  await expect(page.getByText("Which color?")).toBeVisible(slow);
  await expect(page.getByTitle("Runs on studio")).toBeVisible();
  await page.getByRole("button", { name: "Blue", exact: true }).click();
  await page.getByRole("button", { name: "Submit", exact: true }).click();
  await expect(page.getByText("Chosen: Blue")).toBeVisible(slow);

  await machine.stopRunner();
  machine.sleepHosts();
  await page.goto(`${machine.url}/p/ABC/tasks/ABC-2`);
  await page.getByRole("button", { name: "Start agent" }).click();
  await page.getByRole("textbox", { name: "Prompt" }).fill("STUB-ASK");
  await page.getByRole("button", { name: "Start", exact: true }).click();
  await expect(page.getByText(/Waiting for a runner\. studio is offline since/)).toBeVisible({
    timeout: 60_000,
  });
  await page.goto(`${machine.url}/preferences#runners`);
  const waiting = page.getByRole("list", { name: "Waiting for a runner" });
  await expect(waiting.getByRole("link", { name: "ABC-2" })).toBeVisible(slow);
  await waiting.getByRole("button", { name: "Cancel Start agent ABC-2" }).click();
  await expect(waiting).toHaveCount(0, slow);

  await page.goto(`${machine.url}/p/ABC/tasks/ABC-1?tab=agent`);
  await page.getByRole("textbox", { name: /message/i }).fill("Also update the tests");
  await page.getByRole("button", { name: "Send", exact: true }).click();
  const undelivered = page.getByRole("region", { name: "Messages waiting for delivery" });
  await expect(undelivered.getByText("Also update the tests")).toBeVisible(slow);
  await expect(page.getByRole("textbox", { name: /message/i })).toHaveValue("");
  await undelivered.getByRole("button", { name: "Withdraw Also update the tests" }).click();
  await expect(undelivered).toHaveCount(0, slow);
  machine.wakeHosts();

  await page.getByRole("button", { name: "Finish", exact: true }).click();
  await expect(
    page.getByRole("dialog").getByText(/Commits that were not pushed stay on that machine/),
  ).toBeVisible(slow);
  await page.getByRole("button", { name: "Finish without merging" }).click();
  await expect(page.getByRole("dialog")).toHaveCount(0, slow);

  machine.startRunner();
  await expect(page.getByText("Finished", { exact: true }).first()).toBeVisible({
    timeout: 60_000,
  });
});
