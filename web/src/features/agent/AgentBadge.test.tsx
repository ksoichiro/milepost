import { render, screen } from "@testing-library/react";
import { expect, test } from "vitest";
import { AgentBadge } from "./AgentBadge";

test("rendersTheFourLabels", () => {
  const { rerender } = render(<AgentBadge state="working" />);
  expect(screen.getByText("Working")).toBeInTheDocument();
  rerender(<AgentBadge state="needs_you" />);
  expect(screen.getByText("Needs you")).toBeInTheDocument();
  rerender(<AgentBadge state="your_turn" />);
  expect(screen.getByText("Your turn")).toBeInTheDocument();
  rerender(<AgentBadge state="failed" />);
  expect(screen.getByText("Failed")).toBeInTheDocument();
});

test("rendersNothingForNullOrUnknown", () => {
  const { container, rerender } = render(<AgentBadge state={null} />);
  expect(container).toBeEmptyDOMElement();
  rerender(<AgentBadge state="mystery" />);
  expect(container).toBeEmptyDOMElement();
});

test.each([
  ["working", "Working"],
  ["needs_you", "Needs you"],
  ["your_turn", "Your turn"],
  ["failed", "Failed"],
])("icon mode labels %s without visible text", (state, label) => {
  render(<AgentBadge state={state} variant="icon" />);
  const badge = screen.getByLabelText(label);
  expect(badge).toHaveAttribute("title", `Agent: ${label}`);
  expect(badge).toHaveAttribute("data-state", state);
  expect(badge).toHaveTextContent("");
  expect(badge.querySelector("svg")).toBeInTheDocument();
});
