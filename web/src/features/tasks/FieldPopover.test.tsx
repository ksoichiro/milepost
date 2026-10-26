import { render, renderHook, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { expect, test, vi } from "vitest";
import { useKeyGuard } from "../../components/dnd/reorder";
import { mockViewport } from "../../test/viewport";
import { milestones, statuses, taskTypes, tasks } from "../../test/handlers";
import { FieldPopover, type PopoverField } from "./FieldPopover";

const task = tasks[1]!;
const lookups = { statuses, types: taskTypes, milestones };

function renderPopover(field: PopoverField = "priority") {
  const onPick = vi.fn();
  const onOpenChange = vi.fn();
  render(
    <FieldPopover
      field={field}
      task={task}
      lookups={lookups}
      open
      onOpenChange={onOpenChange}
      onPick={onPick}
    >
      <button type="button">chip</button>
    </FieldPopover>,
  );
  return { onPick, onOpenChange };
}

test("priorityDigitPicks", async () => {
  const user = userEvent.setup();
  const { onPick, onOpenChange } = renderPopover();

  await user.keyboard("1");

  expect(onPick).toHaveBeenCalledExactlyOnceWith("P1");
  expect(onOpenChange).toHaveBeenCalledWith(false);
});

test("backspaceClearsPriority", async () => {
  const user = userEvent.setup();
  const { onPick } = renderPopover();

  await user.keyboard("{Backspace}");

  expect(onPick).toHaveBeenCalledExactlyOnceWith(null);
});

test("escapeCloses", async () => {
  const user = userEvent.setup();
  const { onPick, onOpenChange } = renderPopover();

  await user.keyboard("{Escape}");

  expect(onOpenChange).toHaveBeenCalledWith(false);
  expect(onPick).not.toHaveBeenCalled();
});

test("escapeDuringADragLeavesItOpen", async () => {
  const user = userEvent.setup();
  const { onPick, onOpenChange } = renderPopover();
  // The guard is installed after the popover's own listener, as when a drag
  // starts while the popover is already open; it must still win.
  renderHook(() => useKeyGuard(true));

  await user.keyboard("{Escape}");

  expect(onOpenChange).not.toHaveBeenCalled();
  expect(onPick).not.toHaveBeenCalled();
});

test("marksTheBodyWhileOpen", () => {
  renderPopover();
  expect(document.body).toHaveAttribute("data-popover-open");
});

test("statusLetterJumpsAndEnterPicks", async () => {
  const user = userEvent.setup();
  const { onPick } = renderPopover("status");

  // Starts on the current status (Todo); "d" jumps to Done.
  await user.keyboard("d{Enter}");

  expect(onPick).toHaveBeenCalledExactlyOnceWith("Done");
});

test("milestoneOffersNone", async () => {
  const user = userEvent.setup();
  const { onPick } = renderPopover("milestone");

  await user.click(screen.getByRole("option", { name: "None" }));

  expect(onPick).toHaveBeenCalledExactlyOnceWith(null);
});

test("phoneRendersABottomSheetDialog", async () => {
  mockViewport(390);
  const user = userEvent.setup();
  const { onPick, onOpenChange } = renderPopover("status");

  expect(screen.getByRole("dialog", { name: "Status" })).toHaveAttribute("data-sheet");
  // Same contract as the popover: options in a listbox, a pick closes it.
  await user.click(screen.getByRole("option", { name: "Todo" }));
  expect(onPick).toHaveBeenCalledExactlyOnceWith("Todo");
  expect(onOpenChange).toHaveBeenCalledWith(false);
});

test("phoneSheetKeepsKeyboardPicks", async () => {
  mockViewport(390);
  const user = userEvent.setup();
  const { onPick } = renderPopover();

  await user.keyboard("2");

  expect(onPick).toHaveBeenCalledExactlyOnceWith("P2");
});

test("desktopRendersNoDialog", () => {
  mockViewport(1280);
  renderPopover();

  expect(document.querySelector("[data-sheet]")).toBeNull();
  expect(screen.getByRole("listbox", { name: "Priority" })).toBeInTheDocument();
});

test("phoneSheetReturnsFocusToTheChipWhenThereIsNoRow", async () => {
  mockViewport(390);
  const user = userEvent.setup();
  function Harness() {
    const [open, setOpen] = useState(false);
    return (
      <FieldPopover
        field="status"
        task={task}
        lookups={lookups}
        open={open}
        onOpenChange={setOpen}
        onPick={() => {}}
      >
        <button type="button" onClick={() => setOpen(true)}>
          chip
        </button>
      </FieldPopover>
    );
  }
  render(<Harness />);

  await user.click(screen.getByRole("button", { name: "chip" }));
  await user.click(await screen.findByRole("option", { name: "Todo" }));

  await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
  expect(screen.getByRole("button", { name: "chip" })).toHaveFocus();
});
