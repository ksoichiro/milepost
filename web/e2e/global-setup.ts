import { execFileSync, spawn } from "node:child_process";
import { closeSync, mkdirSync, mkdtempSync, openSync, rmSync, writeFileSync } from "node:fs";
import { createServer } from "node:net";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";

export const stateDir = resolve(import.meta.dirname, "../test-results");
export const pidFile = join(stateDir, "e2e-server.pid");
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
  throw new Error(`fuda did not become healthy at ${url}`);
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

// Starts a server with its own database and an empty XDG_CONFIG_HOME (so the
// developer's ~/.config/fuda never applies), waits for it, and seeds it. On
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
  const dir = mkdtempSync(join(tmpdir(), "fuda-e2e-"));
  const configDir = join(dir, "config");
  mkdirSync(configDir);

  const log = openSync(join(stateDir, `${name}.log`), "w");
  const server = spawn(join(root, "bin/fuda"), ["server", "run"], {
    cwd: root,
    env: {
      ...process.env,
      FUDA_LISTEN: `127.0.0.1:${port}`,
      FUDA_DATA_DIR: dir,
      XDG_CONFIG_HOME: configDir,
      // A stub instead of the real claude: no network, no subscription use.
      FUDA_REFINE_CLAUDE_PATH: resolve(import.meta.dirname, "stub-claude.sh"),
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
      env: { ...process.env, XDG_CONFIG_HOME: configDir },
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

  const main = await startServer(root, "e2e-server", pidFile, "", {});
  let base: Started;
  try {
    base = await startServer(root, "e2e-server-base", basePidFile, "/pv", {
      FUDA_BASE_PATH: "/pv/",
      FUDA_INSTANCE_LABEL: "pv",
    });
  } catch (error) {
    stop(main, pidFile);
    throw error;
  }

  process.env.FUDA_E2E_URL = main.url;
  process.env.FUDA_E2E_BASE_URL = `${base.url}/`;
  // Workers are started after the setup, but the files are a fallback should
  // the environment not reach them.
  writeFileSync(join(stateDir, "e2e-url.txt"), main.url);
  writeFileSync(join(stateDir, "e2e-base-url.txt"), `${base.url}/`);
}
