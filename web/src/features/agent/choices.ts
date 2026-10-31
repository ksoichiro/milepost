// "" is the Claude Code default and is left out of the start request.
export const MODELS = ["", "fable", "opus", "sonnet", "haiku"] as const;
export const EFFORTS = ["", "low", "medium", "high", "xhigh", "max"] as const;
export const MODES = ["auto", "acceptEdits", "manual", "plan"] as const;

export type AgentChoices = { model: string; effort: string; mode: string };

export function choiceLabel(value: string): string {
  return value === "" ? "Default" : value;
}

// A remembered value that is no longer offered falls back to the default.
export function pickAgentChoices(saved: {
  model: string | null;
  effort: string | null;
  mode: string | null;
}): AgentChoices {
  const model = (MODELS as readonly string[]).includes(saved.model ?? "") ? saved.model : null;
  const effort = (EFFORTS as readonly string[]).includes(saved.effort ?? "") ? saved.effort : null;
  const mode = (MODES as readonly string[]).includes(saved.mode ?? "") ? saved.mode : null;
  return { model: model ?? "", effort: effort ?? "", mode: mode ?? MODES[0] };
}
