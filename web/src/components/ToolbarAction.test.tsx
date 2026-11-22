import { fireEvent, render, screen, act } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { ToolbarAction } from "./ToolbarAction";

describe("ToolbarAction", () => {
  it("shows the explanation on focus", async () => {
    render(
      <ToolbarAction label="Explain">
        <button>Action</button>
      </ToolbarAction>,
    );
    fireEvent.focus(screen.getByRole("button"));
    expect(await screen.findByRole("tooltip")).toHaveTextContent("Explain");
  });

  it("shows a disabled reason on hover", async () => {
    render(
      <ToolbarAction label="Unavailable">
        <button disabled>Action</button>
      </ToolbarAction>,
    );
    fireEvent.pointerMove(screen.getByTestId("toolbar-action"), { pointerType: "mouse" });
    expect(await screen.findByRole("tooltip")).toHaveTextContent("Unavailable");
  });

  it("suppresses the click after a touch long press", () => {
    vi.useFakeTimers();
    const click = vi.fn();
    render(
      <ToolbarAction label="Explain">
        <button onClick={click}>Action</button>
      </ToolbarAction>,
    );
    const button = screen.getByRole("button");
    fireEvent.pointerDown(button, { pointerType: "touch" });
    act(() => vi.advanceTimersByTime(500));
    expect(screen.getByRole("tooltip")).toHaveTextContent("Explain");
    fireEvent.pointerUp(button, { pointerType: "touch" });
    fireEvent.click(button);
    expect(click).not.toHaveBeenCalled();
    vi.useRealTimers();
  });
});
