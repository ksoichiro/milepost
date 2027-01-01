import { HttpResponse, http } from "msw";
import type { ProjectRunner, Runner, RunnerJob, RunnerWait } from "../api/types";
import { server } from "./server";

export function runner(name: string, over: Partial<Runner> = {}): Runner {
  return {
    id: name === "local" ? "local" : `id-${name}`,
    name,
    enabled: true,
    online: true,
    status: "online",
    capabilities: {},
    previews: [],
    sessions: [],
    arch: "arm64",
    os: "darwin",
    protocol: 1,
    version: "1.0.0",
    max_sessions: 0,
    working_sessions: 0,
    created_at: "2026-12-01T00:00:00Z",
    ...over,
  };
}

export function projectRunner(name: string, over: Partial<ProjectRunner> = {}): ProjectRunner {
  return {
    name,
    runner_id: name === "local" ? "local" : `id-${name}`,
    repo_path: `/on/${name}`,
    status: "online",
    ...over,
  };
}

export function runnerJob(id: string, over: Partial<RunnerJob> = {}): RunnerJob {
  return {
    id,
    key: id,
    kind: "ai.refine",
    class: "ai",
    state: "waiting",
    claims: 0,
    cancel_requested: false,
    repeatable: true,
    created_at: "2026-12-01T00:00:00Z",
    ...over,
  };
}

export const offlineWait: RunnerWait = {
  runner: "studio",
  status: "offline",
  reason: "studio is offline",
  since: "2026-12-01T05:02:00Z",
};

// The runners of Preferences, which also tell how full one is.
export function serveRunners(list: Runner[]) {
  server.use(http.get("*/api/v1/runners", () => HttpResponse.json(list)));
}

// The runners a project has. Without it a project has none.
export function serveProjectRunners(list: ProjectRunner[]) {
  server.use(http.get("*/api/v1/projects/:prefix/runners", () => HttpResponse.json(list)));
}

// A session on a runner that cannot be reached.
export function serveWaitingSession(session: object) {
  server.use(
    http.get("*/api/v1/agent-sessions/s1", () =>
      HttpResponse.json({ ...session, runner: "studio", runner_wait: offlineWait }),
    ),
  );
}
