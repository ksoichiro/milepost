import { act, renderHook } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { base16Keys } from "./base16";
import { getPreferences, setPreferences, usePreferences } from "./preferences";

const storageKey = "milepost.preferences.v1";

describe("preferences", () => {
  it("returns the defaults when nothing is stored", () => {
    expect(getPreferences()).toEqual({
      actor: "owner",
      theme: "system",
      palette: "default",
      importedPalettes: [],
      token: null,
      autoStartOverrideHours: 8,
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
      fontSize: 14,
    });
  });

  it("persists a patch and keeps the other fields", () => {
    setPreferences({ actor: "soichiro", token: "secret" });

    expect(getPreferences()).toEqual({
      actor: "soichiro",
      theme: "system",
      palette: "default",
      importedPalettes: [],
      token: "secret",
      autoStartOverrideHours: 8,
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
      fontSize: 14,
    });
    expect(JSON.parse(localStorage.getItem(storageKey) ?? "null")).toMatchObject({
      actor: "soichiro",
      token: "secret",
    });
  });

  it("falls back to the defaults when the stored JSON is invalid", () => {
    localStorage.setItem(storageKey, "{not json");

    expect(getPreferences()).toEqual({
      actor: "owner",
      theme: "system",
      palette: "default",
      importedPalettes: [],
      token: null,
      autoStartOverrideHours: 8,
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
      fontSize: 14,
    });
  });

  it("validates stored auto start override hours", () => {
    for (const value of [0, 25, 1.5, "3", null]) {
      localStorage.setItem(storageKey, JSON.stringify({ autoStartOverrideHours: value }));
      expect(getPreferences().autoStartOverrideHours).toBe(8);
    }
    for (const value of [1, 24]) {
      localStorage.setItem(storageKey, JSON.stringify({ autoStartOverrideHours: value }));
      expect(getPreferences().autoStartOverrideHours).toBe(value);
    }
  });

  it("falls back to no quiet window for stored values of the wrong type", () => {
    localStorage.setItem(storageKey, JSON.stringify({ pushQuietStart: 22, pushQuietEnd: "07:00" }));

    expect(getPreferences()).toMatchObject({ pushQuietStart: "", pushQuietEnd: "07:00" });
  });

  it("drops quiet hours that are not a time of day", () => {
    for (const value of ["25:00", "7:00", "22:60", "22:00:00", "soon"]) {
      localStorage.setItem(
        storageKey,
        JSON.stringify({ pushQuietStart: value, pushQuietEnd: "23:59" }),
      );
      expect(getPreferences()).toMatchObject({ pushQuietStart: "", pushQuietEnd: "23:59" });
    }
  });

  it("keeps a known palette and drops an unknown one", () => {
    localStorage.setItem(storageKey, JSON.stringify({ palette: "nord" }));
    expect(getPreferences().palette).toBe("nord");

    localStorage.setItem(storageKey, JSON.stringify({ palette: "monokai" }));
    expect(getPreferences().palette).toBe("default");
  });

  it("keeps valid imported palettes and the choice of one", () => {
    const colors = Object.fromEntries(base16Keys.map((key) => [key, "#123456"]));
    const good = {
      id: "imported:https://example.test/a.yaml",
      label: "A",
      mode: "dark",
      url: "https://example.test/a.yaml",
      colors,
    };
    const broken = { ...good, id: "imported:b", colors: { ...colors, base00: "red" } };
    localStorage.setItem(
      storageKey,
      JSON.stringify({ palette: good.id, importedPalettes: [good, broken, "junk"] }),
    );
    expect(getPreferences().importedPalettes).toEqual([good]);
    expect(getPreferences().palette).toBe(good.id);

    // A choice of an imported palette that is gone falls back to the default.
    localStorage.setItem(storageKey, JSON.stringify({ palette: broken.id, importedPalettes: [] }));
    expect(getPreferences().palette).toBe("default");

    localStorage.setItem(storageKey, JSON.stringify({ importedPalettes: "junk" }));
    expect(getPreferences().importedPalettes).toEqual([]);
  });

  it("ignores stored fields of the wrong type", () => {
    localStorage.setItem(storageKey, JSON.stringify({ actor: 42, theme: "dark" }));

    expect(getPreferences()).toMatchObject({ actor: "owner", theme: "dark" });
  });

  it("agentChoiceDefaultsRoundTripsAndBadValuesFallBack", () => {
    setPreferences({ agentChoiceDefaults: { model: "opus", effort: "", mode: "auto" } });
    expect(getPreferences().agentChoiceDefaults).toEqual({
      model: "opus",
      effort: "",
      mode: "auto",
    });

    localStorage.setItem(
      storageKey,
      JSON.stringify({ agentChoiceDefaults: { model: "opus", effort: 3, mode: "auto" } }),
    );
    expect(getPreferences().agentChoiceDefaults).toBeNull();
  });

  it("railCollapsedRoundTripsAndBadValuesFallBack", () => {
    setPreferences({ railCollapsed: true });
    expect(getPreferences().railCollapsed).toBe(true);

    localStorage.setItem(storageKey, JSON.stringify({ railCollapsed: "yes" }));
    expect(getPreferences().railCollapsed).toBe(false);
  });

  it("topbarBottomRoundTripsAndBadValuesFallBack", () => {
    setPreferences({ topbarBottom: true });
    expect(getPreferences().topbarBottom).toBe(true);

    localStorage.setItem(storageKey, JSON.stringify({ topbarBottom: "yes" }));
    expect(getPreferences().topbarBottom).toBe(false);
  });

  it("detailFullscreenRoundTripsAndBadValuesFallBack", () => {
    setPreferences({ detailFullscreen: true });
    expect(getPreferences().detailFullscreen).toBe(true);

    localStorage.setItem(storageKey, JSON.stringify({ detailFullscreen: 1 }));
    expect(getPreferences().detailFullscreen).toBe(false);
  });

  it("keeps valid font settings and falls back per field", () => {
    localStorage.setItem(
      storageKey,
      JSON.stringify({ fontSans: "Inter", fontMono: 3, fontSize: 99 }),
    );

    expect(getPreferences()).toMatchObject({ fontSans: "Inter", fontMono: "", fontSize: 14 });

    localStorage.setItem(storageKey, JSON.stringify({ fontSize: 16 }));
    expect(getPreferences().fontSize).toBe(16);
  });

  it("fontUrlsRoundTripAndDefaultToEmpty", () => {
    setPreferences({
      fontSansUrl: "https://fonts.example/sans.css",
      fontMonoUrl: "https://fonts.example/mono.css",
    });
    expect(getPreferences()).toMatchObject({
      fontSansUrl: "https://fonts.example/sans.css",
      fontMonoUrl: "https://fonts.example/mono.css",
    });

    localStorage.setItem(storageKey, JSON.stringify({ fontSansUrl: 3 }));
    expect(getPreferences()).toMatchObject({ fontSansUrl: "", fontMonoUrl: "" });
  });

  it("re-renders subscribers when preferences change", () => {
    const { result } = renderHook(() => usePreferences());
    expect(result.current.theme).toBe("system");

    act(() => {
      setPreferences({ theme: "dark" });
    });

    expect(result.current.theme).toBe("dark");
  });
});

describe("storage key under the root base", () => {
  it("rootBaseKeepsLegacyKeys", () => {
    setPreferences({ actor: "kept" });
    expect(localStorage.getItem("milepost.preferences.v1")).not.toBeNull();
  });
});

describe("codex choices", () => {
  it("roundTripsTheBackendAndCodexChoices", () => {
    setPreferences({
      agentBackend: "codex",
      agentBackendDefault: "claude",
      agentCodexModel: "gpt-5.5",
      agentCodexChoiceDefaults: { model: "", effort: "", mode: "workspace-write" },
    });
    expect(getPreferences()).toMatchObject({
      agentBackend: "codex",
      agentBackendDefault: "claude",
      agentCodexModel: "gpt-5.5",
      agentCodexChoiceDefaults: { model: "", effort: "", mode: "workspace-write" },
    });
  });
});
