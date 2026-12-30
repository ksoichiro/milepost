import { existsSync, mkdirSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { expect, test } from "@playwright/test";
import { RunnerMachine, serverToken } from "./runner-machine";

let machine: RunnerMachine;
test.use({ actionTimeout: 10_000 });
const slow = { timeout: 30_000 };

test.beforeAll(async () => {
  machine = new RunnerMachine();
  await machine.start();
  // The first commit of a new repository needs an author on that machine.
  writeFileSync(
    join(machine.dir, "studio/.gitconfig"),
    "[user]\n\tname = milepost\n\temail = milepost@example.invalid\n",
  );
});
test.afterAll(() => machine.stop());

// No path is typed anywhere: the server and the runner agree on it.
test("runner repository: create, failure with a reason, wait for the runner", async ({ page }) => {
  test.setTimeout(180_000);
  const { code } = await machine.api<{ code: string }>("POST", "/runners", { name: "studio" });
  machine.register(code);
  machine.startRunner();
  await machine.api("PUT", "/runner-defaults", { runners: ["studio"] });
  for (const prefix of ["NEW", "BAD", "LATE"]) {
    await machine.api("POST", "/projects", { prefix, name: `Project ${prefix}` });
  }
  const repos = join(machine.dir, "studio/.milepost/repos");

  await page.goto(`${machine.url}/preferences#runners`);
  await page.getByRole("textbox", { name: "Access token" }).fill(serverToken);
  await page.getByRole("button", { name: "Save", exact: true }).click();
  await expect(
    page
      .getByRole("list", { name: "Runners", exact: true })
      .getByRole("listitem", { name: "studio" }),
  ).toContainText("Online", slow);

  const create = page.getByRole("button", { name: "Create repository" });
  await page.goto(`${machine.url}/p/NEW/settings`);
  await create.click();
  await expect(page.getByText("Repository found")).toBeVisible(slow);
  await expect(page.getByRole("textbox", { name: "Repository path on studio" })).toHaveValue(
    join(repos, "new"),
  );
  await expect(create).toHaveCount(0);
  expect(existsSync(join(repos, "new/.git"))).toBe(true);
  expect(existsSync(join(machine.dir, "server/.milepost/repos/new"))).toBe(false);

  mkdirSync(join(repos, "bad"));
  await page.goto(`${machine.url}/p/BAD/settings`);
  await create.click();
  await expect(page.getByRole("alert").filter({ hasText: "already exists" })).toBeVisible(slow);
  await page.reload();
  await expect(page.getByRole("alert").filter({ hasText: "already exists" })).toBeVisible(slow);
  await expect(create).toBeEnabled();
  expect(await machine.api("GET", "/projects/BAD/runners")).toEqual([]);

  await machine.stopRunner();
  await page.goto(`${machine.url}/p/LATE/settings`);
  const online = async () => {
    const runners = await machine.api<{ name: string; online: boolean }[]>("GET", "/runners");
    return runners.find((runner) => runner.name === "studio")?.online;
  };
  await expect.poll(online, { timeout: 60_000 }).toBe(false);
  await create.click();
  await expect(page.getByText(/Create repository: Waiting for a runner\./)).toBeVisible(slow);
  await expect(create).toHaveCount(0);
  machine.startRunner();
  await expect(page.getByText("Repository found")).toBeVisible({ timeout: 60_000 });
  expect(existsSync(join(repos, "late/.git"))).toBe(true);
});
