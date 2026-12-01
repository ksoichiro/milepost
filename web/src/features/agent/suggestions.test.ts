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
      "それぞれどちらにしますか。",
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
    const letMeKnow = "Steps:\n1. Rebase\n2. Merge\n\nLet me know how to proceed.";
    expect(extractSuggestions(letMeKnow)).toEqual([]);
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

  test("only the list after the last level 2 heading is offered", () => {
    const text = [
      "どれにしますか？",
      "1. old a",
      "2. old b",
      "",
      "## 結果",
      "どちらにしますか？",
      "1. new a",
      "2. new b",
    ].join("\n");
    expect(labels(extractSuggestions(text))).toEqual([["new a", "new b"]]);
  });

  test("only the last 1500 characters are searched when there is no heading", () => {
    const filler = "x".repeat(1600);
    expect(extractSuggestions(`どれですか？\n1. a\n2. b\n\n${filler}`)).toEqual([]);
    const inside = `${filler}\n\nどれですか？\n1. a\n2. b`;
    expect(labels(extractSuggestions(inside))).toEqual([["a", "b"]]);
  });

  test("a run whose numbering breaks refuses the whole message", () => {
    expect(extractSuggestions("どれですか？\n1. a\n2. b\n4. d")).toEqual([]);
    expect(extractSuggestions("どれですか？\n1. a\n2. b\nつまり\n3. c")).toEqual([]);
  });

  test("one invalid list next to a valid one refuses the whole message", () => {
    const text = "どれですか？\n1. a\n2. b\n\n別の話\n1. x\n2. y\n4. z";
    expect(extractSuggestions(text)).toEqual([]);
    const seven = [
      "どれですか？",
      "1. a",
      "2. b",
      "",
      "別",
      ...[1, 2, 3, 4, 5, 6, 7].map((n) => `${n}. i`),
    ];
    expect(extractSuggestions(seven.join("\n"))).toEqual([]);
  });

  test("decimals such as 1.5 are not items", () => {
    expect(extractSuggestions("どれですか？\n1.5 秒\n2.0 秒")).toEqual([]);
  });

  test("single emphasis and backticks are removed from labels", () => {
    const text = "どれですか？\n1. *fast* path\n2. `slow` _path_ with snake_case_name";
    expect(labels(extractSuggestions(text))).toEqual([
      ["fast path", "slow path with snake_case_name"],
    ]);
  });

  test("fenced code blocks are skipped", () => {
    const text = [
      "どれですか？",
      "```",
      "# comment",
      "1. in code",
      "2. in code",
      "```",
      "1. a",
      "2. b",
    ].join("\n");
    expect(labels(extractSuggestions(text))).toEqual([["a", "b"]]);
    const onlyCode = "どれですか？\n```\n1. x\n2. y\n```";
    expect(extractSuggestions(onlyCode)).toEqual([]);
  });

  test("the paragraph above a blank line before the list is the intro", () => {
    const text = "次の2点から選んでください。\n\n1. a\n2. b";
    expect(labels(extractSuggestions(text))).toEqual([["a", "b"]]);
    const underHeading = "## 実行方法の選択\n\n次から選んでください。\n\n1. a\n2. b";
    expect(labels(extractSuggestions(underHeading))).toEqual([["a", "b"]]);
  });

  test("a paragraph above the list without a question offers nothing", () => {
    const report = "結果をまとめます。\n\n以下の項目を確認しました。\n\n1. a\n2. b";
    expect(extractSuggestions(report)).toEqual([]);
    const headingAsks = "## どれにしますか\n\n以下を確認しました。\n\n1. a\n2. b";
    expect(extractSuggestions(headingAsks)).toEqual([]);
  });

  test("unrelated questions after a list of results or steps offer nothing", () => {
    const shapes = [
      "実装しました。\n\n1. 型を追加\n2. テストを追加\n\nPR を作成しますか？",
      "対応は次の通りです。\n\n1. 設定を変更\n2. ドキュメントを更新\n\nこの方針でよろしいですか？",
      "## 次にお願いしたいこと\n\n1. ブランチを確認\n2. 動作を確認\n\n確認できたらお知らせください。",
      "Changes made:\n\n1. Added the type\n2. Added tests\n\nShould I open a PR?",
    ];
    shapes.push(
      "残りは次の2点です。どちらも指示を待っています。\n\n1. PR をマージする\n2. タスクを Done にする",
      "残っているのは次の3つで、どれもあなたの判断です。\n\n1. merge するか\n2. Done にするか",
    );
    for (const text of shapes) expect(extractSuggestions(text)).toEqual([]);
  });

  test("recommended shapes with a cue still work", () => {
    expect(extractSuggestions("どうしますか？\n1. a\n2. b")).toHaveLength(1);
    expect(extractSuggestions("次の2点を選んでください。\n\n1. a\n2. b")).toHaveLength(1);
  });

  test("a list of questions is not options", () => {
    const text =
      "いくつか確認させてください。\n1. 保存先は SQLite でよいですか？\n2. 並び順はどうしますか？\n\nお知らせください。";
    expect(extractSuggestions(text)).toEqual([]);
    expect(extractSuggestions("Which?\n1. Is it ok?\n2. Or this")).toEqual([]);
  });

  test("a bold name is the label and its description is dropped", () => {
    const long = "あ".repeat(150);
    const text = [
      "進め方は2通りあります。",
      "",
      `1. **サブエージェント方式（おすすめ）**: ${long}`,
      `2. **直列方式**: ${long}`,
      "",
      "どれにしますか。",
    ].join("\n");
    expect(labels(extractSuggestions(text))).toEqual([
      ["サブエージェント方式（おすすめ）", "直列方式"],
    ]);
  });

  test("gate words need word boundaries", () => {
    expect(extractSuggestions("Steps:\n1. a\n2. b\n\nWhichever works. I was pleased.")).toEqual([]);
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
      resultImages: [],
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
      resultImages: [],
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
