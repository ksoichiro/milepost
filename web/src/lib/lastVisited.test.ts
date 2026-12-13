import { beforeEach, describe, expect, it } from "vitest";
import {
  listState,
  lastProject,
  rememberListState,
  rememberProject,
  withRememberedListState,
} from "./lastVisited";
import { taskListSearchDefaults } from "../features/tasks/search";

describe("lastVisited storage keys", () => {
  beforeEach(() => localStorage.clear());

  it("rootBaseKeepsLegacyKeys", () => {
    rememberProject("MOD");
    rememberListState("MOD", { group: "priority", done: true });
    expect(localStorage.getItem("milepost.lastVisited.project")).toBe("MOD");
    expect(localStorage.getItem("milepost.listState.MOD")).not.toBeNull();
    expect(lastProject()).toBe("MOD");
    expect(listState("MOD")).toEqual({ group: "priority", done: true });
  });
});

describe("remembered AI search", () => {
  beforeEach(() => localStorage.clear());

  it("fillsTheSearchAndItsFilterWhenTheUrlNamesNeither", () => {
    rememberListState("MOD", { group: "priority", done: false, ai: "01S", q: "priority:P0" });
    expect(withRememberedListState("MOD", taskListSearchDefaults, "")).toEqual({
      ...taskListSearchDefaults,
      ai: "01S",
      q: "priority:P0",
    });
  });

  it("leavesAUrlWithAFilterOrASearchAlone", () => {
    rememberListState("MOD", { group: "priority", done: false, ai: "01S", q: "priority:P0" });
    const typed = { ...taskListSearchDefaults, q: "label:x" };
    expect(withRememberedListState("MOD", typed, "?q=label%3Ax")).toBeNull();
    const other = { ...taskListSearchDefaults, ai: "01T" };
    expect(withRememberedListState("MOD", other, "?ai=01T")).toBeNull();
  });

  it("forgetsTheFilterWithoutASearch", () => {
    localStorage.setItem(
      "milepost.listState.MOD",
      JSON.stringify({ group: "priority", done: false, q: "priority:P0" }),
    );
    expect(listState("MOD")).toEqual({ group: "priority", done: false });
  });
});
