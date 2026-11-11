import { expect, test } from "vitest";
import { layoutGraph, type GraphInput } from "./graphLayout";

function c(sha: string, ...parents: string[]): GraphInput {
  return { sha, parents };
}

// Edges as compact strings: "in 1>0" enters the dot from lane 1, "pass 2"
// runs straight through lane 2, "out 0>1" leaves the dot towards lane 1.
function edges(rows: ReturnType<typeof layoutGraph>): string[][] {
  return rows.map((row) =>
    row.edges.map((e) => (e.kind === "pass" ? `pass ${e.from}` : `${e.kind} ${e.from}>${e.to}`)),
  );
}

test("linearHistoryStaysOnLaneZero", () => {
  const rows = layoutGraph([c("c", "b"), c("b", "a"), c("a")]);
  expect(rows.map((r) => r.lane)).toEqual([0, 0, 0]);
  expect(edges(rows)).toEqual([["out 0>0"], ["in 0>0", "out 0>0"], ["in 0>0"]]);
  expect(rows.map((r) => r.width)).toEqual([1, 1, 1]);
});

test("featureBranchForksAndMerges", () => {
  // m2 merges f1; f1 and m1 both sit on m0.
  const rows = layoutGraph([c("m2", "m1", "f1"), c("f1", "m0"), c("m1", "m0"), c("m0")], "m2");
  expect(rows.map((r) => r.lane)).toEqual([0, 1, 0, 0]);
  expect(edges(rows)).toEqual([
    ["out 0>0", "out 0>1"],
    ["pass 0", "in 1>1", "out 1>1"],
    ["in 0>0", "pass 1", "out 0>0"],
    ["in 0>0", "in 1>0"],
  ]);
  expect(rows.map((r) => r.width)).toEqual([2, 2, 2, 2]);
});

test("mainKeepsLaneZeroWhenANewerBranchComesFirst", () => {
  // feat is newer than main's tip, yet main runs down the left edge.
  const rows = layoutGraph([c("f1", "m1"), c("m1", "m0"), c("m0")], "m1");
  expect(rows.map((r) => r.lane)).toEqual([1, 0, 0]);
  // No line above main's tip: lane 0 is only reserved until it appears.
  expect(edges(rows)[0]).toEqual(["out 1>1"]);
  expect(edges(rows)[1]).toEqual(["in 1>0", "out 0>0"]);
});

test("twoBranchesOnOneParentConverge", () => {
  const rows = layoutGraph([c("a1", "p"), c("b1", "p"), c("p")]);
  expect(rows.map((r) => r.lane)).toEqual([0, 1, 0]);
  expect(edges(rows)[2]).toEqual(["in 0>0", "in 1>0"]);
});

test("freedLaneIsReused", () => {
  // x ends at its root, so y takes lane 1 again.
  const rows = layoutGraph([c("m1", "m0"), c("x"), c("m0", "r"), c("y", "r"), c("r")]);
  expect(rows.map((r) => r.lane)).toEqual([0, 1, 0, 1, 0]);
});

test("parentOutsideTheWindowRunsToTheBottom", () => {
  const rows = layoutGraph([c("b", "a"), c("a", "hidden")]);
  expect(edges(rows)[1]).toEqual(["in 0>0", "out 0>0"]);
  // Lines still leaving the last row continue below the window.
  expect(rows[1]?.open).toBe(true);
});

test("mainTipOutsideTheWindowReservesNothing", () => {
  const rows = layoutGraph([c("f1", "f0"), c("f0")], "elsewhere");
  expect(rows.map((r) => r.lane)).toEqual([0, 0]);
});
