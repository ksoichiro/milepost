import { expect, test } from "vitest";
import { askPrompt } from "./askPrompt";

const task = { display_id: "MOD-1", title: "Add the ore generation config" };

test("askPromptWithoutObjectionNamesTheTask", () => {
  expect(askPrompt(task)).toBe(
    "Please check MOD-1 (Add the ore generation config) against the repository.",
  );
});

test("askPromptWithObjectionAddsLabelAndReason", () => {
  expect(askPrompt(task, { kind: "gone", reason: "Removed in `web/src/x.tsx`." })).toBe(
    "Please check MOD-1 (Add the ore generation config) against the repository.\n\n" +
      "Refine objection (target gone): Removed in `web/src/x.tsx`.",
  );
});

test("askPromptKeepsAnUnknownKindAsIs", () => {
  expect(askPrompt(task, { kind: "odd", reason: "why" })).toContain("Refine objection (odd): why");
});
