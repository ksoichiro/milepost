import { expect, test } from "vitest";
import { getPreferences } from "../../lib/preferences";
import {
  choiceLabel,
  effectiveAgentDefaults,
  pickAgentChoices,
  rememberChatChoices,
  rememberedChatChoices,
  resolveAgentChoices,
} from "./choices";

test("pickAgentChoices defaults to the default model and effort with auto mode", () => {
  expect(pickAgentChoices({ model: null, effort: null, mode: null })).toEqual({
    model: "",
    effort: "",
    mode: "auto",
  });
});

test("pickAgentChoices keeps remembered values and drops unknown ones", () => {
  expect(pickAgentChoices({ model: "opus", effort: "max", mode: "plan" })).toEqual({
    model: "opus",
    effort: "max",
    mode: "plan",
  });
  expect(pickAgentChoices({ model: "gpt", effort: "huge", mode: "yolo" })).toEqual({
    model: "",
    effort: "",
    mode: "auto",
  });
});

test("choiceLabel shows Default for the empty value", () => {
  expect(choiceLabel("")).toBe("Default");
  expect(choiceLabel("opus")).toBe("opus");
});

const unset = { model: "", effort: "", mode: "auto" };

test("effectiveAgentDefaults prefers the stored value, then the config value", () => {
  expect(
    effectiveAgentDefaults({
      agent_model: "opus",
      agent_model_default: "sonnet",
      agent_effort: null,
      agent_effort_default: "high",
      agent_mode: null,
      agent_mode_default: null,
    }),
  ).toEqual({ model: "opus", effort: "high", mode: "auto" });
});

test("resolveAgentChoices keeps a choice made against the current default", () => {
  const remembered = { model: "opus", effort: "max", mode: "plan" };
  const current = { model: "sonnet", effort: "", mode: "auto" };
  expect(resolveAgentChoices(remembered, current, current)).toEqual(remembered);
});

test("resolveAgentChoices follows a default changed since the choice, field by field", () => {
  const remembered = { model: "opus", effort: "max", mode: "plan" };
  const before = { model: "sonnet", effort: "", mode: "auto" };
  const current = { model: "haiku", effort: "", mode: "manual" };
  expect(resolveAgentChoices(remembered, before, current)).toEqual({
    model: "haiku",
    effort: "max",
    mode: "manual",
  });
});

test("resolveAgentChoices takes missing remembered defaults as unset", () => {
  const remembered = { model: "opus", effort: "", mode: "auto" };
  expect(resolveAgentChoices(remembered, null, unset)).toEqual(remembered);
  expect(resolveAgentChoices(remembered, null, { ...unset, model: "sonnet" })).toEqual({
    ...remembered,
    model: "sonnet",
  });
});

test("resolveAgentChoices keeps the remembered choices without settings", () => {
  const remembered = { model: "opus", effort: "", mode: "plan" };
  expect(resolveAgentChoices(remembered, unset, null)).toEqual(remembered);
});

test("rememberedChatChoices starts at the defaults with nothing stored", () => {
  expect(rememberedChatChoices()).toEqual({
    choices: { model: "", effort: "", mode: "auto" },
    defaults: null,
  });
});

test("chat choices are kept apart from the start dialog's", () => {
  const defaults = { model: "sonnet", effort: "", mode: "auto" };
  rememberChatChoices({ model: "opus", effort: "high", mode: "auto" }, defaults);
  expect(rememberedChatChoices()).toEqual({
    choices: { model: "opus", effort: "high", mode: "auto" },
    defaults,
  });
  expect(getPreferences()).toMatchObject({ agentModel: null, agentEffort: null });
});

test("rememberedChatChoices drops values no longer offered", () => {
  rememberChatChoices({ model: "gpt", effort: "huge", mode: "auto" }, null);
  expect(rememberedChatChoices().choices).toEqual({ model: "", effort: "", mode: "auto" });
});
