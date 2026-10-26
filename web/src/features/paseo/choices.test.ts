import { describe, expect, it } from "vitest";
import type { PaseoProvider } from "../../api/types";
import { pickChoices } from "./choices";

const modes = [
  { id: "plan", label: "Plan Mode" },
  { id: "auto", label: "Auto mode" },
  { id: "bypassPermissions", label: "Bypass" },
];

const providers: PaseoProvider[] = [
  {
    id: "claude",
    label: "Claude",
    default_mode: "auto",
    modes,
    models: [
      {
        id: "opus",
        label: "Opus",
        thinking: ["low", "medium", "high"],
        default_thinking: "medium",
      },
      { id: "haiku", label: "Haiku", thinking: null, default_thinking: "" },
    ],
  },
  {
    id: "codex",
    label: "Codex",
    default_mode: "auto",
    modes: [],
    models: [{ id: "gpt", label: "GPT", thinking: ["low", "high"], default_thinking: "low" }],
  },
];

const none = { provider: null, model: null, thinking: null, mode: null };

describe("pickChoices", () => {
  it("keepsSavedWhenOffered", () => {
    expect(
      pickChoices(providers, { provider: "codex", model: "gpt", thinking: "high", mode: null }),
    ).toEqual({
      provider: "codex",
      model: "gpt",
      thinking: "high",
      mode: "auto",
    });
  });

  it("fallsBackWhenSavedMissing", () => {
    expect(
      pickChoices(providers, { provider: "gone", model: "x", thinking: "y", mode: "z" }),
    ).toEqual({
      provider: "claude",
      model: "opus",
      thinking: "medium",
      mode: "auto",
    });
    expect(
      pickChoices(providers, { provider: "claude", model: "opus", thinking: "max", mode: null }),
    ).toEqual({
      provider: "claude",
      model: "opus",
      thinking: "medium",
      mode: "auto",
    });
  });

  it("emptyThinkingWhenModelHasNone", () => {
    expect(
      pickChoices(providers, { provider: "claude", model: "haiku", thinking: "low", mode: null }),
    ).toEqual({
      provider: "claude",
      model: "haiku",
      thinking: "",
      mode: "auto",
    });
  });

  it("picksFirstOptionWhenDefaultThinkingIsNotOffered", () => {
    const odd: PaseoProvider[] = [
      {
        id: "p",
        label: "P",
        default_mode: "auto",
        modes: [],
        models: [
          { id: "m", label: "M", thinking: ["low", "high"], default_thinking: "" },
          { id: "n", label: "N", thinking: ["low", "high"], default_thinking: "max" },
        ],
      },
    ];
    expect(pickChoices(odd, { ...none, provider: "p", model: "m" }).thinking).toBe("low");
    expect(pickChoices(odd, { ...none, provider: "p", model: "n" }).thinking).toBe("low");
  });

  it("modeKeepsSavedWhenOfferedElseDefaultElseFirst", () => {
    const claude = { ...none, provider: "claude" };
    expect(pickChoices(providers, { ...claude, mode: "plan" }).mode).toBe("plan");
    expect(pickChoices(providers, { ...claude, mode: "gone" }).mode).toBe("auto");
    expect(pickChoices(providers, claude).mode).toBe("auto");
    const odd: PaseoProvider[] = [{ ...providers[0], default_mode: "missing" } as PaseoProvider];
    expect(pickChoices(odd, claude).mode).toBe("plan");
  });

  it("modeFallsBackToDefaultModeWhenProviderHasNoModes", () => {
    // Paseo starts in "Always Ask" when run gets no --mode, whatever
    // provider ls reports as the default, so the default is always sent.
    expect(pickChoices(providers, { ...none, provider: "codex", mode: "plan" }).mode).toBe("auto");
  });

  it("modeSurvivesWhenModelIsMissing", () => {
    const noModels: PaseoProvider[] = [{ ...providers[0], models: [] } as PaseoProvider];
    expect(pickChoices(noModels, { ...none, provider: "claude" }).mode).toBe("auto");
  });
});
