import { beforeEach, expect, it, vi } from "vitest";
import {
  commentsMessage,
  putComment,
  readComments,
  removeComment,
  removeSent,
  sortComments,
  type LineComment,
} from "./lineComments";

const comment = (over: Partial<LineComment> = {}): LineComment => ({
  path: "a.go",
  side: "new",
  line: 11,
  text: "right side",
  body: "Why?",
  ...over,
});

beforeEach(() => localStorage.clear());

it("keepsOneCommentPerLineInStorage", () => {
  putComment("s1", comment());
  putComment("s1", comment({ side: "old" }));
  putComment("s1", comment({ draft: "Why not?" }));
  expect(readComments("s1")).toEqual([comment({ draft: "Why not?" }), comment({ side: "old" })]);
  expect(JSON.parse(localStorage.getItem("milepost.lineComments.s1")!)).toHaveLength(2);
  expect(readComments("s2")).toEqual([]);

  removeComment("s1", comment());
  removeComment("s1", comment({ side: "old" }));
  expect(localStorage.getItem("milepost.lineComments.s1")).toBeNull();
});

it("ignoresBrokenStorage", () => {
  localStorage.setItem("milepost.lineComments.s1", "{");
  expect(readComments("s1")).toEqual([]);
  localStorage.setItem("milepost.lineComments.s1", JSON.stringify([{ path: 1 }, comment()]));
  expect(readComments("s1")).toEqual([comment()]);
});

it("keepsCommentsOnThePageWhenStorageIsFull", () => {
  const full = vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => {
    throw new Error("full");
  });
  putComment("full", comment());
  expect(readComments("full")).toEqual([comment()]);
  full.mockRestore();
  removeComment("full", comment());
  expect(readComments("full")).toEqual([]);
});

it("keepsACommentEditedWhileItWasSent", () => {
  putComment("s1", comment({ line: 1 }));
  putComment("s1", comment({ line: 2 }));
  const sent = readComments("s1");
  putComment("s1", comment({ line: 2, draft: "Something else" }));
  removeSent("s1", sent);
  expect(readComments("s1").map((c) => c.line)).toEqual([2]);
});

it("sortsByFileAndLine", () => {
  const list = [
    comment({ path: "gone.go", line: 1 }),
    comment({ path: "b.go", line: 1 }),
    comment({ line: 20 }),
    comment({ line: 3 }),
    comment({ line: 3, side: "old" }),
  ];
  expect(sortComments(list, ["b.go", "a.go"]).map((c) => `${c.path} ${c.side} ${c.line}`)).toEqual([
    "b.go new 1",
    "a.go old 3",
    "a.go new 3",
    "a.go new 20",
    "gone.go new 1",
  ]);
});

it("tellsTheAgentTheFileTheLineAndTheSide", () => {
  const text = commentsMessage([
    comment({ side: "old", text: "left side", body: "Keep this" }),
    comment({ body: "Why?", draft: " Why this?\nSee above. " }),
  ]);
  expect(text).toContain("a.go, old line 11:\n> left side\n\nKeep this");
  expect(text).toContain("a.go, line 11:\n> right side\n\nWhy this?\nSee above.");
  expect(text).toContain("as it was before your changes");
  expect(commentsMessage([comment()])).not.toContain("old line");
});
