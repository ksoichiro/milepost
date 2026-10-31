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
