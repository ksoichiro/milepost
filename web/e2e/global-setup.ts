import { execFileSync, spawn } from "node:child_process";
import { closeSync, mkdirSync, mkdtempSync, openSync, rmSync, writeFileSync } from "node:fs";
import { createServer } from "node:net";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";

export const stateDir = resolve(import.meta.dirname, "../test-results");
export const pidFile = join(stateDir, "e2e-server.pid");
export const agentTasksFile = join(stateDir, "e2e-agent-tasks.txt");
export const basePidFile = join(stateDir, "e2e-server-base.pid");

function freePort(): Promise<number> {
  return new Promise((resolvePort, reject) => {
    const probe = createServer();
    probe.once("error", reject);
    probe.listen(0, "127.0.0.1", () => {
      const address = probe.address();
      const port = typeof address === "object" && address !== null ? address.port : 0;
      probe.close(() => resolvePort(port));
    });
  });
}

async function waitHealthy(url: string): Promise<void> {
  for (let attempt = 0; attempt < 100; attempt++) {
    try {
      const response = await fetch(`${url}/api/v1/health`);
      if (response.ok) return;
    } catch {
      // Not listening yet.
    }
    await new Promise((done) => setTimeout(done, 100));
  }
  throw new Error(`milepost did not become healthy at ${url}`);
}

interface Started {
  // Origin plus the base path without a trailing slash ("" for the root).
  url: string;
  pid: number;
  dir: string;
}

function stop(started: Started, pidPath: string): void {
  try {
    process.kill(started.pid);
  } catch {
    // Already gone.
  }
  rmSync(pidPath, { force: true });
  rmSync(started.dir, { recursive: true, force: true });
}

// The caller's environment without the URL and the token of the server that runs
// an agent session. The servers started here do not know that token and answer
// 401. Same list as previewEnv in internal/preview/start.go.
function callerEnv(): NodeJS.ProcessEnv {
  const session = ["MILEPOST_URL", "MILEPOST_TOKEN", "MILEPOST_TOKEN_FILE"];
  return Object.fromEntries(
    Object.entries(process.env).filter(
      ([key]) => !session.includes(key) && !key.startsWith("MILEPOST_AGENT_"),
    ),
  );
}

// Starts a server with its own database and an empty XDG_CONFIG_HOME (so the
// developer's ~/.config/milepost never applies), waits for it, and seeds it. On
// failure it stops what it started: Playwright skips globalTeardown when the
// setup throws.
async function startServer(
  root: string,
  name: string,
  pidPath: string,
  basePath: string,
  extraEnv: Record<string, string>,
): Promise<Started> {
  const port = await freePort();
  const dir = mkdtempSync(join(tmpdir(), "milepost-e2e-"));
  const configDir = join(dir, "config");
  // Agent sessions branch from a scratch repository with one commit.
  const demoRepo = join(dir, "demo-repo");
  try {
    mkdirSync(configDir);
    mkdirSync(demoRepo);
    writeFileSync(join(demoRepo, "README.md"), "# Demo repository\n");
    // Long enough that a change in the middle leaves lines to fold away.
    writeFileSync(
      join(demoRepo, "rules.txt"),
      Array.from({ length: 40 }, (_, i) => `Rule ${i + 1}\n`).join(""),
    );
    // Nothing changes this one, so only the list of all files has it.
    mkdirSync(join(demoRepo, "docs"));
    writeFileSync(join(demoRepo, "docs/scoring.md"), "# Scoring\n\nTen points a round.\n");
    const identity = ["-c", "user.name=milepost", "-c", "user.email=milepost@example.invalid"];
    for (const args of [
      ["init", "-q", "-b", "main"],
      ["add", "."],
      [...identity, "commit", "-q", "-m", "Initial commit"],
    ]) {
      execFileSync("git", args, { cwd: demoRepo, stdio: "inherit" });
    }
  } catch (error) {
    // The teardown does not run when the setup throws, so the directory
    // would stay behind.
    rmSync(dir, { recursive: true, force: true });
    throw error;
  }

  const log = openSync(join(stateDir, `${name}.log`), "w");
  const server = spawn(join(root, "bin/milepost"), ["server", "run"], {
    cwd: root,
    env: {
      ...callerEnv(),
      MILEPOST_LISTEN: `127.0.0.1:${port}`,
      MILEPOST_DATA_DIR: dir,
      XDG_CONFIG_HOME: configDir,
      // A stub instead of the real claude: no network, no subscription use.
      MILEPOST_REFINE_CLAUDE_PATH: resolve(import.meta.dirname, "stub-claude.sh"),
      // Agent sessions run against the stub claude too.
      MILEPOST_AGENT_STUB: "1",
      MILEPOST_AGENT_WORKTREE_DIR: join(dir, "worktrees"),
      MILEPOST_REPOS_DIR: join(dir, "repos"),
      ...extraEnv,
    },
    stdio: ["ignore", log, log],
    detached: true,
  });
  server.unref();
  closeSync(log);
  const started: Started = {
    url: `http://127.0.0.1:${port}${basePath}`,
    pid: Number(server.pid),
    dir,
  };
  writeFileSync(pidPath, String(started.pid));

  try {
    // The health endpoint lives under the base path.
    await waitHealthy(started.url);
    execFileSync(join(root, "scripts/seed.sh"), [started.url], {
      cwd: root,
      stdio: "inherit",
      env: { ...callerEnv(), XDG_CONFIG_HOME: configDir, DEMO_REPO_PATH: demoRepo },
    });
  } catch (error) {
    stop(started, pidPath);
    throw error;
  }
  return started;
}

export default async function globalSetup(): Promise<void> {
  const root = resolve(import.meta.dirname, "../..");
  mkdirSync(stateDir, { recursive: true });
  rmSync(agentTasksFile, { force: true });

  const main = await startServer(root, "e2e-server", pidFile, "", {});
  let base: Started;
  try {
    base = await startServer(root, "e2e-server-base", basePidFile, "/pv", {
      MILEPOST_BASE_PATH: "/pv/",
      MILEPOST_INSTANCE_LABEL: "pv",
    });
  } catch (error) {
    stop(main, pidFile);
    throw error;
  }

  process.env.MILEPOST_E2E_URL = main.url;
  process.env.MILEPOST_E2E_BASE_URL = `${base.url}/`;
  // Workers are started after the setup, but the files are a fallback should
  // the environment not reach them.
  writeFileSync(join(stateDir, "e2e-url.txt"), main.url);
  writeFileSync(join(stateDir, "e2e-base-url.txt"), `${base.url}/`);
  // The teardown removes these once the servers are stopped.
  writeFileSync(join(stateDir, "e2e-dirs.txt"), `${main.dir}\n${base.dir}\n`);
}
