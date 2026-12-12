import { expect, test } from "vitest";
import { askPrompt } from "./askPrompt";

const task = { display_id: "MOD-1", title: "Add the ore generation config" };

test("askPromptWithoutObjectionNamesTheTask", () => {
  expect(askPrompt(task)).toBe(
    "Please check MOD-1 (Add the ore generation config) against the repository.",
  );
});

test("askPromptWithObjectionAddsLabelAndReason", () => {
  expect(askPrompt(task, { label: "target gone", reason: "Removed in `web/src/x.tsx`." })).toBe(
    "Please check MOD-1 (Add the ore generation config) against the repository.\n\n" +
      "Refine objection (target gone): Removed in `web/src/x.tsx`.",
  );
});

test("askPromptKeepsAnUnknownKindAsIs", () => {
  expect(askPrompt(task, { label: "odd", reason: "why" })).toContain("Refine objection (odd): why");
});

test("askPromptWithQuestionAsksForOptionsAndFillsTheBlankOnlyOnDecision", () => {
  const prompt = askPrompt(task, undefined, "Which version?");
  expect(prompt).toContain("Please check MOD-1 (Add the ore generation config)");
  expect(prompt).toContain("Open question: Which version?");
  expect(prompt).toMatch(/explain/i);
  expect(prompt).toMatch(/recommend/i);
  expect(prompt).toMatch(/do not fill in the blank until I decide/i);
  expect(prompt).toContain("**label:** answer");
});
