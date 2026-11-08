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
  serve({ path: "docs/a.md", kind: "text", size: 8, content: "# Heading\n" });
  renderWithProviders(<FileTab sessionId="s1" path="docs/a.md" onClose={() => {}} />);
  expect(await screen.findByRole("heading", { name: "Heading" })).toBeInTheDocument();
});

it("showsOtherFilesAsPlainText", async () => {
  serve({ path: "a.go", kind: "text", size: 8, content: "# not a heading\n" });
  renderWithProviders(<FileTab sessionId="s1" path="a.go" onClose={() => {}} />);
  expect(await screen.findByText(/# not a heading/)).toBeInTheDocument();
  expect(screen.queryByRole("heading")).toBeNull();
});

it("explainsABinaryAndAnOversizeFile", async () => {
  serve({ path: "a.png", kind: "binary", size: 2048, content: "" });
  renderWithProviders(<FileTab sessionId="s1" path="a.png" onClose={() => {}} />);
  expect(await screen.findByText(/binary file \(2 KB\)/)).toBeInTheDocument();
});

it("explainsAFileThatIsGone", async () => {
  serve(null, 404);
  renderWithProviders(<FileTab sessionId="s1" path="a.md" onClose={() => {}} />);
  expect(await screen.findByText(/worktree was removed/)).toBeInTheDocument();
});

it("goesBackToTheAgentTab", async () => {
  serve({ path: "a.md", kind: "text", size: 1, content: "x" });
  const onClose = vi.fn();
  renderWithProviders(<FileTab sessionId="s1" path="a.md" onClose={onClose} />);
  await userEvent.click(screen.getByRole("button", { name: "Back to Agent" }));
  expect(onClose).toHaveBeenCalled();
});
