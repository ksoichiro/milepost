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

test("savedFiltersBecomeScopedCommands", () => {
  const filters = [{ id: "f1", name: "Bugs", query: "label:bug" }];
  const found = commandsFor("MOD", "bug", false, [], false, false, filters);
  expect(found).toEqual([
    { id: "saved-filter", label: "Filter: Bugs", scoped: true, query: "label:bug" },
  ]);
  expect(commandsFor(undefined, "bug", false, [], false, false, filters)).toEqual([]);
});

test("openTerminalNeedsAProjectAndAServerThatAllowsIt", () => {
  const ids = (prefix: string | undefined, terminals: boolean) =>
    commandsFor(prefix, "terminal", false, [], false, false, [], true, true, terminals).map(
      (command) => command.id,
    );
  expect(ids("MOD", true)).toEqual(["terminal"]);
  expect(ids("MOD", false)).toEqual([]);
  expect(ids(undefined, true)).toEqual([]);
});
