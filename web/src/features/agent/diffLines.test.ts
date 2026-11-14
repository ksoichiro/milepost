import { expect, it } from "vitest";
import { allAdded, parseDiff, sides } from "./diffLines";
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
