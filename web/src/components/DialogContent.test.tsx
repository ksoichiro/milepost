import * as Dialog from "@radix-ui/react-dialog";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { expect, test } from "vitest";
import { DialogContent } from "./DialogContent";

function Sample({ autoFocus = false }: { autoFocus?: boolean }) {
  const [open, setOpen] = useState<"first" | "second" | null>(null);
  const [openerShown, setOpenerShown] = useState(true);
  return (
    <>
      {openerShown && <button onClick={() => setOpen("first")}>Open</button>}
      <input aria-label="Elsewhere" />
      <Dialog.Root open={open === "first"} onOpenChange={() => setOpen(null)}>
        <Dialog.Portal>
          <DialogContent aria-describedby={undefined}>
            <Dialog.Title>First</Dialog.Title>
            <input aria-label="Name" autoFocus={autoFocus} />
            <button onClick={() => setOpen("second")}>Next</button>
            <button onClick={() => setOpen(null)}>Move on</button>
            <button onClick={() => setOpenerShown(false)}>Remove opener</button>
          </DialogContent>
        </Dialog.Portal>
      </Dialog.Root>
      {open === "second" && (
        <Dialog.Root open onOpenChange={() => setOpen(null)}>
          <Dialog.Portal>
            <DialogContent aria-describedby={undefined}>
              <Dialog.Title>Second</Dialog.Title>
              <input aria-label="Other" />
            </DialogContent>
          </Dialog.Portal>
        </Dialog.Root>
      )}
    </>
  );
}

// The close handler of Radix runs in a timeout, so "nothing took the focus"
// needs that timeout to have passed.
const closed = () => new Promise((resolve) => setTimeout(resolve, 20));

test.each([false, true])("focusReturnsToTheOpener (autoFocus %s)", async (autoFocus) => {
  const user = userEvent.setup();
  render(<Sample autoFocus={autoFocus} />);
  await user.click(screen.getByText("Open"));
  await waitFor(() => expect(screen.getByLabelText("Name")).toHaveFocus());
  await user.keyboard("{Escape}");
  await waitFor(() => expect(screen.getByText("Open")).toHaveFocus());
});

test("focusReturnsToTheFirstOpenerWhenOneDialogReplacesAnother", async () => {
  const user = userEvent.setup();
  render(<Sample />);
  await user.click(screen.getByText("Open"));
  await user.click(screen.getByText("Next"));
  await waitFor(() => expect(screen.getByLabelText("Other")).toHaveFocus());
  await closed();
  expect(screen.getByLabelText("Other")).toHaveFocus();
  await user.keyboard("{Escape}");
  await waitFor(() => expect(screen.getByText("Open")).toHaveFocus());
});

test("focusMovedOnPurposeIsLeftAlone", async () => {
  const user = userEvent.setup();
  render(<Sample />);
  await user.click(screen.getByText("Open"));
  await user.click(screen.getByText("Move on"));
  screen.getByLabelText("Elsewhere").focus();
  await closed();
  expect(screen.getByLabelText("Elsewhere")).toHaveFocus();
});

test("anOpenerThatIsGoneIsSkipped", async () => {
  const user = userEvent.setup();
  render(<Sample />);
  await user.click(screen.getByText("Open"));
  await user.click(screen.getByText("Remove opener"));
  await user.keyboard("{Escape}");
  await closed();
  expect(document.body).toHaveFocus();
});
