import { type ChildProcess, execFileSync, spawn } from "node:child_process";
import {
  chmodSync,
  closeSync,
  mkdirSync,
  mkdtempSync,
  openSync,
  readFileSync,
  readdirSync,
  rmSync,
  writeFileSync,
} from "node:fs";
import { createServer } from "node:net";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";

const bin = resolve(import.meta.dirname, "../../bin/milepost");

// Made up here, for the throwaway server of this file only.
export const serverToken = "e2e-token";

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

export async function until(what: string, check: () => Promise<boolean>): Promise<void> {
  for (let attempt = 0; attempt < 300; attempt++) {
    if (await check().catch(() => false)) return;
    await new Promise((done) => setTimeout(done, 100));
  }
  throw new Error(`timed out waiting for ${what}`);
}

function end(child: ChildProcess | undefined): Promise<void> {
  if (child === undefined || child.exitCode !== null || child.signalCode !== null) {
    return Promise.resolve();
  }
  return new Promise((done) => {
    child.once("exit", () => done());
    child.kill("SIGTERM");
  });
}

// A server that has no claude or codex, and a second "machine" on this one: its
// own home directory with a repository and a claude for the runner. The other
// flows share a server that runs everything itself, so this one is separate.
export class RunnerMachine {
  readonly dir = mkdtempSync(join(tmpdir(), "milepost-e2e-runner-"));
  readonly repo = join(this.dir, "studio/src/demo");
  url = "";
  // What a terminal on either machine runs. Nothing else here needs a shell.
  shell = "/usr/bin/false";
  private server?: ChildProcess;
  private runner?: ChildProcess;

  // Nothing of the developer's own settings reaches the processes.
  private variables(home: string, extra: Record<string, string>): NodeJS.ProcessEnv {
    return {
      PATH: process.env.PATH,
      TMPDIR: process.env.TMPDIR,
      HOME: join(this.dir, home),
      XDG_CONFIG_HOME: join(this.dir, home, "config"),
      MILEPOST_DATA_DIR: join(this.dir, home, "data"),
      SHELL: this.shell,
      MILEPOST_URL: this.url,
      ...extra,
    };
  }

  private studio(): NodeJS.ProcessEnv {
    // The runner reports this file as its claude. Its sessions use the stub.
    return this.variables("studio", {
      MILEPOST_AGENT_STUB: "1",
      MILEPOST_REFINE_CLAUDE_PATH: join(this.dir, "claude"),
    });
  }

  private spawn(name: string, args: string[], variables: NodeJS.ProcessEnv): ChildProcess {
    const log = openSync(join(this.dir, `${name}.log`), "a");
    const child = spawn(bin, args, {
      cwd: this.dir,
      env: variables,
      stdio: ["ignore", log, log],
    });
    closeSync(log);
    return child;
  }

  async start(): Promise<void> {
    mkdirSync(join(this.dir, "server"));
    mkdirSync(this.repo, { recursive: true });
    const claude = join(this.dir, "claude");
    writeFileSync(claude, "#!/bin/sh\necho '2.0.0 (Claude Code)'\n");
    chmodSync(claude, 0o700);
    const identity = ["-c", "user.name=milepost", "-c", "user.email=milepost@example.invalid"];
    for (const args of [
      ["init", "-q", "-b", "main"],
      [...identity, "commit", "-q", "--allow-empty", "-m", "Initial commit"],
    ]) {
      // HOME is the machine's, so the developer's git settings do not apply.
      execFileSync("git", args, { cwd: this.repo, env: this.studio() });
    }
    const listen = `127.0.0.1:${await freePort()}`;
    this.url = `http://${listen}`;
    this.server = this.spawn(
      "server",
      ["server", "run"],
      this.variables("server", {
        MILEPOST_LISTEN: listen,
        // Runners can only be added on a server that asks for a token.
        MILEPOST_TOKEN: serverToken,
        MILEPOST_REFINE_CLAUDE_PATH: "/nonexistent/claude",
        MILEPOST_REFINE_CODEX_PATH: "/nonexistent/codex",
      }),
    );
    await until("the server", async () => (await fetch(`${this.url}/api/v1/health`)).ok);
  }

  async api<T = unknown>(method: string, path: string, body?: unknown): Promise<T> {
    const response = await fetch(`${this.url}/api/v1${path}`, {
      method,
      headers: {
        Authorization: `Bearer ${serverToken}`,
        "Content-Type": "application/json",
        "X-Milepost-Actor": "e2e",
      },
      ...(body !== undefined && { body: JSON.stringify(body) }),
    });
    const text = await response.text();
    if (!response.ok) throw new Error(`${method} ${path}: ${response.status} ${text}`);
    return (text === "" ? undefined : JSON.parse(text)) as T;
  }

  register(code: string): void {
    execFileSync(bin, ["runner", "register"], {
      cwd: this.dir,
      env: this.studio(),
      input: `${code}\n`,
    });
  }

  startRunner(): void {
    this.runner = this.spawn("runner", ["runner", "run"], this.studio());
  }

  // The agents of the runner go on without it.
  stopRunner(): Promise<void> {
    return end(this.runner);
  }

  // Hosts outlive the runner by design.
  private signalHosts(...signals: NodeJS.Signals[]): void {
    const hosts = join(this.dir, "studio/data/runner/hosts");
    let files: string[] = [];
    try {
      files = readdirSync(hosts).filter((name) => name.endsWith(".json"));
    } catch {
      // No session was started.
    }
    for (const file of files) {
      try {
        const { pid } = JSON.parse(readFileSync(join(hosts, file), "utf8")) as { pid?: number };
        if (pid === undefined || pid <= 1) continue;
        for (const signal of signals) process.kill(pid, signal);
      } catch {
        // Already gone.
      }
    }
  }

  // Freezes the agents too, as when the machine sleeps.
  sleepHosts(): void {
    this.signalHosts("SIGSTOP");
  }

  wakeHosts(): void {
    this.signalHosts("SIGCONT");
  }

  async stop(): Promise<void> {
    await this.stopRunner();
    // A frozen process takes the SIGTERM only when it goes on.
    this.signalHosts("SIGTERM", "SIGCONT");
    await end(this.server);
    rmSync(this.dir, { recursive: true, force: true, maxRetries: 5, retryDelay: 200 });
  }
}
