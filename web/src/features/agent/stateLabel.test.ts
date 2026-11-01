import { expect, test } from "vitest";
import { stateLabel } from "./stateLabel";

test("attentionReplacesWaitingLabels", () => {
  expect(stateLabel("idle", false, "Conflict")).toBe("Conflict");
  expect(stateLabel("idle", false, "CI failing")).toBe("CI failing");
  expect(stateLabel("requires_action", true, "Conflict")).toBe("Conflict");
});

test("attentionNeverHidesFailedOrFinished", () => {
  expect(stateLabel("failed", false, "Conflict")).toBe("Failed");
  expect(stateLabel("finished", false, "CI failing")).toBe("Finished");
});

test("emptyAttentionKeepsStateLabels", () => {
  expect(stateLabel("idle", false, "")).toBe("Your turn");
  expect(stateLabel("requires_action", true, "")).toBe("Question");
  expect(stateLabel("running", false)).toBe("Working");
});
