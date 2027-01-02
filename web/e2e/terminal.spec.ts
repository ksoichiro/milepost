import { execFileSync } from "node:child_process";
import { existsSync, mkdirSync } from "node:fs";
import { join } from "node:path";
import { devices, expect, type Page, test } from "@playwright/test";
import { RunnerMachine, serverToken, until } from "./runner-machine";

// Terminals need a server with a token, which the shared server has not. This
// one also has a second machine.
let machine: RunnerMachine;
let local = "";
test.use({ actionTimeout: 10_000 });
const slow = { timeout: 30_000 };

test.beforeAll(async () => {
  machine = new RunnerMachine();
  machine.shell = "/bin/sh";
  await machine.start();
  local = join(machine.dir, "server/src/here");
  mkdirSync(local, { recursive: true });
  execFileSync("git", ["init", "-q", "-b", "main"], { cwd: local });
  const { code } = await machine.api<{ code: string }>("POST", "/runners", { name: "studio" });
  machine.register(code);
  machine.startRunner();
  await machine.api("POST", "/projects", { prefix: "HERE", name: "Here", repo_path: local });
  await machine.api("POST", "/projects", { prefix: "FAR", name: "Far" });
  await machine.api("POST", "/projects/FAR/tasks", { title: "Look around" });
  await machine.api("PUT", "/projects/FAR/runners", {
    runners: [{ runner: "studio", repo_path: machine.repo }],
  });
});

test.afterAll(async () => {
  // A terminal outlives the server and the runner by design.
  await endAll();
  await machine.stop();
});

type Open = { terminals: { id: string; runner: string }[] | null };

async function endAll(): Promise<void> {
  const open = async () => (await machine.api<Open>("GET", "/terminals")).terminals ?? [];
  for (const { id } of await open()) await machine.api("DELETE", `/terminals/${id}`);
  await until("the terminals to end", async () => (await open()).length === 0);
}

async function signIn(page: Page): Promise<void> {
  await page.goto(`${machine.url}/preferences`);
  await page.getByRole("textbox", { name: "Access token" }).fill(serverToken);
  await page.getByRole("button", { name: "Save", exact: true }).click();
}

const panel = (page: Page) => page.getByRole("region", { name: "Terminal" });
const shell = (page: Page) => page.getByTestId("terminal-screen");

async function run(page: Page, command: string): Promise<void> {
  await shell(page).click();
  await page.keyboard.type(`${command}\n`);
}

// A finger that goes down the screen, which looks further back.
async function dragDown(page: Page): Promise<void> {
  const box = (await shell(page).boundingBox())!;
  const x = box.x + box.width / 2;
  const touch = await page.context().newCDPSession(page);
  const send = (type: "touchStart" | "touchMove" | "touchEnd", y?: number) =>
    touch.send("Input.dispatchTouchEvent", {
      type,
      touchPoints: y === undefined ? [] : [{ x, y }],
    });
  await send("touchStart", box.y + 40);
  for (let step = 1; step <= 15; step++) await send("touchMove", box.y + 40 + step * 20);
  await send("touchEnd");
}

test("terminal: the repository on the server, hide, reload and end", async ({ page }) => {
  await page.goto(`${machine.url}/p/HERE`);
  await expect(page.getByRole("button", { name: "Terminal" })).toHaveCount(0);
  await signIn(page);
  await page.goto(`${machine.url}/p/HERE`);
  await page.getByRole("button", { name: "Terminal" }).click();
  await expect(panel(page)).toContainText(`local: ${local}`, slow);
  await run(page, "echo sum $((40+2)); touch made-here");
  await expect(shell(page)).toContainText("sum 42", slow);
  expect(existsSync(join(local, "made-here"))).toBe(true);

  // It goes on without a browser, and another page does not close it.
  await run(page, "sleep 2; echo later $((50+5))");
  await page.reload();
  await expect(panel(page)).toHaveCount(0);
  await page.getByRole("button", { name: "Terminal" }).click();
  await expect(shell(page)).toContainText("sum 42", slow);
  await expect(shell(page)).toContainText("later 55", slow);
  await page.getByRole("link", { name: "Milestones" }).click();
  await expect(shell(page)).toContainText("later 55");

  await run(page, "exit 3");
  await expect(panel(page)).toContainText("The shell ended with exit code 3", slow);
  await panel(page).getByRole("button", { name: "New" }).click();
  await expect(shell(page)).not.toContainText("sum 42", slow);
  await panel(page).getByRole("button", { name: "End" }).click();
  await expect(panel(page)).toContainText("Ended", slow);
  await panel(page).getByRole("button", { name: "Hide" }).click();
  await expect(panel(page)).toHaveCount(0);
});

test("terminal: the worktree of a session on a runner, on a phone", async ({ browser }) => {
  test.setTimeout(120_000);
  const phone = { ...devices["Pixel 7"] };
  const context = await browser.newContext(phone);
  const page = await context.newPage();
  await signIn(page);
  await page.goto(`${machine.url}/p/FAR/tasks/FAR-1`);
  await page.getByRole("button", { name: "Start agent" }).click();
  await page.getByRole("textbox", { name: "Prompt" }).fill("STUB-ASK");
  await page.getByRole("button", { name: "Start", exact: true }).click();
  await expect(page.getByText("Which color?")).toBeVisible(slow);

  await page.getByRole("button", { name: "Terminal" }).click();
  await expect(panel(page)).toContainText(/studio: .*far-1/, slow);
  await run(page, "git branch --show-current; echo at $((60+6))");
  await expect(shell(page)).toContainText("at 66", slow);
  await run(page, "sleep 60");
  await panel(page).getByRole("button", { name: "Ctrl-C" }).click();
  await run(page, "echo back $((70+7))");
  await expect(shell(page)).toContainText("back 77", slow);

  // Safari zooms into a field with smaller text when it gets the focus.
  await expect(shell(page).getByRole("textbox")).toHaveCSS("font-size", "16px");
  await run(page, "seq 1001 1200");
  await expect(shell(page)).toContainText("1200", slow);
  await dragDown(page);
  await expect(shell(page)).not.toContainText("1200");
  await expect(shell(page)).toContainText("1150");
  // A program that fills the screen gets it as arrow keys.
  await run(page, "seq 2001 2200 | less");
  await expect(shell(page)).toContainText("2001", slow);
  await page.keyboard.type("G");
  await expect(shell(page)).toContainText("2200");
  await dragDown(page);
  await expect(shell(page)).not.toContainText("2200");
  await page.keyboard.type("q");

  // The runner is not needed for an open terminal, only for a new one.
  await machine.stopRunner();
  await expect
    .poll(
      async () =>
        (await machine.api<{ name: string; online: boolean }[]>("GET", "/runners")).find(
          (runner) => runner.name === "studio",
        )?.online,
      { timeout: 60_000 },
    )
    .toBe(false);
  await run(page, "echo still $((80+8))");
  await expect(shell(page)).toContainText("still 88", slow);
  await panel(page).getByRole("button", { name: "New" }).click();
  await expect(panel(page).getByRole("alert")).toContainText("Runner studio is offline", slow);
  await context.close();
});
