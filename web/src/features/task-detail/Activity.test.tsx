import { render, screen, within } from "@testing-library/react";
import { expect, test } from "vitest";
import { activity, comments } from "../../test/handlers";
import { Activity } from "./Activity";

test("interleavesCommentsAndChangesByTime", () => {
  // Handed over in the wrong order on purpose: the component sorts.
  render(<Activity comments={[...comments]} activity={[...activity].reverse()} />);

  const items = within(screen.getByRole("list", { name: "Activity" })).getAllByRole("listitem");

  expect(items).toHaveLength(3);
  expect(items[0]).toHaveTextContent("owner changed status from Todo to In Progress");
  expect(items[1]).toHaveTextContent("claude-code");
  expect(items[1]).toHaveTextContent("Started on the ore config.");
  expect(within(items[1] as HTMLElement).getByText("ore").tagName).toBe("STRONG");
  expect(items[2]).toHaveTextContent("owner changed milestone from none to 0.2.0");
});

test("showsAbsoluteTimeInTitle", () => {
  render(<Activity comments={[...comments]} activity={[]} />);

  const time = screen.getByRole("time");
  expect(time).toHaveAttribute("title", "2026-10-24T10:00:00.000000000Z");
});

test("emptyStateWhenNothingHappened", () => {
  render(<Activity comments={[]} activity={[]} />);
  expect(screen.getByText("No activity yet.")).toBeInTheDocument();
});
