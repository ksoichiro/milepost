import { readFileSync, rmSync } from "node:fs";
import { basePidFile, pidFile, stateDir } from "./global-setup";
import { join } from "node:path";

// Agent hosts outlive the server by design, so finish every task's sessions
// (without merging) before killing the servers, or each run would leave a
// host and a stub claude behind.
async function finishAgents(url: string): Promise<void> {
  try {
    const headers = { "X-Fuda-Actor": "e2e-teardown", "Content-Type": "application/json" };
    const list = await fetch(`${url}/api/v1/projects/MOD/tasks?all=true`);
    const tasks = (await list.json()) as
      { tasks?: { display_id: string }[] } | { display_id: string }[];
    const items = Array.isArray(tasks) ? tasks : (tasks.tasks ?? []);
    for (const task of items) {
      await fetch(`${url}/api/v1/tasks/${task.display_id}/finish`, {
        method: "POST",
        headers,
        body: JSON.stringify({ merge: [] }),
      });
    }
  } catch {
    // Server already gone.
  }
}

function read(file: string): string | undefined {
  try {
    return readFileSync(file, "utf8");
  } catch {
    return undefined;
  }
}

export default async function globalTeardown(): Promise<void> {
  const urls = [read(join(stateDir, "e2e-url.txt")), read(join(stateDir, "e2e-base-url.txt"))];
  const dirs = read(join(stateDir, "e2e-dirs.txt"))?.split("\n").filter(Boolean) ?? [];
  for (const url of urls) {
    if (url) await finishAgents(url.replace(/\/$/, ""));
  }
  for (const file of [pidFile, basePidFile]) {
    try {
      process.kill(Number(readFileSync(file, "utf8")));
    } catch {
      // Already gone.
    }
  }
  for (const dir of dirs) rmSync(dir, { recursive: true, force: true });
}
