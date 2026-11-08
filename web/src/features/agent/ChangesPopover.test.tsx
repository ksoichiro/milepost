import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { expect, it, vi } from "vitest";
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
