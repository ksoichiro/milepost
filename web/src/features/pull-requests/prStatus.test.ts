import { describe, expect, it } from "vitest";
import { checkMark, prStateKey, prWords } from "./prStatus";

const open = {
  number: 1,
  state: "OPEN",
  is_draft: false,
  checks: "failing",
  mergeable: "MERGEABLE",
};

describe("prWords", () => {
  it("joinsStateChecksAndMergeability", () => {
    expect(prWords(open, { glyphs: true })).toBe("Open · ✗ Checks failing · Mergeable");
    expect(prWords(open, { glyphs: false })).toBe("Open · Checks failing · Mergeable");
  });

  it("showsDraftPendingConflicts", () => {
    const pr = {
      number: 2,
      state: "OPEN",
      is_draft: true,
      checks: "pending",
      mergeable: "CONFLICTING",
    };
    expect(prWords(pr, { glyphs: true })).toBe("Draft · ● Checks pending · Conflicts");
  });

  it("skipsNoChecksAndShowsCheckingMergeability", () => {
    const pr = { number: 3, state: "OPEN", checks: "none", mergeable: "UNKNOWN" };
    expect(prWords(pr, { glyphs: true })).toBe("Open · Checking mergeability");
  });

  it("showsOnlyTheStateOfMergedAndClosed", () => {
    const merged = { number: 4, state: "MERGED", checks: "passing", mergeable: "MERGEABLE" };
    expect(prWords(merged, { glyphs: true })).toBe("Merged");
    expect(prWords({ number: 5, state: "CLOSED", checks: "failing" }, { glyphs: true })).toBe(
      "Closed",
    );
  });

  it("isEmptyWhenNeverChecked", () => {
    expect(prWords({ number: 6, state: null }, { glyphs: true })).toBe("");
    expect(prWords({ number: 6 }, { glyphs: false })).toBe("");
  });
});

describe("checkMark", () => {
  it("mapsChecksOfOpenPullRequests", () => {
    expect(checkMark({ ...open, checks: "passing" })).toBe("✓");
    expect(checkMark(open)).toBe("✗");
    expect(checkMark({ ...open, checks: "pending" })).toBe("●");
    expect(checkMark({ ...open, checks: "none" })).toBeNull();
    expect(checkMark({ ...open, checks: null })).toBeNull();
  });

  it("isNullForMergedClosedAndUnchecked", () => {
    expect(checkMark({ number: 1, state: "MERGED", checks: "passing" })).toBeNull();
    expect(checkMark({ number: 1, state: "CLOSED", checks: "failing" })).toBeNull();
    expect(checkMark({ number: 1 })).toBeNull();
  });
});

describe("prStateKey", () => {
  it("distinguishesDraft", () => {
    expect(prStateKey(open)).toBe("open");
    expect(prStateKey({ ...open, is_draft: true })).toBe("draft");
    expect(prStateKey({ number: 1, state: "MERGED" })).toBe("merged");
    expect(prStateKey({ number: 1, state: "CLOSED" })).toBe("closed");
    expect(prStateKey({ number: 1, state: null })).toBeNull();
  });
});
