import { describe, expect, it } from "vitest";
import type { PaseoProvider } from "../../api/types";
import { pickChoices } from "./choices";

const providers: PaseoProvider[] = [
  {
    id: "claude",
    label: "Claude",
    default_mode: "auto",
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
    models: [{ id: "gpt", label: "GPT", thinking: ["low", "high"], default_thinking: "low" }],
  },
];

describe("pickChoices", () => {
  it("keepsSavedWhenOffered", () => {
    expect(pickChoices(providers, { provider: "codex", model: "gpt", thinking: "high" })).toEqual({
      provider: "codex",
      model: "gpt",
      thinking: "high",
    });
  });

  it("fallsBackWhenSavedMissing", () => {
    expect(pickChoices(providers, { provider: "gone", model: "x", thinking: "y" })).toEqual({
      provider: "claude",
      model: "opus",
      thinking: "medium",
    });
    expect(pickChoices(providers, { provider: "claude", model: "opus", thinking: "max" })).toEqual({
      provider: "claude",
      model: "opus",
      thinking: "medium",
    });
  });

  it("emptyThinkingWhenModelHasNone", () => {
    expect(pickChoices(providers, { provider: "claude", model: "haiku", thinking: "low" })).toEqual(
      {
        provider: "claude",
        model: "haiku",
        thinking: "",
      },
    );
  });

  it("picksFirstOptionWhenDefaultThinkingIsNotOffered", () => {
    const odd: PaseoProvider[] = [
      {
        id: "p",
        label: "P",
        default_mode: "auto",
        models: [
          { id: "m", label: "M", thinking: ["low", "high"], default_thinking: "" },
          { id: "n", label: "N", thinking: ["low", "high"], default_thinking: "max" },
        ],
      },
    ];
    expect(pickChoices(odd, { provider: "p", model: "m", thinking: null }).thinking).toBe("low");
    expect(pickChoices(odd, { provider: "p", model: "n", thinking: null }).thinking).toBe("low");
  });
});
