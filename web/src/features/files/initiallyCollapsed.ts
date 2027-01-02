import type { AgentChange } from "../../api/types";

export const largeDiffLines = 500;

const generatedNames = new Set([
  "pnpm-lock.yaml",
  "package-lock.json",
  "yarn.lock",
  "go.sum",
  "Cargo.lock",
  "uv.lock",
  "poetry.lock",
  "Gemfile.lock",
  "composer.lock",
]);

// Why a file starts collapsed, or null. A review reads past these files, and
// drawing a very long one makes the page slow.
export function collapseReason(change: AgentChange): string | null {
  if (change.status === "D") return "This file was deleted.";
  const name = change.path.split("/").at(-1) ?? "";
  if (generatedNames.has(name) || /\.min\.(js|css)$|\.gen\./.test(name)) {
    return "This file is generated.";
  }
  const lines = (change.additions ?? 0) + (change.deletions ?? 0);
  return lines > largeDiffLines ? `Large diff (${lines} changed lines).` : null;
}
