import { expect, it } from "vitest";
import {
  allAdded,
  foldRows,
  missingNewline,
  numberRows,
  pairRows,
  parseDiff,
  sides,
} from "./diffLines";
import { splitLines } from "./highlight";

it("parsesAWholeFileHunk", () => {
  const rows = parseDiff(
    "diff --git a/f b/f\nindex 1..2 100644\n--- a/f\n+++ b/f\n@@ -1,2 +1,2 @@\n a\n-b\n+c\n\\ No newline at end of file\n",
  );
  expect(rows).toEqual([
    { kind: "context", text: "a" },
    { kind: "del", text: "b" },
    { kind: "add", text: "c" },
  ]);
  expect(sides(rows)).toEqual({ oldText: "a\nb", newText: "a\nc" });
});

it("marksEveryLineOfANewFileAsAdded", () => {
  expect(allAdded("x\ny\n").map((r) => r.kind)).toEqual(["add", "add"]);
});

it("splitsHighlightedHtmlByLineKeepingSpansBalanced", () => {
  expect(splitLines('<span class="c">/* a\nb */</span>\nx')).toEqual([
    '<span class="c">/* a</span>',
    '<span class="c">b */</span>',
    "x",
  ]);
});

const rowsOf = (marks: string) =>
  [...marks].map((mark, i) => ({
    kind: mark === "+" ? ("add" as const) : mark === "-" ? ("del" as const) : ("context" as const),
    text: `${i}`,
  }));

it("numbersTheOldAndTheNewSide", () => {
  expect(numberRows(rowsOf(" -+ ")).map(({ old, new: now }) => [old, now])).toEqual([
    [1, 1],
    [2, null],
    [null, 2],
    [3, 3],
  ]);
});

it("foldsUnchangedLinesAwayFromTheChanges", () => {
  // 10 unchanged, a change, 20 unchanged, a change, 2 unchanged.
  const rows = rowsOf(" ".repeat(10) + "+" + " ".repeat(20) + "-" + "  ");
  expect(foldRows(rows)).toEqual([
    { folded: true, from: 0, to: 7 },
    { folded: false, from: 7, to: 14 },
    { folded: true, from: 14, to: 28 },
    { folded: false, from: 28, to: 34 },
  ]);
});

// A button in place of a few lines saves nothing.
it("keepsAShortUnchangedRun", () => {
  const rows = rowsOf("+" + " ".repeat(9) + "+");
  expect(foldRows(rows)).toEqual([{ folded: false, from: 0, to: 11 }]);
  expect(foldRows(rowsOf("+" + " ".repeat(10) + "+")).map((s) => s.folded)).toEqual([
    false,
    true,
    false,
  ]);
});

it("pairsDeletedLinesWithTheAddedOnesAfterThem", () => {
  const rows = rowsOf(" --+ +");
  expect(pairRows(rows, 0, rows.length)).toEqual([
    [0, 0],
    [1, 3],
    [2, null],
    [4, 4],
    [null, 5],
  ]);
});

it("tellsWhichSideLacksTheLastNewline", () => {
  const head = "--- a/f\n+++ b/f\n@@ -1 +1 @@\n";
  const note = "\\ No newline at end of file\n";
  expect(missingNewline(`${head}-a\n${note}+a\n`)).toBe("old");
  expect(missingNewline(`${head}-a\n+a\n${note}`)).toBe("new");
  expect(missingNewline(`${head}-a\n${note}+b\n${note}`)).toBeNull();
  expect(missingNewline(`${head}-a\n+b\n`)).toBeNull();
});
