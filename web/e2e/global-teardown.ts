import { readFileSync, rmSync } from "node:fs";
import { agentTasksFile, basePidFile, pidFile, stateDir } from "./global-setup";
import { join } from "node:path";

// Agent hosts outlive the server by design, so finish (without merging) the
// sessions of the tasks the specs recorded before the servers are killed, or
// each run would leave a host and a stub claude behind. Flows that finished
// their own session are skipped: the server rejects a Finish with nothing to
// finish as 422, which would otherwise be warned about on every green run.
async function finishAgents(url: string, ids: string[]): Promise<void> {
  for (const id of ids) {
    try {
      const task = await fetch(`${url}/api/v1/tasks/${id}`);
      if (task.ok) {
        const body = (await task.json()) as { agent_sessions?: { state: string }[] };
        if (!(body.agent_sessions ?? []).some((s) => s.state !== "finished")) continue;
      }
      const response = await fetch(`${url}/api/v1/tasks/${id}/finish`, {
        method: "POST",
        headers: { "X-Milepost-Actor": "e2e-teardown", "Content-Type": "application/json" },
        body: JSON.stringify({ merge: [] }),
      });
      if (!response.ok) {
        console.warn(`e2e teardown: finishing ${id} answered ${response.status}`);
      }
    } catch (error) {
      console.warn(`e2e teardown: finishing ${id} failed: ${String(error)}`);
    }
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
  const ids = (read(agentTasksFile) ?? "").split("\n").filter(Boolean);
  // Agent specs run against the main server only.
  if (urls[0]) await finishAgents(urls[0].replace(/\/$/, ""), ids);
  for (const file of [pidFile, basePidFile]) {
    try {
      process.kill(Number(readFileSync(file, "utf8")));
    } catch {
      // Already gone.
    }
  }
  for (const dir of dirs) rmSync(dir, { recursive: true, force: true });
}
