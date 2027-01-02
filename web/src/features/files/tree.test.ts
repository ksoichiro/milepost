import { expect, it } from "vitest";
import { buildTree, filterFiles, readingOrder } from "./tree";

const file = (path: string) => ({ path });

it("groupsFilesByDirectoryAndJoinsSingleDirectories", () => {
  const tree = buildTree([
    file("web/src/features/a.ts"),
    file("web/src/features/b.ts"),
    file("README.md"),
    file("internal/x.go"),
    file("internal/store/y.go"),
  ]);
  expect(tree).toEqual([
    {
      kind: "dir",
      name: "internal",
      path: "internal",
      children: [
        {
          kind: "dir",
          name: "store",
          path: "internal/store",
          children: [
            {
              kind: "file",
              name: "y.go",
              path: "internal/store/y.go",
              file: file("internal/store/y.go"),
            },
          ],
        },
        { kind: "file", name: "x.go", path: "internal/x.go", file: file("internal/x.go") },
      ],
    },
    {
      kind: "dir",
      name: "web/src/features",
      path: "web/src/features",
      children: [
        {
          kind: "file",
          name: "a.ts",
          path: "web/src/features/a.ts",
          file: file("web/src/features/a.ts"),
        },
        {
          kind: "file",
          name: "b.ts",
          path: "web/src/features/b.ts",
          file: file("web/src/features/b.ts"),
        },
      ],
    },
    { kind: "file", name: "README.md", path: "README.md", file: file("README.md") },
  ]);
});

it("readsFilesInTheOrderOfTheTree", () => {
  const files = ["z.go", "b/2.go", "a/9.go", "b/a/1.go"].map(file);
  expect(readingOrder(buildTree(files)).map((f) => f.path)).toEqual([
    "a/9.go",
    "b/a/1.go",
    "b/2.go",
    "z.go",
  ]);
});

it("filtersByPartOfThePathIgnoringCase", () => {
  const files = ["web/App.tsx", "docs/web-ui.md", "main.go"].map(file);
  expect(filterFiles(files, " WEB ").map((f) => f.path)).toEqual(["web/App.tsx", "docs/web-ui.md"]);
  expect(filterFiles(files, "")).toHaveLength(3);
});
