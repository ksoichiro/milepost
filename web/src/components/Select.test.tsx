import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { expect, test, vi } from "vitest";
import { mockViewport } from "../test/viewport";
import { Select, type SelectOption } from "./Select";

const options: SelectOption[] = [
  { value: "claude", label: "Claude Code", description: "Anthropic's agent" },
  { value: "codex", label: "Codex" },
  { value: "gone", label: "Retired", disabled: true },
];

function Harness({ onChange }: { onChange?(value: string): void }) {
  const [value, setValue] = useState("claude");
  return (
    <label>
      Backend
      <Select
        value={value}
        options={options}
        onChange={(next) => {
          setValue(next);
          onChange?.(next);
        }}
      />
    </label>
  );
}

test("theTriggerShowsTheChosenLabelAndIsNamedByItsLabel", () => {
  render(<Harness />);

  const trigger = screen.getByRole("combobox", { name: "Backend" });
  expect(trigger).toHaveTextContent("Claude Code");
  expect(trigger).toHaveAttribute("aria-expanded", "false");
});

test("clickingAnOptionPicksItAndClosesTheList", async () => {
  const user = userEvent.setup();
  const onChange = vi.fn();
  render(<Harness onChange={onChange} />);

  await user.click(screen.getByRole("combobox", { name: "Backend" }));
  await user.click(within(screen.getByRole("listbox")).getByText("Codex"));

  expect(onChange).toHaveBeenCalledWith("codex");
  expect(screen.queryByRole("listbox")).not.toBeInTheDocument();
  expect(screen.getByRole("combobox", { name: "Backend" })).toHaveTextContent("Codex");
});

test("theListShowsDescriptionsAndMarksTheCurrentValue", async () => {
  const user = userEvent.setup();
  render(<Harness />);

  await user.click(screen.getByRole("combobox", { name: "Backend" }));

  const list = screen.getByRole("listbox");
  expect(within(list).getByText("Anthropic's agent")).toBeInTheDocument();
  expect(within(list).getByRole("option", { name: /Claude Code/ })).toHaveAttribute(
    "aria-selected",
    "true",
  );
});

test("theKeyboardMovesPicksAndSkipsDisabledOptions", async () => {
  const user = userEvent.setup();
  const onChange = vi.fn();
  render(<Harness onChange={onChange} />);

  screen.getByRole("combobox", { name: "Backend" }).focus();
  await user.keyboard("{ArrowDown}");
  // The list has focus and starts on the current value.
  expect(screen.getByRole("listbox")).toHaveFocus();
  await user.keyboard("{ArrowDown}{ArrowDown}{Enter}");

  // The third option is disabled, so the cursor stays on Codex.
  expect(onChange).toHaveBeenCalledWith("codex");
});

test("aLetterJumpsToTheNextMatchAndEscapeClosesWithFocusBack", async () => {
  const user = userEvent.setup();
  const onChange = vi.fn();
  render(<Harness onChange={onChange} />);

  const trigger = screen.getByRole("combobox", { name: "Backend" });
  await user.click(trigger);
  // Starting on Claude Code, the next item that starts with "c" is Codex.
  await user.keyboard("c{Enter}");
  expect(onChange).toHaveBeenLastCalledWith("codex");

  await user.click(trigger);
  await user.keyboard("{Escape}");
  expect(screen.queryByRole("listbox")).not.toBeInTheDocument();
  expect(trigger).toHaveFocus();
});

test("aDisabledSelectDoesNotOpen", async () => {
  const user = userEvent.setup();
  render(
    <Select value="claude" options={options} onChange={() => {}} aria-label="Backend" disabled />,
  );

  await user.click(screen.getByRole("combobox", { name: "Backend" }));

  expect(screen.queryByRole("listbox")).not.toBeInTheDocument();
});

test("aPhoneGetsABottomSheetWithTheSameList", async () => {
  mockViewport(375);
  const user = userEvent.setup();
  const onChange = vi.fn();
  render(<Select value="claude" options={options} onChange={onChange} aria-label="Backend" />);

  await user.click(screen.getByRole("combobox", { name: "Backend" }));

  const sheet = screen.getByRole("dialog");
  expect(sheet).toHaveAttribute("data-sheet");
  expect(within(sheet).getByText("Backend")).toBeInTheDocument();
  await user.click(within(sheet).getByText("Codex"));
  expect(onChange).toHaveBeenCalledWith("codex");
  expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
});

test("theSheetIsTitledByTheWrappingLabel", async () => {
  mockViewport(375);
  const user = userEvent.setup();
  render(<Harness />);

  await user.click(screen.getByRole("combobox", { name: "Backend" }));

  expect(within(screen.getByRole("dialog")).getByRole("listbox")).toHaveAccessibleName("Backend");
});
