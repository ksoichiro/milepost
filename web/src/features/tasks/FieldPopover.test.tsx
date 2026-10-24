import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { expect, test, vi } from "vitest";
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
