import { expect, test } from "vitest";
import { appendWorkKindInstructions, renderLaunchText, workKindInstructions } from "./launchText";

test("substitutesAllPlaceholders", () => {
  const text = renderLaunchText(
    "{id}: {title} ({url}) again {id} in {language}",
    { display_id: "MOD-1", title: "Add ore" },
    "http://x/p/MOD/tasks/MOD-1",
    "Japanese",
  );
  expect(text).toBe("MOD-1: Add ore (http://x/p/MOD/tasks/MOD-1) again MOD-1 in Japanese");
});

test("titleContainingPlaceholderIsNotExpandedTwice", () => {
  const text = renderLaunchText("{title} {id}", { display_id: "A-1", title: "{id}" }, "u", "en");
  expect(text).toBe("{id} A-1");
});

test("workKindInstructionsFollowTheProjectOrderAndSkipEmptyOnes", () => {
  const kinds = [
    { name: "review", agent_instructions: "Answer the review." },
    { name: "spike", agent_instructions: "Do not commit." },
    { name: "quiet", agent_instructions: "" },
  ];
  expect(
    workKindInstructions(kinds, ["spike", "Review", "quiet"], ["REVIEW", "quiet", "spike"]),
  ).toBe("Do not commit.\n\nAnswer the review.");
  // A label the project does not use brings nothing.
  expect(workKindInstructions(kinds, ["spike"], ["review"])).toBe("");
});

test("appendWorkKindInstructionsAddsABlankLine", () => {
  expect(appendWorkKindInstructions("Work on A-1.\n", "Answer it.")).toBe(
    "Work on A-1.\n\nAnswer it.",
  );
  expect(appendWorkKindInstructions("Work on A-1.", "")).toBe("Work on A-1.");
});
