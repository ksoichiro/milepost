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

it("readsAnMcpToolAsAShortLine", () => {
  expect(
    toolSummary("mcp__fuda__create_task", { project: "MOD", title: "Fix the login" }, wt),
  ).toBe("fuda create task: Fix the login");
  expect(toolSummary("mcp__fuda__get_task", { id: "MOD-3" }, wt)).toBe("fuda get task: MOD-3");
  expect(toolSummary("mcp__fuda__list_projects", {}, wt)).toBe("fuda list projects");
  expect(toolSummary("mcp__plugin_fuda_fuda__search_tasks", { query: "login" }, wt)).toBe(
    "fuda search tasks: login",
  );
});

it("fallsBackToTheNameForAnUnknownTool", () => {
  expect(toolSummary("Mystery", { x: 1 }, wt)).toBe("Mystery");
  expect(toolSummary("Bash", {}, wt)).toBe("Bash");
});

it("namesTheWorktreeFileOfAPathTool", async () => {
  const { toolFilePath } = await import("./toolSummary");
  expect(toolFilePath("Read", { file_path: "/home/me/wt/docs/a.md" }, wt)).toBe("docs/a.md");
  expect(toolFilePath("Read", { file_path: "/elsewhere/a.md" }, wt)).toBeUndefined();
  expect(toolFilePath("Edit", { file_path: "/home/me/wt/Makefile" }, wt)).toBe("Makefile");
  expect(toolFilePath("Edit", { file_path: "/home/me/wt/../x" }, wt)).toBeUndefined();
  expect(toolFilePath("Bash", { command: "cat a.md" }, wt)).toBeUndefined();
});
