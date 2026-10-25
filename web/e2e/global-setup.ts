import { execFileSync, spawn } from "node:child_process";
import { closeSync, mkdirSync, mkdtempSync, openSync, rmSync, writeFileSync } from "node:fs";
import { createServer } from "node:net";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";

export const stateDir = resolve(import.meta.dirname, "../test-results");
export const pidFile = join(stateDir, "e2e-server.pid");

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

export default async function globalSetup(): Promise<void> {
  const root = resolve(import.meta.dirname, "../..");
  const port = await freePort();
  const url = `http://127.0.0.1:${port}`;
  const dataDir = mkdtempSync(join(tmpdir(), "fuda-e2e-"));

  mkdirSync(stateDir, { recursive: true });
  const log = openSync(join(stateDir, "e2e-server.log"), "w");
  const server = spawn(join(root, "bin/fuda"), ["server", "run"], {
    cwd: root,
    env: {
      ...process.env,
      FUDA_LISTEN: `127.0.0.1:${port}`,
      FUDA_DATA_DIR: dataDir,
      // A stub instead of the real claude: no network, no subscription use.
      FUDA_REFINE_CLAUDE_PATH: resolve(import.meta.dirname, "stub-claude.sh"),
    },
    stdio: ["ignore", log, log],
    detached: true,
  });
  server.unref();
  closeSync(log);
  writeFileSync(pidFile, String(server.pid));

  // Playwright skips globalTeardown when the setup throws, so a failure here
  // has to stop the server itself.
  try {
    await waitHealthy(url);
    execFileSync(join(root, "scripts/seed.sh"), [url], { cwd: root, stdio: "inherit" });
  } catch (error) {
    try {
      process.kill(Number(server.pid));
    } catch {
      // Already gone.
    }
    rmSync(pidFile, { force: true });
    rmSync(dataDir, { recursive: true, force: true });
    throw error;
  }
  process.env.FUDA_E2E_URL = url;
  // Workers are started after the setup, but the file is a fallback should the
  // environment not reach them.
  writeFileSync(join(stateDir, "e2e-url.txt"), url);
}
