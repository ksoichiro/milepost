export type Backend = "claude" | "codex";

export const BACKEND_LABELS: Record<Backend, string> = {
  claude: "Claude Code",
  codex: "Codex",
};

export function isBackend(name: string): name is Backend {
  return name === "claude" || name === "codex";
}
