import { expect, test } from "vitest";
import { runner } from "../../test/runners";
import { isFull, loadTexts, runnerSlots, workingText } from "./capacity";

const gib = 1024 ** 3;

test("onlyARunnerWithALimitHasSlots", () => {
  const list = [
    runner("local", { max_sessions: 1, working_sessions: 1 }),
    runner("studio", { working_sessions: 9 }),
  ];
  expect(runnerSlots(list, "studio")).toBeUndefined();
  expect(runnerSlots(list, "gone")).toBeUndefined();
  expect(runnerSlots(undefined, "local")).toBeUndefined();
  // A project without its own list runs on the server.
  expect(runnerSlots(list, "")).toEqual({ name: "local", working: 1, max: 1 });
});

test("aRunnerIsFullAtItsLimitAndAbove", () => {
  expect(isFull(undefined)).toBe(false);
  expect(isFull({ name: "studio", working: 1, max: 2 })).toBe(false);
  expect(isFull({ name: "studio", working: 2, max: 2 })).toBe(true);
  expect(isFull({ name: "studio", working: 3, max: 2 })).toBe(true);
});

test("loadShowsOnlyWhatWasRead", () => {
  expect(loadTexts(undefined)).toEqual([]);
  expect(loadTexts({ cpu_percent: 0 })).toEqual(["CPU 0%"]);
  expect(loadTexts({ memory_used: 11.24 * gib, memory_total: 16 * gib })).toEqual([
    "Memory 11.2 of 16 GB",
  ]);
});

test("workingNamesTheLimitWhenThereIsOne", () => {
  expect(workingText({ working_sessions: 0, max_sessions: 0 })).toBe("0 agents working");
  expect(workingText({ working_sessions: 1, max_sessions: 0 })).toBe("1 agent working");
  expect(workingText({ working_sessions: 1, max_sessions: 2 })).toBe("1 of 2 agents working");
});
