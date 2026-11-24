import { expect, test } from "vitest";
import { commandsFor } from "./commands";

test("review command is offered only for an eligible task", () => {
  expect(commandsFor("MOD", "review", false, [], false, true).map((c) => c.label)).toContain(
    "Review this task's changes",
  );
  expect(commandsFor("MOD", "review").map((c) => c.label)).not.toContain(
    "Review this task's changes",
  );
});
