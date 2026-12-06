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

const lookups = {
  labels: ["ore", "needs review"],
  statuses: ["Todo"],
  types: ["Feature"],
  milestones: ["v1"],
};

function renderWithLookups(onChange = vi.fn()) {
  render(
    <TaskListToolbar
      q=""
      group="priority"
      done={false}
      doneDisabled={false}
      error={null}
      lookups={lookups}
      onChange={onChange}
    />,
  );
  return { onChange, filter: screen.getByRole("searchbox", { name: "Filter" }) };
}

test("typingAKeyPrefixOffersTheKeyAndPickingItFillsTheKey", async () => {
  const user = userEvent.setup();
  const { filter } = renderWithLookups();

  await user.type(filter, "la");
  await user.click(screen.getByRole("option", { name: "label:" }));
  expect(filter).toHaveValue("label:");
  expect(filter).toHaveFocus();
  // The values of the key follow at once.
  expect(screen.getAllByRole("option").map((o) => o.textContent)).toEqual(["ore", "needs review"]);
});

test("valueCandidatesAreChosenWithTheKeyboardAndQuotedWhenNeeded", async () => {
  const user = userEvent.setup();
  const { filter, onChange } = renderWithLookups();

  await user.type(filter, "label:");
  await user.keyboard("{ArrowDown}{ArrowDown}");
  expect(filter).toHaveAttribute(
    "aria-activedescendant",
    screen.getByRole("option", { name: "needs review" }).id,
  );
  await user.keyboard("{Enter}");
  expect(filter).toHaveValue('label:"needs review" ');
  expect(screen.queryByRole("listbox")).not.toBeInTheDocument();
  await waitFor(() => expect(onChange).toHaveBeenCalledWith({ q: 'label:"needs review" ' }));
});

test("tabPicksTheFirstCandidate", async () => {
  const user = userEvent.setup();
  const { filter } = renderWithLookups();

  await user.type(filter, "status:t");
  await user.tab();
  expect(filter).toHaveValue("status:Todo ");
  expect(filter).toHaveFocus();
});

test("escapeClosesTheListFirstAndIsNotPassedOn", async () => {
  const user = userEvent.setup();
  const { filter } = renderWithLookups();
  const outer = vi.fn();
  document.addEventListener("keydown", outer);

  await user.type(filter, "label:");
  expect(screen.getByRole("listbox")).toBeInTheDocument();
  await user.keyboard("{Escape}");
  expect(screen.queryByRole("listbox")).not.toBeInTheDocument();
  const escapes = () => outer.mock.calls.filter(([event]) => event.key === "Escape");
  expect(escapes()).toHaveLength(0);

  // Typing on opens it again.
  await user.type(filter, "o");
  expect(screen.getByRole("listbox")).toBeInTheDocument();
  await user.keyboard("{Escape}{Escape}");
  // The second Escape finds the list closed and goes on as before.
  expect(escapes()).toHaveLength(1);
  document.removeEventListener("keydown", outer);
});

test("enterWithoutAChosenCandidateStillAppliesTheFilter", async () => {
  const user = userEvent.setup();
  const { filter, onChange } = renderWithLookups();

  await user.type(filter, "label:{Enter}");
  expect(onChange).toHaveBeenCalledWith({ q: "label:" });
});

test("showsTaskCountAndHiddenFinished", async () => {
  const user = userEvent.setup();
  const onChange = vi.fn();
  const base = { group: "priority" as const, error: null, onChange };
  const { rerender } = render(
    <TaskListToolbar
      {...base}
      q=""
      done={false}
      doneDisabled={false}
      count={12}
      hiddenFinished={40}
    />,
  );
  expect(screen.getByTestId("task-count")).toHaveTextContent("12 tasks · 40 finished hidden");
  await user.click(screen.getByRole("button", { name: "40 finished hidden" }));
  expect(onChange).toHaveBeenLastCalledWith({ done: true });

  rerender(
    <TaskListToolbar
      {...base}
      q=""
      done={true}
      doneDisabled={false}
      count={1}
      hiddenFinished={0}
    />,
  );
  expect(screen.getByTestId("task-count")).toHaveTextContent(/^1 task$/);

  rerender(
    <TaskListToolbar
      {...base}
      q="category:done"
      done={false}
      doneDisabled={true}
      count={3}
      hiddenFinished={5}
    />,
  );
  expect(screen.getByTestId("task-count")).toHaveTextContent(/^3 tasks$/);

  rerender(<TaskListToolbar {...base} q="" done={false} doneDisabled={false} count={2} aiPicked />);
  expect(screen.getByTestId("task-count")).toHaveTextContent(/^2 AI picks$/);

  rerender(<TaskListToolbar {...base} q="" done={false} doneDisabled={false} />);
  expect(screen.queryByTestId("task-count")).toBeNull();
});
