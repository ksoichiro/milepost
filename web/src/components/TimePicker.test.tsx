import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { expect, test, vi } from "vitest";
import { TimePicker } from "./TimePicker";

function Harness({
  initial = "22:30",
  clearable,
  onChange,
}: {
  initial?: string;
  clearable?: boolean;
  onChange?(value: string): void;
}) {
  const [value, setValue] = useState(initial);
  return (
    <label>
      Start
      <TimePicker
        value={value}
        clearable={clearable}
        onChange={(next) => {
          setValue(next);
          onChange?.(next);
        }}
      />
    </label>
  );
}

test("theTriggerShowsTheTimeAndIsNamedByItsLabel", async () => {
  const user = userEvent.setup();
  render(<Harness />);

  const trigger = screen.getByRole("button", { name: "Start" });
  expect(trigger).toHaveTextContent("22:30");
  await user.click(trigger);

  const dialog = screen.getByRole("dialog", { name: "Start" });
  const hours = within(dialog).getByRole("listbox", { name: "Hour" });
  expect(within(hours).getByRole("option", { name: "22" })).toHaveAttribute(
    "aria-selected",
    "true",
  );
  expect(within(hours).getByRole("option", { name: "22" })).toHaveFocus();
});

test("pickingAnHourKeepsItOpenAndPickingAMinuteCloses", async () => {
  const user = userEvent.setup();
  const onChange = vi.fn();
  render(<Harness onChange={onChange} />);

  await user.click(screen.getByRole("button", { name: "Start" }));
  await user.click(screen.getByRole("option", { name: "07" }));
  expect(onChange).toHaveBeenLastCalledWith("07:30");
  expect(screen.getByRole("dialog")).toBeInTheDocument();

  await user.click(screen.getByRole("option", { name: ":05" }));
  expect(onChange).toHaveBeenLastCalledWith("07:05");
  expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  expect(screen.getByRole("button", { name: "Start" })).toHaveTextContent("07:05");
});

test("arrowKeysMoveWithinAndAcrossTheColumns", async () => {
  const user = userEvent.setup();
  const onChange = vi.fn();
  render(<Harness onChange={onChange} />);

  await user.click(screen.getByRole("button", { name: "Start" }));
  await user.keyboard("{ArrowDown}");
  expect(screen.getByRole("option", { name: "23" })).toHaveFocus();
  await user.keyboard("{Enter}");
  expect(onChange).toHaveBeenLastCalledWith("23:30");

  await user.keyboard("{ArrowRight}");
  expect(screen.getByRole("option", { name: ":30" })).toHaveFocus();
  await user.keyboard("{ArrowUp}{Enter}");
  expect(onChange).toHaveBeenLastCalledWith("23:29");
});

test("anEmptyFieldStartsAtMidnightAndClearEmptiesIt", async () => {
  const user = userEvent.setup();
  const onChange = vi.fn();
  render(<Harness initial="" clearable onChange={onChange} />);

  expect(screen.getByRole("button", { name: "Start" })).toHaveTextContent("--:--");
  await user.click(screen.getByRole("button", { name: "Start" }));
  await user.click(screen.getByRole("option", { name: "06" }));
  expect(onChange).toHaveBeenLastCalledWith("06:00");

  await user.click(screen.getByRole("button", { name: "Clear" }));
  expect(onChange).toHaveBeenLastCalledWith("");
  expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
});

test("doneClosesWithoutAChange", async () => {
  const user = userEvent.setup();
  const onChange = vi.fn();
  render(<Harness onChange={onChange} />);

  await user.click(screen.getByRole("button", { name: "Start" }));
  expect(screen.queryByRole("button", { name: "Clear" })).not.toBeInTheDocument();
  await user.click(screen.getByRole("button", { name: "Done" }));
  expect(onChange).not.toHaveBeenCalled();
  expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
});
