import { screen, within } from "@testing-library/react";
import type { UserEvent } from "@testing-library/user-event";

// The TimePicker stand-in for typing into <input type="time">: opens the
// picker, then clicks the hour and the minute ("" clicks Clear).
export async function pickTime(user: UserEvent, trigger: HTMLElement, time: string): Promise<void> {
  await user.click(trigger);
  const dialog = await screen.findByRole("dialog");
  if (time === "") {
    await user.click(within(dialog).getByRole("button", { name: "Clear" }));
    return;
  }
  const [hour, minute] = time.split(":");
  await user.click(
    within(within(dialog).getByRole("listbox", { name: "Hour" })).getByRole("option", {
      name: hour,
    }),
  );
  await user.click(
    within(within(dialog).getByRole("listbox", { name: "Minute" })).getByRole("option", {
      name: `:${minute}`,
    }),
  );
}
