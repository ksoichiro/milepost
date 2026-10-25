import { beforeEach, describe, expect, it } from "vitest";
import { listState, lastProject, rememberListState, rememberProject } from "./lastVisited";

describe("lastVisited storage keys", () => {
  beforeEach(() => localStorage.clear());

  it("rootBaseKeepsLegacyKeys", () => {
    rememberProject("MOD");
    rememberListState("MOD", { group: "priority", done: true });
    expect(localStorage.getItem("fuda.lastVisited.project")).toBe("MOD");
    expect(localStorage.getItem("fuda.listState.MOD")).not.toBeNull();
    expect(lastProject()).toBe("MOD");
    expect(listState("MOD")).toEqual({ group: "priority", done: true });
  });
});
