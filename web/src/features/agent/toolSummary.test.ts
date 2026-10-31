import { expect, it } from "vitest";
import { toolSummary } from "./toolSummary";

const wt = "/home/me/wt";

it("showsTheBashCommand", () => {
  expect(toolSummary("Bash", { command: "make ci\necho done" }, wt)).toBe("make ci");
});

it("makesEditPathsRelativeToTheWorktree", () => {
  expect(toolSummary("Edit", { file_path: "/home/me/wt/src/a.ts" }, wt)).toBe("src/a.ts");
  expect(toolSummary("Edit", { file_path: "/elsewhere/a.ts" }, wt)).toBe("/elsewhere/a.ts");
});

it("showsThePatternOfGrep", () => {
  expect(toolSummary("Grep", { pattern: "foo.*bar" }, wt)).toBe("foo.*bar");
});

it("showsTheDescriptionOfTask", () => {
  expect(toolSummary("Task", { description: "Find callers" }, wt)).toBe("Find callers");
});

it("fallsBackToTheNameForAnUnknownTool", () => {
  expect(toolSummary("Mystery", { x: 1 }, wt)).toBe("Mystery");
  expect(toolSummary("Bash", {}, wt)).toBe("Bash");
});
