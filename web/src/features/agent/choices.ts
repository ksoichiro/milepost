import { storageKey } from "../../lib/base";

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

// The project chat form remembers its Model and Effort apart from the start
// dialog: a quick question often wants a cheaper model than task work. The
// mode is not offered there (the server fixes it), so it stays at the default
// and only keeps the shape resolveAgentChoices works with.
const chatChoicesKey = storageKey("fuda.chatChoices.v1");

export function rememberedChatChoices(): {
  choices: AgentChoices;
  defaults: AgentChoices | null;
} {
  let stored: unknown = null;
  try {
    stored = JSON.parse(localStorage.getItem(chatChoicesKey) ?? "null");
  } catch {
    // A broken value is as good as none.
  }
  const fields = typeof stored === "object" && stored !== null ? stored : {};
  const { model, effort, defaults } = fields as Record<string, unknown>;
  const text = (value: unknown) => (typeof value === "string" ? value : null);
  const recorded =
    typeof defaults === "object" && defaults !== null
      ? (defaults as Record<string, unknown>)
      : null;
  return {
    choices: pickAgentChoices({ model: text(model), effort: text(effort), mode: null }),
    defaults:
      recorded === null
        ? null
        : pickAgentChoices({
            model: text(recorded.model),
            effort: text(recorded.effort),
            mode: null,
          }),
  };
}

export function rememberChatChoices(choices: AgentChoices, defaults: AgentChoices | null): void {
  // Without settings the defaults are unknown; keep the recorded ones.
  const keep = defaults ?? rememberedChatChoices().defaults;
  try {
    localStorage.setItem(
      chatChoicesKey,
      JSON.stringify({
        model: choices.model,
        effort: choices.effort,
        ...(keep !== null && { defaults: { model: keep.model, effort: keep.effort } }),
      }),
    );
  } catch {
    // Storage can be disabled or full; the form then starts at the defaults.
  }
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
