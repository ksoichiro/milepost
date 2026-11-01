import { useSyncExternalStore } from "react";
import { storageKey as namespaced } from "./base";

export type Theme = "system" | "light" | "dark";

export type Preferences = {
  actor: string;
  launchTemplate: string;
  theme: Theme;
  token: string | null;
  // Raise a browser notification when a refine finishes. Only meaningful
  // once the browser has granted permission (see lib/notifications).
  refineNotifications: boolean;
  // Last choices in the Start in Paseo dialog; null means Paseo's default.
  paseoProvider: string | null;
  paseoModel: string | null;
  paseoThinking: string | null;
  paseoMode: string | null;
  // Last choices in the Start agent dialog; null means the default.
  agentModel: string | null;
  agentEffort: string | null;
  agentMode: string | null;
  // The server's effective agent defaults when those choices were made, so
  // the dialog can tell whether the default changed since. null means none
  // recorded (choices from before the defaults existed).
  agentChoiceDefaults: { model: string; effort: string; mode: string } | null;
  // The left rail is hidden on wide screens (Cmd+B or the rail's button).
  railCollapsed: boolean;
  // Quiet hours for push notifications (HH:MM in the browser's time zone).
  // Both empty means no window.
  pushQuietStart: string;
  pushQuietEnd: string;
};

const storageKey = namespaced("fuda.preferences.v1");

const defaults: Preferences = {
  actor: "owner",
  launchTemplate: "{id} をやって",
  theme: "system",
  token: null,
  refineNotifications: false,
  paseoProvider: null,
  paseoModel: null,
  paseoThinking: null,
  paseoMode: null,
  agentModel: null,
  agentEffort: null,
  agentMode: null,
  agentChoiceDefaults: null,
  railCollapsed: false,
  pushQuietStart: "",
  pushQuietEnd: "",
};

function optionalString(value: unknown): string | null {
  return typeof value === "string" && value !== "" ? value : null;
}

function choiceDefaults(value: unknown): Preferences["agentChoiceDefaults"] {
  if (typeof value !== "object" || value === null) return null;
  const { model, effort, mode } = value as Record<string, unknown>;
  if (typeof model !== "string" || typeof effort !== "string" || typeof mode !== "string") {
    return null;
  }
  return { model, effort, mode };
}

const themes: readonly string[] = ["system", "light", "dark"] satisfies Theme[];

function parse(raw: string | null): Preferences {
  if (raw === null) return defaults;
  let stored: unknown;
  try {
    stored = JSON.parse(raw);
  } catch {
    return defaults;
  }
  if (typeof stored !== "object" || stored === null) return defaults;
  const fields = stored as Record<string, unknown>;
  // Field by field, so one bad value (say, from an older version) does not
  // throw away the rest of the user's settings.
  return {
    actor: typeof fields.actor === "string" ? fields.actor : defaults.actor,
    launchTemplate:
      typeof fields.launchTemplate === "string" ? fields.launchTemplate : defaults.launchTemplate,
    theme:
      typeof fields.theme === "string" && themes.includes(fields.theme)
        ? (fields.theme as Theme)
        : defaults.theme,
    token: optionalString(fields.token),
    refineNotifications:
      typeof fields.refineNotifications === "boolean"
        ? fields.refineNotifications
        : defaults.refineNotifications,
    paseoProvider: optionalString(fields.paseoProvider),
    paseoModel: optionalString(fields.paseoModel),
    paseoThinking: optionalString(fields.paseoThinking),
    paseoMode: optionalString(fields.paseoMode),
    agentModel: optionalString(fields.agentModel),
    agentEffort: optionalString(fields.agentEffort),
    agentMode: optionalString(fields.agentMode),
    agentChoiceDefaults: choiceDefaults(fields.agentChoiceDefaults),
    railCollapsed:
      typeof fields.railCollapsed === "boolean" ? fields.railCollapsed : defaults.railCollapsed,
    pushQuietStart:
      typeof fields.pushQuietStart === "string" ? fields.pushQuietStart : defaults.pushQuietStart,
    pushQuietEnd:
      typeof fields.pushQuietEnd === "string" ? fields.pushQuietEnd : defaults.pushQuietEnd,
  };
}

function readRaw(): string | null {
  try {
    return localStorage.getItem(storageKey);
  } catch {
    return null;
  }
}

// useSyncExternalStore requires the same object for an unchanged store, so the
// parsed value is cached against the raw string it came from.
let cachedRaw: string | null | undefined;
let cached: Preferences = defaults;

export function getPreferences(): Preferences {
  const raw = readRaw();
  if (raw !== cachedRaw) {
    cachedRaw = raw;
    cached = parse(raw);
  }
  return cached;
}

const listeners = new Set<() => void>();

export function setPreferences(patch: Partial<Preferences>): void {
  const next = { ...getPreferences(), ...patch };
  try {
    localStorage.setItem(storageKey, JSON.stringify(next));
  } catch {
    // Storage can be disabled or full. There is nowhere else to keep the
    // value across reloads, so the change is dropped rather than half-applied.
    return;
  }
  for (const listener of listeners) listener();
}

function subscribe(listener: () => void): () => void {
  listeners.add(listener);
  // Another tab saving its preferences (a new token, say) fires "storage" here.
  const onStorage = (event: StorageEvent) => {
    if (event.key === storageKey || event.key === null) listener();
  };
  window.addEventListener("storage", onStorage);
  return () => {
    listeners.delete(listener);
    window.removeEventListener("storage", onStorage);
  };
}

export function usePreferences(): Preferences {
  return useSyncExternalStore(subscribe, getPreferences);
}
