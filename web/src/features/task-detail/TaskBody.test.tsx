import { act, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import type { TaskDetail } from "../../api/types";
import { tasks } from "../../test/handlers";
import { TaskBody } from "./TaskBody";

beforeEach(() => {
  vi.useFakeTimers();
});

afterEach(() => {
  vi.useRealTimers();
});

function detail(body: string | null): TaskDetail {
  const base = tasks[0];
  if (!base) throw new Error("no fixture");
  return {
    ...base,
    body,
    parent: base,
    children: [],
    related: [],
    comments: [],
    activity: [],
    refinements: [],
  };
}

function textarea() {
  return screen.getByRole("textbox", { name: "Body" });
}

async function advance(ms: number) {
  await act(async () => {
    await vi.advanceTimersByTimeAsync(ms);
  });
}

test("typingShowsEditedThenSaved", async () => {
  const onSave = vi.fn().mockResolvedValue(undefined);
  render(<TaskBody task={detail("old")} onSave={onSave} />);
  expect(textarea()).toHaveValue("old");

  fireEvent.change(textarea(), { target: { value: "new text" } });
  expect(screen.getByText("Unsaved changes")).toBeInTheDocument();
  expect(onSave).not.toHaveBeenCalled();

  await advance(800);

  expect(onSave).toHaveBeenCalledWith("new text");
  expect(screen.getByText("Saved")).toBeInTheDocument();
});

test("backgroundRefreshDoesNotClobberDirtyText", async () => {
  const onSave = vi.fn().mockResolvedValue(undefined);
  const { rerender } = render(<TaskBody task={detail("old")} onSave={onSave} />);
  fireEvent.change(textarea(), { target: { value: "my edit" } });

  rerender(<TaskBody task={detail("agent wrote this")} onSave={onSave} />);

  expect(textarea()).toHaveValue("my edit");
});

test("backgroundRefreshUpdatesCleanTextWithoutSaving", async () => {
  const onSave = vi.fn().mockResolvedValue(undefined);
  const { rerender } = render(<TaskBody task={detail("old")} onSave={onSave} />);

  rerender(<TaskBody task={detail("agent wrote this")} onSave={onSave} />);
  await advance(2000);

  expect(textarea()).toHaveValue("agent wrote this");
  expect(onSave).not.toHaveBeenCalled();
});

test("failedSaveShowsRetryAndKeepsText", async () => {
  const onSave = vi.fn().mockRejectedValueOnce(new Error("boom")).mockResolvedValue(undefined);
  render(<TaskBody task={detail("old")} onSave={onSave} />);
  fireEvent.change(textarea(), { target: { value: "precious" } });

  await advance(800);

  expect(screen.getByText("Save failed")).toBeInTheDocument();
  expect(textarea()).toHaveValue("precious");

  fireEvent.click(screen.getByRole("button", { name: "Retry" }));
  await advance(0);

  expect(onSave).toHaveBeenCalledTimes(2);
  expect(onSave).toHaveBeenLastCalledWith("precious");
  expect(screen.getByText("Saved")).toBeInTheDocument();
});

test("previewRendersMarkdown", () => {
  render(<TaskBody task={detail("- one\n- **two**")} onSave={vi.fn()} />);

  fireEvent.click(screen.getByRole("button", { name: "Preview" }));

  expect(screen.queryByRole("textbox", { name: "Body" })).toBeNull();
  expect(screen.getAllByRole("listitem")).toHaveLength(2);
  expect(screen.getByText("two").tagName).toBe("STRONG");

  fireEvent.click(screen.getByRole("button", { name: "Edit" }));
  expect(textarea()).toHaveValue("- one\n- **two**");
});
