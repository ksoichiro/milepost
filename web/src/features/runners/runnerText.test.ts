import { expect, test } from "vitest";
import { runner, runnerJob } from "../../test/runners";
import { canCancelJob, jobLabel, runnerStatusText, waitText } from "./runnerText";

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
