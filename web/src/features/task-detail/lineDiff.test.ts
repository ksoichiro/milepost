import { expect, test } from "vitest";
import { lineDiff } from "./lineDiff";

test("marksAddedRemovedAndKeptLines", () => {
  expect(lineDiff("a\nb\nc", "a\nx\nc\nd")).toEqual([
    { kind: "same", text: "a" },
    { kind: "del", text: "b" },
    { kind: "add", text: "x" },
    { kind: "same", text: "c" },
    { kind: "add", text: "d" },
  ]);
});

test("nullSidesCountAsEmpty", () => {
  expect(lineDiff(null, "a\nb")).toEqual([
    { kind: "add", text: "a" },
    { kind: "add", text: "b" },
  ]);
  expect(lineDiff("a", null)).toEqual([{ kind: "del", text: "a" }]);
});

test("hugeInputsFallBackToWholeReplacement", () => {
  const big = Array.from({ length: 1500 }, (_, i) => `l${i}`).join("\n");
  const other = Array.from({ length: 1500 }, (_, i) => `m${i}`).join("\n");
  const out = lineDiff(big, other);
  expect(out.filter((l) => l.kind === "del")).toHaveLength(1500);
  expect(out.filter((l) => l.kind === "add")).toHaveLength(1500);
});
