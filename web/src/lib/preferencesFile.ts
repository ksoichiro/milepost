import { getPreferences, replacePreferences } from "./preferences";

const format = "milepost.preferences";
const version = 1;

export function preferencesFileName(now: Date): string {
  const month = String(now.getMonth() + 1).padStart(2, "0");
  const day = String(now.getDate()).padStart(2, "0");
  return `milepost-preferences-${now.getFullYear()}-${month}-${day}.json`;
}

// The token is left out: whoever gets the file could use it.
export function exportPreferences(): string {
  const preferences: Record<string, unknown> = { ...getPreferences() };
  delete preferences.token;
  const file = { format, version, exported_at: new Date().toISOString(), preferences };
  return `${JSON.stringify(file, null, 2)}\n`;
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

// Replaces this browser's settings, or throws and changes nothing. The error
// messages are shown as they are.
export function importPreferences(text: string): void {
  let file: unknown;
  try {
    file = JSON.parse(text);
  } catch {
    throw new Error("This file could not be read as JSON.");
  }
  // Without the marker any JSON object would reset every setting.
  if (!isRecord(file) || file.format !== format) {
    throw new Error("This is not a milepost settings file.");
  }
  if (file.version !== version) {
    throw new Error("This settings file has a version that this milepost cannot read.");
  }
  if (!isRecord(file.preferences)) throw new Error("This is not a milepost settings file.");
  if (!replacePreferences(file.preferences)) {
    throw new Error("This browser could not store the settings.");
  }
}
