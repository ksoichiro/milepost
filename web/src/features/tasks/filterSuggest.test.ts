import { expect, test } from "vitest";
import { applySuggestion, suggest, type FilterLookups } from "./filterSuggest";

const lookups: FilterLookups = {
  labels: ["ore", "needs review", "bug"],
  statuses: ["Todo", "In Progress", "Done"],
  types: ["Feature", "Bug"],
  milestones: ["v1"],
};

function pickFirst(text: string, caret: number) {
  const s = suggest(text, caret, lookups);
  const item = s?.items[0];
  if (s === null || item === undefined) throw new Error("no suggestion");
  return applySuggestion(text, s, item);
}

test("keyPrefixOffersKeysWithColon", () => {
  const s = suggest("la", 2, lookups);
  expect(s?.items.map((i) => i.token)).toEqual(["label:"]);
  expect(suggest("", 0, lookups)).toBeNull();
  expect(suggest("zzz", 3, lookups)).toBeNull();
});

test("negatedKeyKeepsTheMinus", () => {
  expect(suggest("-st", 3, lookups)?.items.map((i) => i.token)).toEqual(["-status:"]);
});

test("valueCandidatesFilterByTypedPart", () => {
  expect(suggest("label:", 6, lookups)?.items.map((i) => i.label)).toEqual([
    "ore",
    "needs review",
    "bug",
  ]);
  expect(suggest("label:re", 8, lookups)?.items.map((i) => i.label)).toEqual([
    "ore",
    "needs review",
  ]);
});

test("namesWithSpacesAreQuoted", () => {
  const s = suggest("label:needs", 11, lookups);
  expect(s?.items[0]?.token).toBe('label:"needs review"');
  // A quote already opened by the user is part of the token being replaced.
  expect(suggest('status:"in', 11, lookups)?.items[0]?.token).toBe('status:"In Progress"');
});

test("fixedValuesAndKeysWithoutValueLists", () => {
  expect(suggest("open:", 5, lookups)?.items.map((i) => i.label)).toEqual(["true", "false", "all"]);
  expect(suggest("priority:p", 10, lookups)?.items.map((i) => i.label)).toEqual([
    "P0",
    "P1",
    "P2",
    "P3",
  ]);
  expect(suggest("parent:", 7, lookups)).toBeNull();
});

test("noListWhenTheTokenIsAlreadyTheOnlyCandidate", () => {
  expect(suggest("label:ore", 9, { ...lookups, labels: ["ore"] })).toBeNull();
});

test("onlyTheTokenUnderTheCaretIsReplaced", () => {
  const text = "open:true la type:Bug";
  const result = pickFirst(text, 12);
  expect(result.text).toBe("open:true label: type:Bug");
  expect(result.caret).toBe(16);
});

test("pickingAValueAddsASpaceAndMovesPastIt", () => {
  const result = pickFirst("label:ne", 8);
  expect(result).toEqual({ text: 'label:"needs review" ', caret: 21 });
});
