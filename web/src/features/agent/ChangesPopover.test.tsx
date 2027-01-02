import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { expect, it, vi } from "vitest";
import { renderWithProviders } from "../../test/render";
import { ChangesPopover } from "./ChangesPopover";
import { OpenFileProvider } from "./openFile";

const changes = [
  { path: "a.go", status: "M" },
  { path: "old.go", status: "D" },
];

it("opensAChangedFileAndLeavesADeletedOneAsText", async () => {
  const open = vi.fn();
  render(
    <OpenFileProvider value={{ open, worktree: "/w" }}>
      <ChangesPopover changes={changes} />
    </OpenFileProvider>,
  );
  await userEvent.click(screen.getByRole("button", { name: "Changes (2)" }));
  await userEvent.click(await screen.findByRole("button", { name: "a.go" }));
  expect(open).toHaveBeenCalledWith("a.go");
  expect(screen.getByText("old.go (deleted)")).toBeInTheDocument();
  expect(screen.queryByRole("button", { name: /old.go/ })).toBeNull();
});

it("listsPathsAsTextWithoutAViewer", async () => {
  render(<ChangesPopover changes={changes} />);
  await userEvent.click(screen.getByRole("button", { name: "Changes (2)" }));
  expect(await screen.findByText("a.go")).toBeInTheDocument();
  expect(screen.queryByRole("button", { name: "a.go" })).toBeNull();
});

it("linksToTheScreenWithEveryChange", async () => {
  renderWithProviders(
    <OpenFileProvider
      value={{
        open: () => {},
        worktree: "/w",
        changes: { prefix: "ABC", taskId: "ABC-1", sessionId: "s1" },
      }}
    >
      <ChangesPopover changes={changes} />
    </OpenFileProvider>,
    { route: "/" },
  );
  await userEvent.click(await screen.findByRole("button", { name: "Changes (2)" }));
  expect(await screen.findByRole("link", { name: "View all changes" })).toHaveAttribute(
    "href",
    "/p/ABC/files/s1?task=ABC-1",
  );
  // A deleted file has a diff to show there.
  expect(screen.getByRole("link", { name: "old.go" })).toHaveAttribute(
    "href",
    "/p/ABC/files/s1?task=ABC-1&file=old.go",
  );
});

it("offersAllFilesEvenWithoutChanges", async () => {
  renderWithProviders(
    <OpenFileProvider
      value={{
        open: () => {},
        worktree: "/w",
        changes: { prefix: "ABC", taskId: "ABC-1", sessionId: "s1" },
      }}
    >
      <ChangesPopover changes={[]} />
    </OpenFileProvider>,
    { route: "/" },
  );
  await userEvent.click(await screen.findByRole("button", { name: "Changes (0)" }));
  expect(await screen.findByText("No changes yet.")).toBeInTheDocument();
  expect(screen.getByRole("link", { name: "Browse all files" })).toHaveAttribute(
    "href",
    "/p/ABC/files/s1?task=ABC-1&list=all",
  );
});
