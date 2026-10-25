import { act, render, screen, within } from "@testing-library/react";
import { afterEach, expect, test } from "vitest";
import { toast, ToastHost } from "./Toast";

const raised: number[] = [];

afterEach(() => {
  act(() => {
    for (const id of raised.splice(0)) toast.dismiss(id);
  });
});

test("duplicateErrorMessagesCollapseToOne", () => {
  render(<ToastHost />);

  act(() => {
    raised.push(toast.error("database is locked"));
    raised.push(toast.error("database is locked"));
    raised.push(toast.error("You are offline"));
  });

  const list = screen.getByRole("list", { name: "Notifications" });
  const alerts = within(list).getAllByRole("alert");
  expect(alerts.map((alert) => alert.textContent)).toEqual([
    expect.stringContaining("database is locked"),
    expect.stringContaining("You are offline"),
  ]);
});

test("theNewerDuplicateKeepsItsOwnRetry", () => {
  render(<ToastHost />);
  const calls: string[] = [];

  act(() => {
    raised.push(toast.error("database is locked", { retry: () => calls.push("old") }));
    raised.push(toast.error("database is locked", { retry: () => calls.push("new") }));
  });
  act(() => {
    screen.getByRole("button", { name: "Retry" }).click();
  });

  expect(calls).toEqual(["new"]);
});

test("infoToastAction", () => {
  render(<ToastHost />);
  const calls: string[] = [];

  act(() => {
    raised.push(
      toast.info("MOD-1 refined", { action: { label: "Open", onClick: () => calls.push("open") } }),
    );
  });
  act(() => {
    screen.getByRole("button", { name: "Open" }).click();
  });

  expect(calls).toEqual(["open"]);
  expect(screen.queryByText("MOD-1 refined")).not.toBeInTheDocument();
});
