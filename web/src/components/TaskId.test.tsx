import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { TaskId } from "./TaskId";

describe("TaskId", () => {
  it("keeps the plain ID as its text so a selection copies it", () => {
    render(<TaskId id="MOD-23" />);
    expect(screen.getByTestId("task-id").textContent).toBe("MOD-23");
  });

  it("splits the prefix from the number at the last dash", () => {
    render(<TaskId id="MY-PROJ-7" />);
    const tag = screen.getByTestId("task-id");
    expect(tag.textContent).toBe("MY-PROJ-7");
    expect(tag.querySelector("[data-part=prefix]")?.textContent).toBe("MY-PROJ-");
    expect(tag.querySelector("[data-part=number]")?.textContent).toBe("7");
  });

  it("renders text without a dash as it is", () => {
    render(<TaskId id="inbox" />);
    expect(screen.getByTestId("task-id").textContent).toBe("inbox");
  });

  it("marks the large size used by the detail header", () => {
    render(<TaskId id="MOD-1" size="lg" />);
    expect(screen.getByTestId("task-id").dataset.size).toBe("lg");
  });
});
