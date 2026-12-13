import { storageKey } from "../../lib/base";

// "" is the Claude Code default and is left out of the start request.
export const MODELS = ["", "fable", "opus", "sonnet", "haiku"] as const;
export const EFFORTS = ["", "low", "medium", "high", "xhigh", "max"] as const;
export const MODES = ["auto", "acceptEdits", "manual", "plan"] as const;

// The Codex lists mirror model.CodexModels and the like in
// internal/model/agentdefaults.go. A Codex mode is a sandbox plus an approval
// policy, not one of Claude's permission modes.
export const CODEX_MODELS = [
  "",
  "gpt-6.1-sol",
  "gpt-6.1-terra",
  "gpt-6-astra",
  "gpt-6-sol",
  "gpt-6-luna",
  "gpt-5.6-sol",
  "gpt-5.6-terra",
  "gpt-5.6-luna",
  "gpt-5.5",
] as const;
export const CODEX_EFFORTS = ["", "low", "medium", "high", "xhigh", "max", "ultra"] as const;
export const CODEX_MODES = ["workspace-write", "read-only", "auto-review", "full-access"] as const;

export const BACKENDS = ["claude", "codex"] as const;
export type Backend = (typeof BACKENDS)[number];

export function backendLabel(backend: Backend): string {
  return backend === "codex" ? "Codex" : "Claude Code";
}

export function asBackend(value: string | null | undefined): Backend | null {
  return (BACKENDS as readonly string[]).includes(value ?? "") ? (value as Backend) : null;
}

type ChoiceSet = {
  models: readonly string[];
  efforts: readonly string[];
  modes: readonly string[];
};

export const BACKEND_CHOICES: Record<Backend, ChoiceSet> = {
  claude: { models: MODELS, efforts: EFFORTS, modes: MODES },
  codex: { models: CODEX_MODELS, efforts: CODEX_EFFORTS, modes: CODEX_MODES },
};

export type AgentChoices = { model: string; effort: string; mode: string };

export function choiceLabel(value: string): string {
  return value === "" ? "Default" : value;
}

// A remembered value that is no longer offered falls back to the default.
export function pickAgentChoices(
  saved: {
    model: string | null;
    effort: string | null;
    mode: string | null;
  },
  backend: Backend = "claude",
): AgentChoices {
  const { models, efforts, modes } = BACKEND_CHOICES[backend];
  const model = models.includes(saved.model ?? "") ? saved.model : null;
  const effort = efforts.includes(saved.effort ?? "") ? saved.effort : null;
  const mode = modes.includes(saved.mode ?? "") ? saved.mode : null;
  return { model: model ?? "", effort: effort ?? "", mode: mode ?? modes[0] ?? "" };
}

// What the dialog does with no default set anywhere.
function unsetDefaults(backend: Backend): AgentChoices {
  return pickAgentChoices({ model: null, effort: null, mode: null }, backend);
}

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

type CodexAgentSettings = {
  agent_codex_model: string | null;
  agent_codex_model_default: string | null;
  agent_codex_effort: string | null;
  agent_codex_effort_default: string | null;
  agent_codex_mode: string | null;
  agent_codex_mode_default: string | null;
};

// Codex is kept apart from Claude: each backend has its own defaults.
export function effectiveCodexDefaults(settings: CodexAgentSettings): AgentChoices {
  return pickAgentChoices(
    {
      model: settings.agent_codex_model ?? settings.agent_codex_model_default,
      effort: settings.agent_codex_effort ?? settings.agent_codex_effort_default,
      mode: settings.agent_codex_mode ?? settings.agent_codex_mode_default,
    },
    "codex",
  );
}

// The stored backend wins over the config value; neither means Claude Code.
export function effectiveAgentBackend(settings: {
  agent_backend: string | null;
  agent_backend_default: string | null;
}): Backend {
  return asBackend(settings.agent_backend ?? settings.agent_backend_default) ?? "claude";
}

// The same rule as resolveAgentChoices, for the backend: a device keeps its
// choice until the default it was made against changes.
export function resolveBackend(
  remembered: string | null,
  rememberedDefault: string | null,
  current: Backend | null,
): Backend {
  const mine = asBackend(remembered) ?? "claude";
  if (current === null) return mine;
  return (asBackend(rememberedDefault) ?? "claude") === current ? mine : current;
}

// The project chat form remembers its Model and Effort apart from the start
// dialog: a quick question often wants a cheaper model than task work. The
// mode is not offered there (the server fixes it), so it stays at the default
// and only keeps the shape resolveAgentChoices works with.
const chatChoicesKey = storageKey("milepost.chatChoices.v1");

type ChatStore = Record<string, unknown>;

function readChatStore(): ChatStore {
  let stored: unknown = null;
  try {
    stored = JSON.parse(localStorage.getItem(chatChoicesKey) ?? "null");
  } catch {
    // A broken value is as good as none.
  }
  return typeof stored === "object" && stored !== null ? (stored as ChatStore) : {};
}

function asRecord(value: unknown): Record<string, unknown> | null {
  return typeof value === "object" && value !== null ? (value as Record<string, unknown>) : null;
}

// Claude's fields sit at the top level, as before Codex existed, and Codex's
// under "codex", so an older stored value still reads back unchanged.
function chatPart(store: ChatStore, backend: Backend): Record<string, unknown> {
  return backend === "codex" ? (asRecord(store.codex) ?? {}) : store;
}

export function rememberedChatChoices(backend: Backend = "claude"): {
  choices: AgentChoices;
  defaults: AgentChoices | null;
} {
  const { model, effort, defaults } = chatPart(readChatStore(), backend);
  const text = (value: unknown) => (typeof value === "string" ? value : null);
  const recorded = asRecord(defaults);
  return {
    choices: pickAgentChoices({ model: text(model), effort: text(effort), mode: null }, backend),
    defaults:
      recorded === null
        ? null
        : pickAgentChoices(
            { model: text(recorded.model), effort: text(recorded.effort), mode: null },
            backend,
          ),
  };
}

// The backend the chat form was last used with and the default it was made
// against, for resolveBackend.
export function rememberedChatBackend(): { backend: string | null; backendDefault: string | null } {
  const { backend, backendDefault } = readChatStore();
  const text = (value: unknown) => (typeof value === "string" ? value : null);
  return { backend: text(backend), backendDefault: text(backendDefault) };
}

// Only the chosen backend's fields are written; the other one keeps what this
// device remembered for it.
export function rememberChatChoices(
  choices: AgentChoices,
  defaults: AgentChoices | null,
  backend: Backend = "claude",
  backendDefault: Backend | null = null,
): void {
  const store = readChatStore();
  // Without settings the defaults are unknown; keep the recorded ones.
  const keep = defaults ?? rememberedChatChoices(backend).defaults;
  const part = {
    model: choices.model,
    effort: choices.effort,
    ...(keep !== null && { defaults: { model: keep.model, effort: keep.effort } }),
  };
  const next: ChatStore = {
    ...store,
    backend,
    ...(backendDefault !== null && { backendDefault }),
    ...(backend === "codex" ? { codex: part } : part),
  };
  if (backend !== "codex" && keep === null) delete next.defaults;
  try {
    localStorage.setItem(chatChoicesKey, JSON.stringify(next));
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
  backend: Backend = "claude",
): AgentChoices {
  if (current === null) return remembered;
  const base = rememberedDefaults ?? unsetDefaults(backend);
  const pick = (field: keyof AgentChoices) =>
    base[field] === current[field] ? remembered[field] : current[field];
  return { model: pick("model"), effort: pick("effort"), mode: pick("mode") };
}
