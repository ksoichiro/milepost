import { beforeEach, describe, expect, it } from "vitest";
import { forgetTask, recentTasks, recentTasksLimit, rememberTask } from "./recentTasks";

describe("recentTasks", () => {
  beforeEach(() => localStorage.clear());

  it("movesARepeatedTaskToTheFront", () => {
    rememberTask("MOD-1", "MOD");
    rememberTask("TOYS-2", "TOYS");
    rememberTask("MOD-1", "MOD");
    expect(recentTasks().map((entry) => entry.displayId)).toEqual(["MOD-1", "TOYS-2"]);
  });

  it("keepsOnlyTheNewestFew", () => {
    for (let n = 1; n <= recentTasksLimit + 2; n++) rememberTask(`MOD-${n}`, "MOD");
    const ids = recentTasks().map((entry) => entry.displayId);
    expect(ids).toHaveLength(recentTasksLimit);
    expect(ids[0]).toBe(`MOD-${recentTasksLimit + 2}`);
  });

  it("forgetsOneTask", () => {
    rememberTask("MOD-1", "MOD");
    rememberTask("MOD-2", "MOD");
    forgetTask("MOD-1");
    expect(recentTasks().map((entry) => entry.displayId)).toEqual(["MOD-2"]);
  });

  it("ignoresBrokenStorage", () => {
    localStorage.setItem("milepost.recentTasks", "{oops");
    expect(recentTasks()).toEqual([]);
    localStorage.setItem("milepost.recentTasks", JSON.stringify([1, { displayId: "A-1" }, null]));
    expect(recentTasks()).toEqual([]);
  });
});
