import { expect, test } from "vitest";
import { answerBlank, findBlanks, labelParts } from "./blanks";

function labels(body: string) {
  return findBlanks(body).map((blank) => blank.label);
}

test("labelIsTheTextAfterTheFirstColon", () => {
  const body = [
    "- Version: **[TBD: target version]**",
    "- 対象: **[要確認：対象バージョン]**",
    "- **[which biome]**",
    "- **[TBD: a: b]**",
  ].join("\n");
  expect(labels(body)).toEqual(["target version", "対象バージョン", "which biome", "a: b"]);
});

test("plainStrongTextIsNotABlank", () => {
  expect(labels("**Goal**: ship it. **[partly] bracketed**")).toEqual([]);
});

test("markersInCodeAreNotBlanks", () => {
  const body = [
    "The format is `**[TBD: what is needed]**`.",
    "",
    "```",
    "**[TBD: inside a block]**",
    "```",
    "",
    "**[TBD: real one]**",
  ].join("\n");
  expect(labels(body)).toEqual(["real one"]);
});

test("markersInTheOriginalTextFoldAreNotBlanks", () => {
  const body = [
    "**[TBD: current]**",
    "",
    "<details>",
    "<summary>Original text</summary>",
    "",
    "**[TBD: from an earlier proposal]**",
    "",
    "</details>",
  ].join("\n");
  expect(labels(body)).toEqual(["current"]);
});

test("offsetsCoverTheMarker", () => {
  const body = "Before **[TBD: x]** after";
  const [blank] = findBlanks(body);
  expect(blank && body.slice(blank.start, blank.end)).toBe("**[TBD: x]**");
});

test("answerReplacesOnlyThatMarker", () => {
  const body = "A **[TBD: same]** and B **[TBD: same]**";
  const second = findBlanks(body)[1];
  if (!second) throw new Error("no blank");
  const answered = answerBlank(body, second, "  yes  ");
  expect(answered).toBe("A **[TBD: same]** and B **same:** yes");
  expect(labels(answered)).toEqual(["same"]);
});

test("answerIsKeptOnOneLine", () => {
  const body = "**[TBD: x]**";
  const [blank] = findBlanks(body);
  if (!blank) throw new Error("no blank");
  expect(answerBlank(body, blank, "one\ntwo")).toBe("**x:** one two");
});

test("inlineCodeStaysInTheLabel", () => {
  const body = "**[要確認: 既存トークン `--ok` を使うか]**";
  expect(labels(body)).toEqual(["既存トークン `--ok` を使うか"]);
});

test("colonInCodeIsNotThePrefix", () => {
  expect(labels("**[`a:b` or c]**")).toEqual(["`a:b` or c"]);
});

test("codeOnlyStrongIsNotABlank", () => {
  expect(labels("**`[x]`**")).toEqual([]);
});

test("answerKeepsInlineCode", () => {
  const body = "**[TBD: use `--ok`]**";
  const [blank] = findBlanks(body);
  if (!blank) throw new Error("no blank");
  expect(answerBlank(body, blank, "yes")).toBe("**use `--ok`:** yes");
});

test("labelPartsSplitCodeSpans", () => {
  expect(labelParts("a `--ok` b ``x`y``")).toEqual([
    { code: false, text: "a " },
    { code: true, text: "--ok" },
    { code: false, text: " b " },
    { code: true, text: "x`y" },
  ]);
  expect(labelParts("plain")).toEqual([{ code: false, text: "plain" }]);
});

test("onlyTheTwoFixedPrefixesAreAskedDuringTheWork", () => {
  const during = (body: string) => findBlanks(body).map((blank) => blank.duringWork);
  expect(during("**[Ask during work: which layout]**")).toEqual([true]);
  expect(during("**[ask During Work : which layout]**")).toEqual([true]);
  expect(during("**[実行中に確認: どちらの配置にするか]**")).toEqual([true]);
  expect(during("**[実行中に確認：どちらの配置にするか]**")).toEqual([true]);
  expect(during("**[TBD: which layout]**")).toEqual([false]);
  expect(during("**[要確認: 実行中に確認: どちらにするか]**")).toEqual([false]);
  expect(during("**[実行中に確認]**")).toEqual([false]);
});

test("answeringAQuestionForTheWorkDropsItsMarker", () => {
  const body = "**[Ask during work: which layout]**";
  const [blank] = findBlanks(body);
  if (!blank) throw new Error("no blank");
  expect(answerBlank(body, blank, "rows")).toBe("**which layout:** rows");
});
