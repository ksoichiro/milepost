import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { expect, test, vi } from "vitest";
import { ApiError } from "../../api/client";
import { queryTouchesFinished } from "../../api/queries";
import { TaskListToolbar } from "./TaskListToolbar";

function renderToolbar(props: { q?: string; done?: boolean; error?: unknown } = {}) {
  const onChange = vi.fn();
  const q = props.q ?? "";
  const view = render(
    <TaskListToolbar
      q={q}
      group="priority"
      done={props.done ?? false}
      doneDisabled={queryTouchesFinished(q)}
      error={props.error ?? null}
      onChange={onChange}
    />,
  );
  return { onChange, ...view };
}

test("doneToggleDisabledWhenQueryTouchesFinished", async () => {
  const user = userEvent.setup();
  const { onChange, rerender } = renderToolbar({ q: "category:done" });

  const toggle = screen.getByRole("checkbox", { name: "Show finished" });
  expect(toggle).toBeDisabled();
  expect(toggle.closest("label")).toHaveAttribute("title", expect.stringContaining("filter"));
  await user.click(toggle);
  expect(onChange).not.toHaveBeenCalled();

  rerender(
    <TaskListToolbar
      q="label:ore"
      group="priority"
      done={false}
      doneDisabled={queryTouchesFinished("label:ore")}
      error={null}
      onChange={onChange}
    />,
  );
  expect(toggle).toBeEnabled();
  await user.click(toggle);
  expect(onChange).toHaveBeenLastCalledWith({ done: true });
});

test("showsFilterErrorFromApi", () => {
  const { rerender } = renderToolbar({
    q: "nosuch:field",
    error: new ApiError(400, "unknown filter field nosuch"),
  });
  expect(screen.getByRole("alert")).toHaveTextContent("unknown filter field nosuch");

  rerender(
    <TaskListToolbar
      q="priority:P9"
      group="priority"
      done={false}
      doneDisabled={false}
      error={new ApiError(422, "invalid priority P9")}
      onChange={() => {}}
    />,
  );
  expect(screen.getByRole("alert")).toHaveTextContent("invalid priority P9");

  // Anything else is not about the filter, so it is not shown as a filter error.
  rerender(
    <TaskListToolbar
      q=""
      group="priority"
      done={false}
      doneDisabled={false}
      error={new ApiError(500, "database is locked")}
      onChange={() => {}}
    />,
  );
  expect(screen.queryByRole("alert")).not.toBeInTheDocument();
});

test("filterDebouncesIntoQAndEnterAppliesImmediately", async () => {
  const user = userEvent.setup();
  const { onChange } = renderToolbar();

  const filter = screen.getByRole("searchbox", { name: "Filter" });
  expect(filter).toHaveAttribute("data-shortcut", "filter");
  await user.type(filter, "open:true");
  expect(onChange).not.toHaveBeenCalled();
  await waitFor(() => expect(onChange).toHaveBeenCalledWith({ q: "open:true" }));
  expect(onChange).toHaveBeenCalledTimes(1);

  onChange.mockClear();
  await user.type(filter, " P1{Enter}");
  expect(onChange).toHaveBeenCalledWith({ q: "open:true P1" });
});

test("groupControlReportsTheChosenMode", async () => {
  const user = userEvent.setup();
  const { onChange } = renderToolbar();

  expect(screen.getByRole("button", { name: "Priority" })).toHaveAttribute("aria-pressed", "true");
  expect(screen.getByRole("button", { name: "Status" })).toHaveAttribute("aria-pressed", "false");
  await user.click(screen.getByRole("button", { name: "Milestone" }));
  expect(onChange).toHaveBeenLastCalledWith({ group: "milestone" });
});
