import { expect, test } from "vitest";
import type { AgentEvent } from "../../api/types";
import { matchSlash, slashCommands } from "./slashCommands";

function init(seq: number, payload: unknown): AgentEvent {
  return {
    session_id: "s1",
    seq,
    source: "claude",
    type: "system/init",
    payload,
    created_at: "2026-11-19T00:00:00Z",
  } as AgentEvent;
}

test("slashCommandsJoinsCommandsAndSkillsFromTheNewestInit", () => {
  const events = [
    init(1, { slash_commands: ["old"] }),
    init(5, { slash_commands: ["compact", "/review"], skills: ["fuda:fuda-workflow", "compact"] }),
  ];
  expect(slashCommands(events)).toEqual(["compact", "fuda:fuda-workflow", "review"]);
});

test("slashCommandsIsEmptyWithoutAnInitOrLists", () => {
  expect(slashCommands([])).toEqual([]);
  expect(slashCommands([init(1, { model: "m" })])).toEqual([]);
});

test("matchSlashPutsPrefixMatchesFirstAndNeedsASlashWithoutSpace", () => {
  const names = ["plan", "fuda:planner", "compact"];
  expect(matchSlash("/pl", names)).toEqual(["plan", "fuda:planner"]);
  expect(matchSlash("/an", names)).toEqual(["plan", "fuda:planner"]);
  expect(matchSlash("/", names)).toEqual(names);
  expect(matchSlash("/plan x", names)).toEqual([]);
  expect(matchSlash("hello /pl", names)).toEqual([]);
});
