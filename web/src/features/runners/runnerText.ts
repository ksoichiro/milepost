import type { Runner, RunnerJob, RunnerWait } from "../../api/types";
import { formatDateTime } from "../../lib/dateTime";

export const LOCAL_RUNNER = "local";

// The server's own machine is a runner too, under a fixed name.
export function runnerLabel(name: string): string {
  return name === LOCAL_RUNNER ? "This server" : name;
}

// The time alone for today, which is what "since 14:02" is read as.
export function sinceText(iso: string, now: Date = new Date()): string {
  const at = new Date(iso);
  const text = formatDateTime(at);
  return at.toDateString() === now.toDateString() ? text.slice(text.indexOf(" ") + 1) : text;
}

const statusLabels: Record<Runner["status"], string> = {
  not_connected: "Not connected yet",
  online: "Online",
  offline: "Offline",
  disabled: "Disabled",
  revoked: "Revoked",
  needs_update: "Needs update",
  server_older: "Server is older",
};

export function runnerStatusText(
  runner: Pick<Runner, "status" | "last_seen_at">,
  now: Date = new Date(),
): string {
  if (runner.status === "offline" && runner.last_seen_at !== undefined) {
    return `Offline since ${sinceText(runner.last_seen_at, now)}`;
  }
  return statusLabels[runner.status];
}

// How the runner follows the version of the server. Undefined when it says
// nothing about it, as an older runner and this server do. While a runner is
// offline its last report is old, so only what stays true is shown.
export function updateText(runner: Pick<Runner, "online" | "update">, jobs: number) {
  const { update, online } = runner;
  if (update === undefined) return undefined;
  const why = update.message === undefined ? "" : `: ${update.message}`;
  if (update.state === "failed") return `Update failed${why}. Still on the old version`;
  if (update.state === "off") return `Not updating${why}`;
  if (!online) return undefined;
  switch (update.state) {
    case "current":
      return "Same as the server";
    case "downloading":
      return "Updating: downloading";
    case "waiting_for_build":
      return "Waiting for the build";
    case "draining":
      return jobs === 0
        ? "Updating: waiting for jobs to end"
        : `Updating: waiting for ${jobs} ${jobs === 1 ? "job" : "jobs"}`;
    case "restarting":
      return "Updating: restarting";
    default:
      // A runner can be newer than this page.
      return update.state;
  }
}

// Why nothing happens yet, as a sentence. The reason comes from the server
// without a period.
export function waitReason(wait: RunnerWait, now: Date = new Date()): string {
  if (wait.status === "offline" && wait.since !== undefined) {
    return `${runnerLabel(wait.runner)} is offline since ${sinceText(wait.since, now)}.`;
  }
  if (wait.reason !== "") return `${wait.reason}.`;
  if (wait.runner === "") return "It starts when one has room.";
  return `${runnerLabel(wait.runner)} takes it when it has room.`;
}

export function waitText(wait: RunnerWait, now: Date = new Date()): string {
  return `Waiting for a runner. ${waitReason(wait, now)}`;
}

const jobLabels: Record<string, string> = {
  "repo.check": "Path check",
  "repo.create": "Create repository",
  "ai.refine": "Refine",
  "ai.difficulty": "Refine",
  "ai.blanks": "Open questions",
  "ai.model": "AI search",
  "ai.analyze": "Refine analysis",
  "ai.relate": "Related tasks",
  "ai.translate": "Translation",
  "ai.judge": "Merge review",
  "ai.sort_read": "Inbox sort",
  "ai.sort": "Inbox sort",
  "worktree.create": "Start agent",
  "session.launch": "Start agent",
  "session.stop": "Stop agent",
  "session.hosts": "Session check",
  "disk.report": "Disk usage",
};

const jobGroups: Record<string, string> = {
  probe: "Tool check",
  git: "Git",
  gh: "GitHub",
  check: "Merge check",
  worktree: "Worktree",
  repo: "Repository",
};

export function jobLabel(job: Pick<RunnerJob, "kind">): string {
  return jobLabels[job.kind] ?? jobGroups[job.kind.split(".")[0] ?? ""] ?? job.kind;
}

// The server refuses to interrupt work that changes something once it began.
export function canCancelJob(job: RunnerJob): boolean {
  return !job.cancel_requested && (job.state === "waiting" || job.repeatable);
}
