import { screen, within } from "@testing-library/react";
import type { UserEvent } from "@testing-library/user-event";

// The Select stand-in for user.selectOptions: opens the combobox and clicks
// the option whose value, or else whose label, matches.
export async function selectOption(
  user: UserEvent,
  combobox: HTMLElement,
  valueOrLabel: string,
): Promise<void> {
  await user.click(combobox);
  const list = await screen.findByRole("listbox");
  const options = within(list).getAllByRole("option");
  const hit =
    options.find((option) => option.getAttribute("data-value") === valueOrLabel) ??
    options.find((option) => option.querySelector("span > span")?.textContent === valueOrLabel);
  if (!hit) {
    const known = options.map((option) => option.getAttribute("data-value")).join(", ");
    throw new Error(`No option "${valueOrLabel}" in the list (values: ${known})`);
  }
  await user.click(hit);
}
