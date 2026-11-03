import { screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { expect, test } from "vitest";
import { renderWithProviders } from "../../test/render";
import { ProjectMenu } from "./ProjectMenu";

test("askItemLinksToTheChatListAfterLabelsAndBeforeSettings", async () => {
  renderWithProviders(<ProjectMenu currentPrefix="MOD" />, { route: "/p/MOD" });

  await userEvent.click(await screen.findByRole("button", { name: "Project menu" }));

  const ask = await screen.findByRole("menuitem", { name: "Ask" });
  expect(ask).toHaveAttribute("href", "/p/MOD/ask");
  const names = screen.getAllByRole("menuitem").map((item) => item.textContent);
  expect(names.indexOf("Ask")).toBe(names.indexOf("Labels") + 1);
  expect(names.indexOf("Labels")).toBe(names.indexOf("Milestones") + 1);
  expect(names.indexOf("Settings")).toBe(names.indexOf("Ask") + 1);
});
