import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { expect, test } from "vitest";
import { renderWithProviders } from "../../test/render";
import { Rail } from "./Rail";

test("rendersProjectsWithOpenCounts", async () => {
  renderWithProviders(<Rail currentPrefix="MOD" />, { route: "/p/MOD" });

  const projects = await screen.findByRole("navigation", { name: "Projects" });
  const mod = await within(projects).findByRole("link", { name: /MOD/ });
  const fuda = within(projects).getByRole("link", { name: /FUDA/ });
  expect(within(mod).getByTestId("open-count")).toHaveTextContent("3");
  expect(within(fuda).getByTestId("open-count")).toHaveTextContent("0");
  expect(mod).toHaveAttribute("href", "/p/MOD");
});

test("marksCurrentProject", async () => {
  renderWithProviders(<Rail currentPrefix="MOD" />, { route: "/p/MOD/milestones" });

  const projects = await screen.findByRole("navigation", { name: "Projects" });
  const mod = await within(projects).findByRole("link", { name: /MOD/ });
  expect(mod).toHaveAttribute("aria-current", "page");
  expect(within(projects).getByRole("link", { name: /FUDA/ })).not.toHaveAttribute("aria-current");

  const sections = screen.getByRole("navigation", { name: "Project sections" });
  expect(within(sections).getByRole("link", { name: /Milestones/ })).toHaveAttribute(
    "href",
    "/p/MOD/milestones",
  );
});

test("placesLabelsAfterMilestonesAndRefineBeforeSettings", async () => {
  renderWithProviders(<Rail currentPrefix="MOD" />, { route: "/p/MOD" });

  const sections = await screen.findByRole("navigation", { name: "Project sections" });
  const labels = within(sections)
    .getAllByRole("link")
    .map((link) => link.textContent);
  expect(labels).toEqual(["Tasks", "Milestones", "Labels", "Ask", "Refine", "Settings"]);
  expect(within(sections).getByRole("link", { name: "Ask" })).toHaveAttribute("href", "/p/MOD/ask");
});

test("marksRefineCurrentOnItsPage", async () => {
  renderWithProviders(<Rail currentPrefix="MOD" />, { route: "/p/MOD/refine" });

  const sections = await screen.findByRole("navigation", { name: "Project sections" });
  const refine = within(sections).getByRole("link", { name: "Refine" });
  expect(refine).toHaveAttribute("href", "/p/MOD/refine");
  expect(refine).toHaveAttribute("aria-current", "page");
  expect(within(sections).getByRole("link", { name: "Tasks" })).not.toHaveAttribute("aria-current");
});

test.each(["/p/MOD/ask", "/p/MOD/ask/s1"])("marksAskCurrentOn %s", async (route) => {
  renderWithProviders(<Rail currentPrefix="MOD" />, { route });

  const sections = await screen.findByRole("navigation", { name: "Project sections" });
  expect(within(sections).getByRole("link", { name: "Ask" })).toHaveAttribute(
    "aria-current",
    "page",
  );
  expect(within(sections).getByRole("link", { name: "Tasks" })).not.toHaveAttribute("aria-current");
});

test("showsServerVersionAtTheBottom", async () => {
  renderWithProviders(<Rail version="5d3ae9e" />, { route: "/" });

  expect(await screen.findByTestId("server-version")).toHaveTextContent("5d3ae9e");
});

test("showsTheServerVersionFromTheCompactRailIcon", async () => {
  const user = userEvent.setup();
  renderWithProviders(<Rail version="5d3ae9e" />, { route: "/" });

  await screen.findByRole("navigation", { name: "Projects" });
  await user.hover(screen.getByRole("button", { name: "Show server version" }));
  expect(await screen.findByText("Server version 5d3ae9e")).toBeInTheDocument();
});

test("omitsVersionWhenUnknown", async () => {
  renderWithProviders(<Rail version={null} />, { route: "/" });

  await screen.findByRole("navigation", { name: "Projects" });
  expect(screen.queryByTestId("server-version")).toBeNull();
});
