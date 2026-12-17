import { render, screen } from "@testing-library/react";
import { expect, test } from "vitest";
import { instanceTitle } from "../lib/base";
import { InstanceBadge } from "./InstanceBadge";

test("rendersNothingWithoutLabel", () => {
  render(<InstanceBadge label={null} />);
  expect(screen.queryByTestId("instance-badge")).toBeNull();
});

test("rendersLabel", () => {
  render(<InstanceBadge label="pv" />);
  expect(screen.getByTestId("instance-badge").textContent).toBe("pv");
});

test("titleIncludesLabel", () => {
  expect(instanceTitle(null)).toBe("milepost");
  expect(instanceTitle("pv")).toBe("pv · milepost");
});

test("titleStartsWithProject", () => {
  expect(instanceTitle(null, "Alpha")).toBe("Alpha · milepost");
  expect(instanceTitle("pv", "Alpha")).toBe("Alpha · pv · milepost");
});
