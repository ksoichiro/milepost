import { useSyncExternalStore } from "react";
import { storageKey as namespaced } from "./base";
import { isImportedPalette, type ImportedPalette, type ImportedPaletteId } from "./base16";
import { paletteIds, type PaletteId } from "./palettes";
import { DEFAULT_OVERRIDE_HOURS, MAX_OVERRIDE_HOURS } from "../features/preferences/overrideHours";

export type Theme = "system" | "light" | "dark";

export type Preferences = {
  actor: string;
  theme: Theme;
  // The color palette, bundled or imported; its light or dark variant follows
  // the theme.
  palette: PaletteId | ImportedPaletteId;
  // base16 schemes imported from a URL, kept here so they apply offline.
  importedPalettes: ImportedPalette[];
  token: string | null;
  autoStartOverrideHours: number;
  // Last choices in the Start agent dialog; null means the default.
  agentModel: string | null;
  agentEffort: string | null;
  agentMode: string | null;
  // The server's effective agent defaults when those choices were made, so
  // the dialog can tell whether the default changed since. null means none
  // recorded (choices from before the defaults existed).
  agentChoiceDefaults: { model: string; effort: string; mode: string } | null;
  // The same for the backend and for Codex, whose choices differ from Claude's.
  // agentBackendDefault null means the Claude Code default.
  agentBackend: string | null;
  agentBackendDefault: string | null;
  agentCodexModel: string | null;
  agentCodexEffort: string | null;
  agentCodexMode: string | null;
  agentCodexChoiceDefaults: { model: string; effort: string; mode: string } | null;
  // The left rail is hidden on wide screens (Cmd+B or the rail's button).
  railCollapsed: boolean;
  // Phones only: the top bar sits at the bottom edge, within thumb reach.
  topbarBottom: boolean;
  // The detail pane hides the list and takes the whole main pane (desktop only).
  detailFullscreen: boolean;
  // Quiet hours for push notifications (HH:MM in the browser's time zone).
  // Both empty means no window.
  pushQuietStart: string;
  pushQuietEnd: string;
  // Fonts as comma-separated family names; empty means the system stack in
  // tokens.css. The size is the base in px that every font-size scales from.
  fontSans: string;
  fontMono: string;
  // Stylesheet URLs (https) that provide the families named above; empty
  // means none.
  fontSansUrl: string;
  fontMonoUrl: string;
  fontSize: number;
};

export const defaultFontSize = 14;
export const fontSizeRange = { min: 10, max: 24 };

const storageKey = namespaced("milepost.preferences.v1");

const defaults: Preferences = {
  actor: "owner",
  theme: "system",
  palette: "default",
  importedPalettes: [],
  token: null,
  autoStartOverrideHours: DEFAULT_OVERRIDE_HOURS,
  agentModel: null,
  agentEffort: null,
  agentMode: null,
  agentChoiceDefaults: null,
  agentBackend: null,
  agentBackendDefault: null,
  agentCodexModel: null,
  agentCodexEffort: null,
  agentCodexMode: null,
  agentCodexChoiceDefaults: null,
  railCollapsed: false,
  topbarBottom: false,
  detailFullscreen: false,
  pushQuietStart: "",
  pushQuietEnd: "",
  fontSans: "",
  fontMono: "",
  fontSansUrl: "",
  fontMonoUrl: "",
  fontSize: defaultFontSize,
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

// An imported file can hold any string, and the server rejects a bad time.
function quietTime(value: unknown): string {
  return typeof value === "string" && /^([01]\d|2[0-3]):[0-5]\d$/.test(value) ? value : "";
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
  return fromFields(stored as Record<string, unknown>);
}

function fromFields(fields: Record<string, unknown>): Preferences {
  const importedPalettes = Array.isArray(fields.importedPalettes)
    ? fields.importedPalettes.filter(isImportedPalette)
    : defaults.importedPalettes;
  // Field by field, so one bad value (say, from an older version) does not
  // throw away the rest of the user's settings.
  return {
    actor: typeof fields.actor === "string" ? fields.actor : defaults.actor,
    theme:
      typeof fields.theme === "string" && themes.includes(fields.theme)
        ? (fields.theme as Theme)
        : defaults.theme,
    palette:
      typeof fields.palette === "string" &&
      ((paletteIds as string[]).includes(fields.palette) ||
        importedPalettes.some((entry) => entry.id === fields.palette))
        ? (fields.palette as Preferences["palette"])
        : defaults.palette,
    importedPalettes,
    token: optionalString(fields.token),
    autoStartOverrideHours:
      typeof fields.autoStartOverrideHours === "number" &&
      Number.isInteger(fields.autoStartOverrideHours) &&
      fields.autoStartOverrideHours >= 1 &&
      fields.autoStartOverrideHours <= MAX_OVERRIDE_HOURS
        ? fields.autoStartOverrideHours
        : defaults.autoStartOverrideHours,
    agentModel: optionalString(fields.agentModel),
    agentEffort: optionalString(fields.agentEffort),
    agentMode: optionalString(fields.agentMode),
    agentChoiceDefaults: choiceDefaults(fields.agentChoiceDefaults),
    agentBackend: optionalString(fields.agentBackend),
    agentBackendDefault: optionalString(fields.agentBackendDefault),
    agentCodexModel: optionalString(fields.agentCodexModel),
    agentCodexEffort: optionalString(fields.agentCodexEffort),
    agentCodexMode: optionalString(fields.agentCodexMode),
    agentCodexChoiceDefaults: choiceDefaults(fields.agentCodexChoiceDefaults),
    railCollapsed:
      typeof fields.railCollapsed === "boolean" ? fields.railCollapsed : defaults.railCollapsed,
    topbarBottom:
      typeof fields.topbarBottom === "boolean" ? fields.topbarBottom : defaults.topbarBottom,
    detailFullscreen:
      typeof fields.detailFullscreen === "boolean"
        ? fields.detailFullscreen
        : defaults.detailFullscreen,
    pushQuietStart: quietTime(fields.pushQuietStart),
    pushQuietEnd: quietTime(fields.pushQuietEnd),
    fontSans: typeof fields.fontSans === "string" ? fields.fontSans : defaults.fontSans,
    fontMono: typeof fields.fontMono === "string" ? fields.fontMono : defaults.fontMono,
    fontSansUrl: typeof fields.fontSansUrl === "string" ? fields.fontSansUrl : defaults.fontSansUrl,
    fontMonoUrl: typeof fields.fontMonoUrl === "string" ? fields.fontMonoUrl : defaults.fontMonoUrl,
    fontSize:
      typeof fields.fontSize === "number" &&
      fields.fontSize >= fontSizeRange.min &&
      fields.fontSize <= fontSizeRange.max
        ? fields.fontSize
        : defaults.fontSize,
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

function save(next: Preferences): boolean {
  try {
    localStorage.setItem(storageKey, JSON.stringify(next));
  } catch {
    // Storage can be disabled or full. There is nowhere else to keep the
    // value across reloads, so the change is dropped rather than half-applied.
    return false;
  }
  for (const listener of listeners) listener();
  return true;
}

export function setPreferences(patch: Partial<Preferences>): void {
  save({ ...getPreferences(), ...patch });
}

// Replaces everything but the token with outside data, checked like the stored
// JSON. The token stays because an imported file never carries one. Returns
// false when the browser could not store it.
export function replacePreferences(fields: Record<string, unknown>): boolean {
  return save({ ...fromFields(fields), token: getPreferences().token });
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
