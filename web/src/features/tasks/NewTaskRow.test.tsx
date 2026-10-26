import { fireEvent, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { expect, test, vi } from "vitest";
import type { Group } from "./grouping";
import { NewTaskRow } from "./NewTaskRow";

const group: Group = { key: "P1", label: "P1", field: { priority: "P1" }, tasks: [] };

function setup() {
  const onSubmit = vi.fn(() => Promise.resolve());
  const onCancel = vi.fn();
  render(<NewTaskRow group={group} onSubmit={onSubmit} onCancel={onCancel} />);
  return { onSubmit, onCancel, input: screen.getByRole("textbox") };
}

test("enterSubmitsTrimmedTitle", async () => {
  const user = userEvent.setup();
  const { onSubmit, onCancel, input } = setup();
  expect(input).toHaveFocus();

  await user.type(input, "  Ship it  {Enter}");

  expect(onSubmit).toHaveBeenCalledExactlyOnceWith("Ship it");
  expect(onCancel).not.toHaveBeenCalled();
});

test("escapeCancels", async () => {
  const user = userEvent.setup();
  const { onSubmit, onCancel, input } = setup();

  await user.type(input, "draft{Escape}");

  expect(onCancel).toHaveBeenCalledOnce();
  expect(onSubmit).not.toHaveBeenCalled();
});

test("enterThatConfirmsAnImeConversionDoesNotSubmit", async () => {
  const user = userEvent.setup();
  const { onSubmit, onCancel, input } = setup();

  await user.type(input, "日本語");
  fireEvent.keyDown(input, { key: "Enter", isComposing: true });
  fireEvent.keyDown(input, { key: "Escape", isComposing: true });

  expect(onSubmit).not.toHaveBeenCalled();
  expect(onCancel).not.toHaveBeenCalled();

  await user.keyboard("{Enter}");
  expect(onSubmit).toHaveBeenCalledExactlyOnceWith("日本語");
});

test("emptyEnterDoesNothing", async () => {
  const user = userEvent.setup();
  const { onSubmit, onCancel, input } = setup();

  await user.type(input, "   {Enter}");

  expect(onSubmit).not.toHaveBeenCalled();
  expect(onCancel).not.toHaveBeenCalled();
});

test("blurWithEmptyTitleCancelsButBlurWithTextKeepsTheRow", async () => {
  const user = userEvent.setup();
  const { onCancel, input } = setup();
  await user.type(input, "keep me");
  await user.tab();
  expect(onCancel).not.toHaveBeenCalled();

  await user.clear(input);
  input.focus();
  await user.tab();
  expect(onCancel).toHaveBeenCalledOnce();
});
