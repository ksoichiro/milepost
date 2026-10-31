import { expect, test } from "vitest";
import { choiceLabel, pickAgentChoices } from "./choices";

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
