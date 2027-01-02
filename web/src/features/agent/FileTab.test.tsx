import { screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import { expect, it, vi } from "vitest";
import { renderWithProviders } from "../../test/render";
import { server } from "../../test/server";
import { FileTab } from "./FileTab";

function serve(body: object | null, status = 200) {
  server.use(
    http.get("*/api/v1/agent-sessions/s1/file", ({ request }) => {
      expect(new URL(request.url).searchParams.get("path")).toBeTruthy();
      return status === 200
        ? HttpResponse.json(body)
        : HttpResponse.json({ title: "x", detail: "gone", status }, { status });
    }),
  );
}

it("rendersAMarkdownFile", async () => {
  serve({
    path: "docs/a.md",
    kind: "text",
    size: 8,
    content: "# Heading\n",
    change: "",
    diff: "",
    media_type: "",
  });
  renderWithProviders(<FileTab sessionId="s1" path="docs/a.md" onClose={() => {}} />);
  expect(await screen.findByRole("heading", { name: "Heading" })).toBeInTheDocument();
});

it("showsOtherFilesAsPlainText", async () => {
  serve({
    path: "a.go",
    kind: "text",
    size: 8,
    content: "# not a heading\n",
    change: "",
    diff: "",
  });
  renderWithProviders(<FileTab sessionId="s1" path="a.go" onClose={() => {}} />);
  expect(await screen.findByText(/# not a heading/)).toBeInTheDocument();
  expect(screen.queryByRole("heading")).toBeNull();
});

it("explainsABinaryAndAnOversizeFile", async () => {
  serve({
    path: "a.png",
    kind: "binary",
    size: 2048,
    content: "",
    change: "",
    diff: "",
    media_type: "",
  });
  renderWithProviders(<FileTab sessionId="s1" path="a.png" onClose={() => {}} />);
  expect(await screen.findByText(/binary file \(2 KB\)/)).toBeInTheDocument();
});

it("showsAnImageFile", async () => {
  serve({
    path: "a.png",
    kind: "image",
    size: 4,
    content: "AAAA",
    media_type: "image/png",
    change: "",
    diff: "",
  });
  renderWithProviders(<FileTab sessionId="s1" path="a.png" onClose={() => {}} />);
  const img = await screen.findByRole("img", { name: "a.png" });
  expect(img).toHaveAttribute("src", "data:image/png;base64,AAAA");
});

it("explainsAFileThatIsGone", async () => {
  serve(null, 404);
  renderWithProviders(<FileTab sessionId="s1" path="a.md" onClose={() => {}} />);
  expect(await screen.findByText(/worktree was removed/)).toBeInTheDocument();
});

it("goesBackToTheAgentTab", async () => {
  serve({
    path: "a.md",
    kind: "text",
    size: 1,
    content: "x",
    change: "",
    diff: "",
    media_type: "",
  });
  const onClose = vi.fn();
  renderWithProviders(<FileTab sessionId="s1" path="a.md" onClose={onClose} />);
  await userEvent.click(screen.getByRole("button", { name: "Back to Agent" }));
  expect(onClose).toHaveBeenCalled();
});

it("highlightsAFileAndMarksItsChangedLines", async () => {
  const diff = [
    "diff --git a/a.go b/a.go",
    "--- a/a.go",
    "+++ b/a.go",
    "@@ -1,3 +1,3 @@",
    " package a",
    "-var old = 1",
    "+var added = 2",
    " ",
  ].join("\n");
  serve({
    path: "a.go",
    kind: "text",
    size: 30,
    content: "package a\nvar added = 2\n\n",
    change: "M",
    diff,
  });
  const { container } = renderWithProviders(
    <FileTab sessionId="s1" path="a.go" onClose={() => {}} />,
  );
  await screen.findByRole("table", { name: "Changes in this file" });
  const rows = container.querySelectorAll("[role=row]");
  expect([...rows].map((r) => r.getAttribute("data-kind"))).toEqual([
    "context",
    "del",
    "add",
    "context",
  ]);
  // Both the deleted and the added line are highlighted.
  await vi.waitFor(() => {
    expect(rows[1]!.querySelector(".hljs-keyword")).not.toBeNull();
    expect(rows[2]!.querySelector(".hljs-keyword")).not.toBeNull();
  });
});

it("marksEveryLineOfAnUntrackedFileAsAdded", async () => {
  serve({ path: "n.txt", kind: "text", size: 4, content: "a\nb\n", change: "?", diff: "" });
  const { container } = renderWithProviders(
    <FileTab sessionId="s1" path="n.txt" onClose={() => {}} />,
  );
  await screen.findByRole("table", { name: "Changes in this file" });
  expect(
    [...container.querySelectorAll("[role=row]")].map((r) => r.getAttribute("data-kind")),
  ).toEqual(["add", "add"]);
});

it("showsAnUnchangedFileWithoutDiffMarks", async () => {
  serve({
    path: "a.go",
    kind: "text",
    size: 12,
    content: "package a\n",
    change: "",
    diff: "",
    media_type: "",
  });
  const { container } = renderWithProviders(
    <FileTab sessionId="s1" path="a.go" onClose={() => {}} />,
  );
  await vi.waitFor(() => expect(container.querySelector(".hljs-keyword")).not.toBeNull());
  expect(screen.queryByRole("table")).toBeNull();
});

it("numbersTheLinesOfAnUnchangedFile", async () => {
  serve({
    path: "a.txt",
    kind: "text",
    size: 6,
    content: "a\nb\nc\n",
    change: "",
    diff: "",
    media_type: "",
  });
  const { container } = renderWithProviders(
    <FileTab sessionId="s1" path="a.txt" onClose={() => {}} />,
  );
  await screen.findByText("c");
  const nums = [...container.querySelectorAll("[data-kind=context] > [aria-hidden=true]")];
  expect(nums.map((e) => e.textContent)).toEqual(["1", "2", "3"]);
});

it("numbersTheNewSideOfAChangedFileAndLeavesDeletedLinesBlank", async () => {
  const diff = [
    "diff --git a/a.go b/a.go",
    "--- a/a.go",
    "+++ b/a.go",
    "@@ -1,2 +1,2 @@",
    " package a",
    "-var old = 1",
    "+var added = 2",
  ].join("\n");
  serve({
    path: "a.go",
    kind: "text",
    size: 30,
    content: "package a\nvar added = 2\n",
    change: "M",
    diff,
  });
  const { container } = renderWithProviders(
    <FileTab sessionId="s1" path="a.go" onClose={() => {}} />,
  );
  await screen.findByRole("table", { name: "Changes in this file" });
  const nums = [...container.querySelectorAll("[role=row] > [aria-hidden=true]")];
  expect(nums.map((e) => e.textContent)).toEqual(["1", "", "2"]);
});

it("showsTheOldLinesOfADeletedMarkdownFile", async () => {
  serve({
    path: "a.md",
    kind: "text",
    size: 0,
    content: "",
    change: "D",
    diff: "--- a/a.md\n+++ /dev/null\n@@ -1 +0,0 @@\n-# Gone\n",
    media_type: "",
  });
  renderWithProviders(<FileTab sessionId="s1" path="a.md" onClose={() => {}} />);
  expect(await screen.findByText("# Gone")).toBeInTheDocument();
});
