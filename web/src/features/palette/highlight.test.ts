import { expect, test } from "vitest";
import { splitHighlights } from "./highlight";

test("splitsMarkersIntoHits", () => {
  expect(splitHighlights("Add the \u0002ore\u0003 generation \u0002config\u0003")).toEqual([
    { text: "Add the ", hit: false },
    { text: "ore", hit: true },
    { text: " generation ", hit: false },
    { text: "config", hit: true },
  ]);
});

test("leavesBracketsAlone", () => {
  expect(splitHighlights("[WIP] \u0002ore\u0003 <b>")).toEqual([
    { text: "[WIP] ", hit: false },
    { text: "ore", hit: true },
    { text: " <b>", hit: false },
  ]);
});

test("treatsADanglingStartAsAHitToTheEnd", () => {
  expect(splitHighlights("a \u0002b c")).toEqual([
    { text: "a ", hit: false },
    { text: "b c", hit: true },
  ]);
});

test("returnsPlainTextAsOneSegment", () => {
  expect(splitHighlights("plain")).toEqual([{ text: "plain", hit: false }]);
  expect(splitHighlights("")).toEqual([]);
});
