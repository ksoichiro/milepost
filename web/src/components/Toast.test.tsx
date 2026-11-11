import { act, render, screen, within } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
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

test("infoToastWithActionOutlastsThePlainDuration", () => {
  vi.useFakeTimers();
  try {
    render(<ToastHost />);
    act(() => {
      raised.push(toast.info("plain"));
      raised.push(toast.info("with action", { action: { label: "Undo", onClick: () => {} } }));
    });

    act(() => {
      vi.advanceTimersByTime(3500);
    });
    expect(screen.queryByText("plain")).toBeNull();
    expect(screen.getByText("with action")).toBeInTheDocument();

    act(() => {
      vi.advanceTimersByTime(7000);
    });
    expect(screen.queryByText("with action")).toBeNull();
  } finally {
    vi.useRealTimers();
  }
});

test("stickyInfoToastStaysUntilDismissed", () => {
  vi.useFakeTimers();
  try {
    render(<ToastHost />);
    act(() => {
      raised.push(
        toast.info("sticky", {
          action: { label: "Open", onClick: () => {} },
          sticky: true,
        }),
      );
    });

    act(() => {
      vi.advanceTimersByTime(60000);
    });
    expect(screen.getByText("sticky")).toBeInTheDocument();

    act(() => {
      screen.getByRole("button", { name: "Dismiss" }).click();
    });
    expect(screen.queryByText("sticky")).toBeNull();
  } finally {
    vi.useRealTimers();
  }
});

test("warningAndErrorToastsTakeAnAction", () => {
  render(<ToastHost />);
  const calls: string[] = [];

  act(() => {
    raised.push(
      toast.warning("MOD-1 kept", { action: { label: "Open", onClick: () => calls.push("warn") } }),
    );
  });
  act(() => {
    screen.getByRole("button", { name: "Open" }).click();
  });
  act(() => {
    raised.push(
      toast.error("MOD-1 failed", { action: { label: "Open", onClick: () => calls.push("err") } }),
    );
  });
  act(() => {
    screen.getByRole("button", { name: "Open" }).click();
  });

  expect(calls).toEqual(["warn", "err"]);
});
