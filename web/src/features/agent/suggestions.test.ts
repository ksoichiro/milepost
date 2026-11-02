import { describe, expect, test } from "vitest";
import { extractSuggestions, replyText, suggestionSource } from "./suggestions";
import type { SuggestionTopic } from "./suggestions";
import type { TimelineItem } from "./timeline";

const labels = (topics: SuggestionTopic[]) => topics.map((t) => t.options.map((o) => o.label));

describe("extractSuggestions", () => {
  test("three numbered items ending in a question give one topic", () => {
    const text = [
      "実装方針は次の3つが考えられます。",
      "",
      "1. **既存の mutation を再利用する** (推奨)",
      "2. 新しい API を追加する",
      "3. 何もしない",
      "",
      "どれにしますか。",
    ].join("\n");
    const topics = extractSuggestions(text);
    expect(topics).toHaveLength(1);
    expect(topics[0]?.options.map((o) => o.number)).toEqual([1, 2, 3]);
    expect(labels(topics)).toEqual([
      ["既存の mutation を再利用する (推奨)", "新しい API を追加する", "何もしない"],
    ]);
  });

  test("circled numbers and 1) / 1、 markers are recognised", () => {
    const circled = "進め方を選んでください。\n① まず修正する\n② 先に調査する";
    expect(labels(extractSuggestions(circled))).toEqual([["まず修正する", "先に調査する"]]);
    const paren = "Which one?\n1) Keep it\n2) Drop it";
    expect(labels(extractSuggestions(paren))).toEqual([["Keep it", "Drop it"]]);
    const comma = "どちらにしますか？\n1、そのまま\n2、変更する";
    expect(labels(extractSuggestions(comma))).toEqual([["そのまま", "変更する"]]);
  });

  test("two lists restarting at 1 give two topics with their headings", () => {
    const text = [
      "確認したい点が2つあります。",
      "",
      "**保存先について:**",
      "1. SQLite",
      "2. ファイル",
      "",
      "### 表示方法",
      "1. 一覧",
      "2. カード",
      "",
      "それぞれ教えてください。",
    ].join("\n");
    const topics = extractSuggestions(text);
    expect(topics.map((t) => t.heading)).toEqual(["保存先について", "表示方法"]);
    expect(labels(topics)).toEqual([
      ["SQLite", "ファイル"],
      ["一覧", "カード"],
    ]);
  });

  test("continuation lines and nested bullets do not change a label", () => {
    const text = [
      "Choose one:",
      "1. Use the cache",
      "   it is faster but may be stale",
      "   - risk: stale reads",
      "   - risk: memory",
      "",
      "2. Skip the cache",
      "   - simpler",
      "",
      "Which do you prefer?",
    ].join("\n");
    expect(labels(extractSuggestions(text))).toEqual([["Use the cache", "Skip the cache"]]);
  });

  test("a numbered list in a report with no question gives nothing", () => {
    const text = [
      "調査結果をまとめます。",
      "",
      "1. 設定ファイルを確認した",
      "2. テストを実行した",
      "3. 問題は見つからなかった",
      "",
      "以上です。",
    ].join("\n");
    expect(extractSuggestions(text)).toEqual([]);
  });

  test("English gate: a question mark passes, a plain report does not", () => {
    const asked = "There are two ways.\n1. Rebase\n2. Merge\n\nWhich do you prefer?";
    expect(labels(extractSuggestions(asked))).toEqual([["Rebase", "Merge"]]);
    const plain = "Done. Changes:\n1. Rebase\n2. Merge\n\nAll tests pass.";
    expect(extractSuggestions(plain)).toEqual([]);
    const please = "Options:\n1. Rebase\n2. Merge\n\nPlease pick one.";
    expect(extractSuggestions(please)).toHaveLength(1);
    const letMeKnow = "Options:\n1. Rebase\n2. Merge\n\nLet me know how to proceed.";
    expect(extractSuggestions(letMeKnow)).toHaveLength(1);
  });

  test("a list not starting at 1, with 7 items, or with a long item gives nothing", () => {
    expect(extractSuggestions("どれですか？\n2. a\n3. b")).toEqual([]);
    const seven = ["どれですか？", ...[1, 2, 3, 4, 5, 6, 7].map((n) => `${n}. item ${n}`)].join(
      "\n",
    );
    expect(extractSuggestions(seven)).toEqual([]);
    const long = `どれですか？\n1. ${"あ".repeat(121)}\n2. short`;
    expect(extractSuggestions(long)).toEqual([]);
  });

  test("a list before the last level 2 heading is ignored", () => {
    const text = ["どれにしますか？", "1. a", "2. b", "", "## 結果", "テストは成功しました。"].join(
      "\n",
    );
    expect(extractSuggestions(text)).toEqual([]);
  });

  test("only the last 1500 characters are searched when there is no heading", () => {
    const filler = "x".repeat(1600);
    const text = `どれですか？\n1. a\n2. b\n\n${filler}`;
    expect(extractSuggestions(text)).toEqual([]);
  });
});

const turn = (seq: number, error?: string): TimelineItem => ({
  kind: "turn",
  key: `t${seq}`,
  seq,
  durationMs: 10,
  ...(error ? { error } : {}),
});
const text = (seq: number, t: string): TimelineItem => ({
  kind: "text",
  key: `x${seq}`,
  seq,
  text: t,
});
const owner = (seq: number): TimelineItem => ({
  kind: "owner",
  key: `o${seq}`,
  seq,
  text: "hi",
  images: [],
});
const card = (seq: number, pending: boolean, toolName = "AskUserQuestion"): TimelineItem => ({
  kind: "card",
  key: `c${seq}`,
  seq,
  requestId: `r${seq}`,
  toolName,
  input: {},
  pending,
});

describe("suggestionSource", () => {
  test("returns the last text of the newest turn when idle", () => {
    const items = [
      owner(1),
      text(2, "first"),
      turn(3),
      owner(4),
      text(5, "a"),
      text(6, "b"),
      turn(7),
    ];
    expect(suggestionSource(items, "idle")).toEqual({ resultSeq: 7, text: "b" });
  });

  test("is undefined while running, after an owner message or on an error turn", () => {
    const items = [owner(1), text(2, "q"), turn(3)];
    expect(suggestionSource(items, "running")).toBeUndefined();
    expect(suggestionSource([...items, owner(4)], "idle")).toBeUndefined();
    expect(suggestionSource([owner(1), text(2, "q"), turn(3, "boom")], "idle")).toBeUndefined();
    expect(suggestionSource([], "idle")).toBeUndefined();
  });

  test("is undefined when the turn asked with AskUserQuestion", () => {
    expect(
      suggestionSource([owner(1), text(2, "q"), card(3, false), turn(4)], "idle"),
    ).toBeUndefined();
    const tool: TimelineItem = {
      kind: "tool",
      key: "k",
      seq: 3,
      id: "i",
      name: "AskUserQuestion",
      summary: "",
      input: {},
      isError: false,
      children: [],
    };
    expect(suggestionSource([owner(1), text(2, "q"), tool, turn(4)], "idle")).toBeUndefined();
  });

  test("is undefined when a card is pending, also inside a tool's children", () => {
    expect(
      suggestionSource([owner(1), text(2, "q"), card(3, true, "Bash"), turn(4)], "idle"),
    ).toBeUndefined();
    const parent: TimelineItem = {
      kind: "tool",
      key: "k",
      seq: 3,
      id: "i",
      name: "Task",
      summary: "",
      input: {},
      isError: false,
      children: [card(5, true, "Bash")],
    };
    expect(suggestionSource([owner(1), text(2, "q"), parent, turn(6)], "idle")).toBeUndefined();
  });

  test("an AskUserQuestion of an earlier turn does not hide the newest turn", () => {
    const items = [owner(1), card(2, false), turn(3), owner(4), text(5, "q"), turn(6)];
    expect(suggestionSource(items, "idle")).toEqual({ resultSeq: 6, text: "q" });
  });
});

describe("replyText", () => {
  const one: SuggestionTopic[] = [
    {
      options: [
        { number: 1, label: "Red" },
        { number: 2, label: "Blue" },
      ],
    },
  ];
  test("one topic gives N. label", () => {
    expect(replyText(one, [2])).toBe("2. Blue");
  });
  test("several topics give a line each, with the heading when present", () => {
    const topics: SuggestionTopic[] = [
      {
        heading: "保存先",
        options: [
          { number: 1, label: "SQLite" },
          { number: 2, label: "ファイル" },
        ],
      },
      {
        options: [
          { number: 1, label: "一覧" },
          { number: 2, label: "カード" },
        ],
      },
    ];
    expect(replyText(topics, [2, 1])).toBe("保存先: 2. ファイル\n1. 一覧");
  });
});
