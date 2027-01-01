import { expect, test } from "vitest";
import { runner, runnerJob } from "../../test/runners";
import { canCancelJob, jobLabel, runnerStatusText, updateText, waitText } from "./runnerText";

const now = new Date(2026, 11, 28, 15, 0);
const today = new Date(2026, 11, 28, 14, 2).toISOString();
const earlier = new Date(2026, 11, 26, 9, 30).toISOString();

test("offlineSaysSinceWhenWithTheDateOnlyForAnotherDay", () => {
  const at = (last_seen_at: string) =>
    runnerStatusText(runner("studio", { status: "offline", last_seen_at }), now);
  expect(at(today)).toMatch(/^Offline since 14:02/);
  expect(at(earlier)).toMatch(/^Offline since .*26.* 09:30/);
  expect(runnerStatusText(runner("studio"), now)).toBe("Online");
});

test("updateTextSaysHowFarTheRunnerIs", () => {
  const at = (state: string, message?: string, jobs = 0, online = true) =>
    updateText(runner("studio", { online, update: { state, message } }), jobs);
  expect(at("current")).toBe("Same as the server");
  expect(at("downloading")).toBe("Updating: downloading");
  expect(at("waiting_for_build")).toBe("Waiting for the build");
  expect(at("draining", undefined, 2)).toBe("Updating: waiting for 2 jobs");
  expect(at("draining", undefined, 1)).toBe("Updating: waiting for 1 job");
  expect(at("draining")).toBe("Updating: waiting for jobs to end");
  expect(at("restarting")).toBe("Updating: restarting");
  expect(at("failed", "did not start")).toBe(
    "Update failed: did not start. Still on the old version",
  );
  expect(at("off", "local build")).toBe("Not updating: local build");
  expect(at("from_the_future")).toBe("from_the_future");
});

test("anOfflineRunnerDoesNotClaimToBeCurrentOrUpdating", () => {
  const offline = (state: string, message?: string) =>
    updateText(runner("studio", { online: false, update: { state, message } }), 0);
  expect(offline("current")).toBeUndefined();
  expect(offline("draining")).toBeUndefined();
  expect(offline("failed", "did not start")).toMatch(/^Update failed/);
  expect(updateText(runner("local"), 0)).toBeUndefined();
});

test("waitTextNamesTheRunnerAndTheReason", () => {
  expect(waitText({ runner: "studio", status: "offline", reason: "x", since: today }, now)).toMatch(
    /^Waiting for a runner\. studio is offline since 14:02.*\.$/,
  );
  expect(waitText({ runner: "studio", status: "disabled", reason: "studio is disabled" })).toBe(
    "Waiting for a runner. studio is disabled.",
  );
  expect(waitText({ runner: "local", status: "online", reason: "" })).toBe(
    "Waiting for a runner. This server takes it when it has room.",
  );
  expect(waitText({ runner: "", status: "", reason: "" })).toBe(
    "Waiting for a runner. It starts when one has room.",
  );
});

test("jobsHaveReadableNames", () => {
  expect(jobLabel({ kind: "worktree.create" })).toBe("Start agent");
  expect(jobLabel({ kind: "repo.create" })).toBe("Create repository");
  expect(jobLabel({ kind: "git.log" })).toBe("Git");
  expect(jobLabel({ kind: "something.new" })).toBe("something.new");
});

test("workThatChangesSomethingCannotBeCanceledOnceItRuns", () => {
  expect(canCancelJob(runnerJob("1", { repeatable: false }))).toBe(true);
  expect(canCancelJob(runnerJob("1", { repeatable: false, state: "running" }))).toBe(false);
  expect(canCancelJob(runnerJob("1", { state: "running" }))).toBe(true);
  expect(canCancelJob(runnerJob("1", { cancel_requested: true }))).toBe(false);
});
