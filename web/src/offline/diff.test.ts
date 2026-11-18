import { describe, expect, it } from "vitest";
import { tasks } from "../test/handlers";
import { alreadyApplied, diffRows } from "./diff";

const server = { ...tasks[0]!, title: "Server title", priority: "P1" as const };

describe("diffRows", () => {
  it("putsTheOwnersValueBesideTheServers", () => {
    const rows = diffRows({ title: "My title", priority: "P0" }, server);
    expect(rows).toEqual([
      { field: "Title", mine: "My title", server: "Server title", same: false },
      { field: "Priority", mine: "P0", server: "P1", same: false },
    ]);
  });

  it("showsClearedFieldsAsNone", () => {
    const rows = diffRows({ clear_priority: true }, server);
    expect(rows).toEqual([{ field: "Priority", mine: "(none)", server: "P1", same: false }]);
  });
});

describe("alreadyApplied", () => {
  it("isTrueWhenTheServerHoldsEveryValue", () => {
    expect(alreadyApplied({ title: "Server title", priority: "P1" }, server)).toBe(true);
  });

  it("isFalseWhenOneValueDiffers", () => {
    expect(alreadyApplied({ title: "Server title", priority: "P0" }, server)).toBe(false);
  });

  it("isFalseForAMoveBecauseItsPlaceCannotBeCompared", () => {
    expect(alreadyApplied({ title: "Server title", after: "MOD-2" }, server)).toBe(false);
  });
});

describe("summary", () => {
  it("isComparedLikeTheTitle", () => {
    const withSummary = { ...server, summary: "asked Bob" };
    expect(diffRows({ summary: " asked Ann " }, withSummary)).toEqual([
      { field: "Summary", mine: "asked Ann", server: "asked Bob", same: false },
    ]);
    expect(alreadyApplied({ summary: "asked Bob" }, withSummary)).toBe(true);
  });
});
