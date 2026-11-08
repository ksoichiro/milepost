import { expect, it } from "vitest";
import { pathPattern, worktreeFilePath } from "./filePaths";

const wt = "/home/me/wt";

it("acceptsRelativePathsAndPathsUnderTheWorktree", () => {
  expect(worktreeFilePath("docs/a.md", wt)).toBe("docs/a.md");
  expect(worktreeFilePath("./docs/a.md", wt)).toBe("docs/a.md");
  expect(worktreeFilePath("/home/me/wt/docs/a.md", wt)).toBe("docs/a.md");
  expect(worktreeFilePath("Makefile.go", wt)).toBe("Makefile.go");
  expect(worktreeFilePath("go.mod", wt)).toBe("go.mod");
});

it("rejectsWhatIsNotAFileInTheWorktree", () => {
  expect(worktreeFilePath("/etc/hosts.conf", wt)).toBeUndefined();
  expect(worktreeFilePath("/home/me/other/a.md", wt)).toBeUndefined();
  expect(worktreeFilePath("../a.md", wt)).toBeUndefined();
  expect(worktreeFilePath("docs/", wt)).toBeUndefined();
  expect(worktreeFilePath("https://example.com/a.md", wt)).toBeUndefined();
  expect(worktreeFilePath("two words.md", wt)).toBeUndefined();
  expect(worktreeFilePath("e.g", wt)).toBeUndefined();
  expect(worktreeFilePath("example.com", wt)).toBeUndefined();
  expect(worktreeFilePath("v1.2", wt)).toBeUndefined();
});

it("findsPathsInTextButNotInUrlsOrAddresses", () => {
  const found = (text: string) => [...text.matchAll(pathPattern)].map((m) => m[0]);
  expect(found("See docs/a.md. Then (src/b.ts), done.")).toEqual(["docs/a.md", "src/b.ts"]);
  expect(found("https://example.com/docs/a.md and me@example.com")).toEqual([]);
});
