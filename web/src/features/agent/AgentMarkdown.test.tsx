import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { expect, it, vi } from "vitest";
import { AgentMarkdown } from "./AgentMarkdown";
import { OpenFileProvider } from "./openFile";

function setup(text: string) {
  const open = vi.fn();
  render(
    <OpenFileProvider value={{ open, worktree: "/w" }}>
      <AgentMarkdown>{text}</AgentMarkdown>
    </OpenFileProvider>,
  );
  return open;
}

it("opensAPathInPlainText", async () => {
  const open = setup("Please review docs/spec.md today.");
  await userEvent.click(screen.getByRole("button", { name: "docs/spec.md" }));
  expect(open).toHaveBeenCalledWith("docs/spec.md");
});

it("opensAPathInInlineCodeAndMakesAnAbsoluteOneRelative", async () => {
  const open = setup("Edited `/w/src/a.ts` and `docs/b.md`.");
  await userEvent.click(screen.getByRole("button", { name: "/w/src/a.ts" }));
  await userEvent.click(screen.getByRole("button", { name: "docs/b.md" }));
  expect(open.mock.calls).toEqual([["src/a.ts"], ["docs/b.md"]]);
});

it("leavesFencedCodeUrlsAndOutsidePathsAlone", () => {
  setup("```\ndocs/a.md\n```\n\nhttps://example.com/x.md and /etc/a.conf and `rm -rf x`");
  expect(screen.queryByRole("button")).toBeNull();
  expect(screen.getByRole("link", { name: "https://example.com/x.md" })).toBeInTheDocument();
});

it("isPlainMarkdownWithoutAViewer", () => {
  render(<AgentMarkdown>{"See docs/a.md"}</AgentMarkdown>);
  expect(screen.queryByRole("button")).toBeNull();
});

it("doesNotBreakOnAnAgentWrittenLinkWithABadEscape", () => {
  setup("[x](milepost-file:%E0%A4%A)");
  expect(screen.getByRole("button", { name: "x" })).toBeInTheDocument();
});

vi.mock("../task-detail/mermaid", () => ({
  renderMermaid: () =>
    Promise.resolve('<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1 1"/>'),
  svgImageUrl: () => "data:image/svg+xml;charset=utf-8,x",
}));

it("drawsMermaidWithAndWithoutAViewer", async () => {
  setup("```mermaid\ngraph TD; A-->B\n```");
  render(<AgentMarkdown>{"```mermaid\npie\n```"}</AgentMarkdown>);
  await waitFor(() => expect(screen.getAllByRole("img", { name: "Diagram" })).toHaveLength(2));
});
