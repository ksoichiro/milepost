import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { expect, test, vi } from "vitest";
import { mockViewport } from "../test/viewport";
import { DatePicker } from "./DatePicker";

function Harness({
  initial = "2026-11-22",
  clearable,
  onChange,
}: {
  initial?: string;
  clearable?: boolean;
  onChange?(value: string): void;
}) {
  const [value, setValue] = useState(initial);
  return (
    <DatePicker
      aria-label="Pick date"
      value={value}
      clearable={clearable}
      onChange={(next) => {
        setValue(next);
        onChange?.(next);
      }}
    />
  );
}

function localToday(): string {
  const now = new Date();
  const pad = (n: number) => String(n).padStart(2, "0");
  return `${now.getFullYear()}-${pad(now.getMonth() + 1)}-${pad(now.getDate())}`;
}

test("theTriggerShowsTheDateAndOpensOnTheMonthOfIt", async () => {
  const user = userEvent.setup();
  render(<Harness />);

  const trigger = screen.getByRole("button", { name: "Pick date" });
  expect(trigger).toHaveTextContent("2026-11-22");
  await user.click(trigger);

  const dialog = screen.getByRole("dialog", { name: "Pick date" });
  expect(within(dialog).getByText("November 2026")).toBeInTheDocument();
  const selected = within(dialog).getByRole("button", { name: "Sunday, November 22, 2026" });
  expect(selected).toHaveAttribute("aria-pressed", "true");
  expect(selected).toHaveFocus();
});

test("clickingADayPicksItAndCloses", async () => {
  const user = userEvent.setup();
  const onChange = vi.fn();
  render(<Harness onChange={onChange} />);

  await user.click(screen.getByRole("button", { name: "Pick date" }));
  await user.click(screen.getByRole("button", { name: "Friday, November 20, 2026" }));

  expect(onChange).toHaveBeenCalledWith("2026-11-20");
  expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  expect(screen.getByRole("button", { name: "Pick date" })).toHaveTextContent("2026-11-20");
});

test("theMonthButtonsPageThroughMonthsAndYears", async () => {
  const user = userEvent.setup();
  render(<Harness initial="2026-12-05" />);

  await user.click(screen.getByRole("button", { name: "Pick date" }));
  await user.click(screen.getByRole("button", { name: "Next month" }));
  expect(screen.getByText("January 2027")).toBeInTheDocument();
  await user.click(screen.getByRole("button", { name: "Previous month" }));
  await user.click(screen.getByRole("button", { name: "Previous month" }));
  expect(screen.getByText("November 2026")).toBeInTheDocument();
});

test("arrowKeysMoveAcrossDaysAndMonthsAndEnterPicks", async () => {
  const user = userEvent.setup();
  const onChange = vi.fn();
  render(<Harness initial="2026-11-30" onChange={onChange} />);

  await user.click(screen.getByRole("button", { name: "Pick date" }));
  await user.keyboard("{ArrowRight}");
  expect(screen.getByText("December 2026")).toBeInTheDocument();
  expect(screen.getByRole("button", { name: "Tuesday, December 1, 2026" })).toHaveFocus();
  await user.keyboard("{ArrowUp}");
  expect(screen.getByRole("button", { name: "Tuesday, November 24, 2026" })).toHaveFocus();
  await user.keyboard("{PageDown}");
  expect(screen.getByRole("button", { name: "Thursday, December 24, 2026" })).toHaveFocus();
  await user.keyboard("{Enter}");

  expect(onChange).toHaveBeenCalledWith("2026-12-24");
});

test("todayPicksTheLocalDateAndClearEmptiesAClearableField", async () => {
  const user = userEvent.setup();
  const onChange = vi.fn();
  render(<Harness clearable onChange={onChange} />);

  await user.click(screen.getByRole("button", { name: "Pick date" }));
  await user.click(screen.getByRole("button", { name: "Today" }));
  expect(onChange).toHaveBeenLastCalledWith(localToday());

  await user.click(screen.getByRole("button", { name: "Pick date" }));
  await user.click(screen.getByRole("button", { name: "Clear" }));
  expect(onChange).toHaveBeenLastCalledWith("");
  expect(screen.getByRole("button", { name: "Pick date" })).toHaveTextContent("No date");
});

test("aFieldThatIsNotClearableHasNoClearButton", async () => {
  const user = userEvent.setup();
  render(<Harness />);

  await user.click(screen.getByRole("button", { name: "Pick date" }));
  expect(screen.queryByRole("button", { name: "Clear" })).not.toBeInTheDocument();
});

test("anEmptyFieldOpensOnTheCurrentMonth", async () => {
  const user = userEvent.setup();
  render(<Harness initial="" />);

  await user.click(screen.getByRole("button", { name: "Pick date" }));
  const today = new Date();
  const month = today.toLocaleDateString("en-US", { month: "long", year: "numeric" });
  expect(screen.getByText(month)).toBeInTheDocument();
});

test("onAPhoneTheCalendarOpensAsABottomSheet", async () => {
  mockViewport(375);
  const user = userEvent.setup();
  render(<Harness />);

  await user.click(screen.getByRole("button", { name: "Pick date" }));
  const sheet = screen.getByRole("dialog", { name: "Pick date" });
  expect(sheet).toHaveAttribute("data-sheet");
});
