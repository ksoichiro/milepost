import { afterEach, describe, expect, it, vi } from "vitest";
import { base16Keys } from "./base16";
import { getPreferences, setPreferences, type Preferences } from "./preferences";
import { exportPreferences, importPreferences, preferencesFileName } from "./preferencesFile";

const palette = {
  id: "imported:https://example.test/a.yaml" as const,
  label: "A",
  mode: "dark" as const,
  url: "https://example.test/a.yaml",
  colors: Object.fromEntries(
    base16Keys.map((key) => [key, "#123456"]),
  ) as Preferences["importedPalettes"][number]["colors"],
};

// Every field differs from its default. The type makes a new preference show
// up here.
const changed: Omit<Preferences, "token"> = {
  actor: "soichiro",
  theme: "dark",
  palette: palette.id,
  importedPalettes: [palette],
  autoStartOverrideHours: 3,
  agentModel: "opus",
  agentEffort: "high",
  agentMode: "auto",
  agentChoiceDefaults: { model: "sonnet", effort: "", mode: "default" },
  agentBackend: "codex",
  agentBackendDefault: "claude",
  agentCodexModel: "gpt-5.5",
  agentCodexEffort: "low",
  agentCodexMode: "workspace-write",
  agentCodexChoiceDefaults: { model: "", effort: "", mode: "read-only" },
  railCollapsed: true,
  topbarBottom: true,
  detailFullscreen: true,
  pushQuietStart: "22:00",
  pushQuietEnd: "07:00",
  fontSans: "Inter",
  fontMono: "JetBrains Mono",
  fontSansUrl: "https://fonts.example/sans.css",
  fontMonoUrl: "https://fonts.example/mono.css",
  fontSize: 16,
};

function file(preferences: unknown, rest: Record<string, unknown> = {}): string {
  return JSON.stringify({ format: "milepost.preferences", version: 1, preferences, ...rest });
}

afterEach(() => {
  vi.restoreAllMocks();
});

describe("preferences file", () => {
  it("restores every setting into an empty browser", () => {
    setPreferences(changed);
    const text = exportPreferences();
    localStorage.clear();
    expect(getPreferences().actor).toBe("owner");

    importPreferences(text);

    expect(getPreferences()).toEqual({ ...changed, token: null });
  });

  it("never writes the token", () => {
    setPreferences({ token: "secret" });

    const text = exportPreferences();

    expect(text).not.toContain("secret");
    expect(JSON.parse(text).preferences).not.toHaveProperty("token");
  });

  it("keeps the stored token, also when the file has one", () => {
    setPreferences({ token: "mine" });

    importPreferences(file({ actor: "a" }));
    expect(getPreferences()).toMatchObject({ actor: "a", token: "mine" });

    importPreferences(file({ actor: "b", token: "theirs" }));
    expect(getPreferences()).toMatchObject({ actor: "b", token: "mine" });
  });

  it("sets invalid and missing fields to their defaults", () => {
    setPreferences(changed);

    importPreferences(file({ theme: "light", fontSize: 99, pushQuietStart: "25:00" }));

    expect(getPreferences()).toMatchObject({
      theme: "light",
      fontSize: 14,
      pushQuietStart: "",
      actor: "owner",
      railCollapsed: false,
    });
  });

  it.each([
    ["not JSON", "{oops", "This file could not be read as JSON."],
    ["null", "null", "This is not a milepost settings file."],
    ["other JSON", '{"theme":"dark"}', "This is not a milepost settings file."],
    ["no settings", file(undefined), "This is not a milepost settings file."],
    ["settings of the wrong type", file([]), "This is not a milepost settings file."],
    [
      "another version",
      file({}, { version: 2 }),
      "This settings file has a version that this milepost cannot read.",
    ],
  ])("rejects %s and changes nothing", (_name, text, message) => {
    setPreferences(changed);

    expect(() => importPreferences(text)).toThrow(message);

    expect(getPreferences()).toEqual({ ...changed, token: null });
  });

  it("reports a browser that cannot store the settings", () => {
    vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => {
      throw new DOMException("full", "QuotaExceededError");
    });

    expect(() => importPreferences(file({ actor: "a" }))).toThrow(
      "This browser could not store the settings.",
    );
  });

  it("names the file after the local date", () => {
    expect(preferencesFileName(new Date(2026, 0, 5, 23, 59))).toBe(
      "milepost-preferences-2026-01-05.json",
    );
  });
});
