import { afterEach, expect, test, vi } from "vitest";
import { WAITING_START_CONFIRM, confirmStart } from "./startability";

const todo = { status_category: "todo" } as const;

afterEach(() => {
  vi.restoreAllMocks();
});

test("confirmStartAsksOnlyForWaitingTasks", () => {
  const confirm = vi.spyOn(window, "confirm").mockReturnValue(false);
  expect(confirmStart(todo)).toBe(true);
  expect(confirm).not.toHaveBeenCalled();
  expect(confirmStart({ status_category: "waiting" })).toBe(false);
  expect(confirm).toHaveBeenCalledWith(WAITING_START_CONFIRM);
  confirm.mockReturnValue(true);
  expect(confirmStart({ status_category: "waiting" })).toBe(true);
});
