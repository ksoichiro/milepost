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

// What the dialog does with no default set anywhere.
const unsetDefaults: AgentChoices = { model: "", effort: "", mode: MODES[0] };

type AgentSettings = {
  agent_model: string | null;
  agent_model_default: string | null;
  agent_effort: string | null;
  agent_effort_default: string | null;
  agent_mode: string | null;
  agent_mode_default: string | null;
};

// The stored setting wins over the config value; neither means the dialog's
// own default.
export function effectiveAgentDefaults(settings: AgentSettings): AgentChoices {
  return pickAgentChoices({
    model: settings.agent_model ?? settings.agent_model_default,
    effort: settings.agent_effort ?? settings.agent_effort_default,
    mode: settings.agent_mode ?? settings.agent_mode_default,
  });
}

// A remembered choice stands while the default it was made against is still
// the default, so a device keeps its own choice until the owner changes the
// default in Preferences. Without settings there is nothing to compare.
export function resolveAgentChoices(
  remembered: AgentChoices,
  rememberedDefaults: AgentChoices | null,
  current: AgentChoices | null,
): AgentChoices {
  if (current === null) return remembered;
  const base = rememberedDefaults ?? unsetDefaults;
  const pick = (field: keyof AgentChoices) =>
    base[field] === current[field] ? remembered[field] : current[field];
  return { model: pick("model"), effort: pick("effort"), mode: pick("mode") };
}
