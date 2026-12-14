import { worktreeRelative } from "./filePaths";

function str(input: unknown, key: string): string | undefined {
  if (typeof input !== "object" || input === null) return undefined;
  const value = (input as Record<string, unknown>)[key];
  return typeof value === "string" && value !== "" ? value : undefined;
}

// Paths inside the worktree are shown relative to it; the prefix is the same
// on every line and only hides what differs.
function relative(path: string, worktree: string): string {
  const root = worktree.replace(/\/+$/, "");
  if (root !== "" && path.startsWith(`${root}/`)) return path.slice(root.length + 1);
  return path;
}

const pathTools = new Set(["Read", "Edit", "Write", "MultiEdit", "NotebookEdit"]);

// The arguments that name what an MCP call is about, most specific first (the
// milepost tools take id for a task, title for a new one, query for a search).
const mcpDetailKeys = ["id", "title", "query", "name", "url", "project"];

// mcp__<server>__<tool> reads as "<server> <tool words>: <detail>". A plugin's
// server is named plugin_<plugin>_<server>; the last part is the one the owner
// knows.
function mcpSummary(name: string, input: unknown): string | undefined {
  const match = /^mcp__(.+?)__(.+)$/.exec(name);
  if (match === null) return undefined;
  const [, rawServer = "", tool = ""] = match;
  const server = rawServer.startsWith("plugin_")
    ? (rawServer.split("_").at(-1) ?? rawServer)
    : rawServer;
  const head = `${server} ${tool.replaceAll("_", " ")}`;
  const detail = mcpDetailKeys.map((key) => str(input, key)).find((value) => value !== undefined);
  return detail === undefined ? head : `${head}: ${detail.split("\n")[0]}`;
}

// A one-line description of a tool call for the collapsed row. A tool the UI
// does not know falls back to its name, so a new tool never shows nothing.
export function toolSummary(name: string, input: unknown, worktree: string): string {
  const mcp = mcpSummary(name, input);
  if (mcp !== undefined) return mcp;
  let detail: string | undefined;
  if (name === "Bash") detail = str(input, "command")?.split("\n")[0];
  else if (pathTools.has(name)) {
    const path = str(input, "file_path") ?? str(input, "notebook_path");
    detail = path === undefined ? undefined : relative(path, worktree);
  } else if (name === "Grep" || name === "Glob") detail = str(input, "pattern");
  else if (name === "Task" || name === "Agent") detail = str(input, "description");
  else if (name === "WebFetch") detail = str(input, "url");
  else if (name === "WebSearch") detail = str(input, "query");
  return detail ?? name;
}

// The worktree file a tool call reads or writes, for the link to the viewer.
export function toolFilePath(name: string, input: unknown, worktree: string): string | undefined {
  if (!pathTools.has(name)) return undefined;
  const path = str(input, "file_path") ?? str(input, "notebook_path");
  return path === undefined ? undefined : worktreeRelative(path, worktree);
}
