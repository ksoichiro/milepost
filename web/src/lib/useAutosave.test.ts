import { act, renderHook } from "@testing-library/react";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { useAutosave } from "./useAutosave";

beforeEach(() => {
  vi.useFakeTimers();
});

afterEach(() => {
  vi.useRealTimers();
});

function setup(initial: string, save: (v: string) => Promise<void>) {
  return renderHook(({ value }) => useAutosave(value, save), {
    initialProps: { value: initial },
  });
}

test("savesOnceAfterDebounce", async () => {
  const save = vi.fn().mockResolvedValue(undefined);
  const { result, rerender } = setup("a", save);
  expect(result.current.status).toBe("idle");

  rerender({ value: "ab" });
  rerender({ value: "abc" });
  expect(result.current.status).toBe("edited");

  await act(async () => {
    await vi.advanceTimersByTimeAsync(799);
  });
  expect(save).not.toHaveBeenCalled();

  await act(async () => {
    await vi.advanceTimersByTimeAsync(1);
  });
  expect(save).toHaveBeenCalledTimes(1);
  expect(save).toHaveBeenCalledWith("abc");
  expect(result.current.status).toBe("saved");

  // Nothing is dirty any more, so no later save fires.
  await act(async () => {
    await vi.advanceTimersByTimeAsync(5000);
  });
  expect(save).toHaveBeenCalledTimes(1);
});

test("flushOnUnmountSavesPending", async () => {
  const save = vi.fn().mockResolvedValue(undefined);
  const { rerender, unmount } = setup("a", save);
  rerender({ value: "ab" });
  expect(save).not.toHaveBeenCalled();

  unmount();

  expect(save).toHaveBeenCalledTimes(1);
  expect(save).toHaveBeenCalledWith("ab");
});

test("flushOnUnmountDoesNothingWhenClean", () => {
  const save = vi.fn().mockResolvedValue(undefined);
  const { unmount } = setup("a", save);
  unmount();
  expect(save).not.toHaveBeenCalled();
});

test("flushSavesImmediately", async () => {
  const save = vi.fn().mockResolvedValue(undefined);
  const { result, rerender } = setup("a", save);
  rerender({ value: "ab" });

  await act(async () => {
    await result.current.flush();
  });

  expect(save).toHaveBeenCalledWith("ab");
  expect(result.current.status).toBe("saved");
});

test("flushReportsWhetherEverythingIsSaved", async () => {
  const save = vi.fn().mockResolvedValueOnce(undefined).mockRejectedValueOnce(new Error("down"));
  const { result, rerender } = setup("a", save);
  rerender({ value: "ab" });
  let saved = false;
  await act(async () => {
    saved = await result.current.flush();
  });
  expect(saved).toBe(true);

  rerender({ value: "abc" });
  await act(async () => {
    saved = await result.current.flush();
  });
  expect(saved).toBe(false);
});

test("beforeunloadFlushesPending", () => {
  const save = vi.fn().mockResolvedValue(undefined);
  const { rerender } = setup("a", save);
  rerender({ value: "ab" });

  const event = new Event("beforeunload", { cancelable: true });
  window.dispatchEvent(event);

  expect(save).toHaveBeenCalledWith("ab");
  // Best effort only: the page must not be held back by a prompt.
  expect(event.defaultPrevented).toBe(false);
});

test("failureKeepsValueAndReportsFailed", async () => {
  const save = vi.fn().mockRejectedValue(new Error("boom"));
  const { result, rerender } = setup("a", save);
  rerender({ value: "ab" });

  await act(async () => {
    await vi.advanceTimersByTimeAsync(800);
  });

  expect(result.current.status).toBe("failed");
  expect(save).toHaveBeenCalledTimes(1);
  // No automatic retry loop: the user decides.
  await act(async () => {
    await vi.advanceTimersByTimeAsync(10_000);
  });
  expect(save).toHaveBeenCalledTimes(1);
});

test("retryResends", async () => {
  const save = vi.fn().mockRejectedValueOnce(new Error("boom")).mockResolvedValue(undefined);
  const { result, rerender } = setup("a", save);
  rerender({ value: "ab" });
  await act(async () => {
    await vi.advanceTimersByTimeAsync(800);
  });
  expect(result.current.status).toBe("failed");

  await act(async () => {
    result.current.retry();
    await vi.advanceTimersByTimeAsync(0);
  });

  expect(save).toHaveBeenCalledTimes(2);
  expect(save).toHaveBeenLastCalledWith("ab");
  expect(result.current.status).toBe("saved");
});

test("editsDuringASaveAreSavedNext", async () => {
  let release: () => void = () => {};
  const save = vi
    .fn()
    .mockImplementationOnce(
      () =>
        new Promise<void>((resolve) => {
          release = resolve;
        }),
    )
    .mockResolvedValue(undefined);
  const { result, rerender } = setup("a", save);
  rerender({ value: "ab" });
  await act(async () => {
    await vi.advanceTimersByTimeAsync(800);
  });
  expect(result.current.status).toBe("saving");

  rerender({ value: "abc" });
  await act(async () => {
    release();
    await vi.advanceTimersByTimeAsync(800);
  });

  expect(save).toHaveBeenCalledTimes(2);
  expect(save).toHaveBeenLastCalledWith("abc");
  expect(result.current.status).toBe("saved");
});

test("baselineChangeIsNotAnEdit", async () => {
  const save = vi.fn().mockResolvedValue(undefined);
  const { result, rerender } = renderHook(
    ({ value, baseline }) => useAutosave(value, save, { baseline }),
    { initialProps: { value: "a", baseline: "a" } },
  );

  rerender({ value: "server", baseline: "server" });
  await act(async () => {
    await vi.advanceTimersByTimeAsync(2000);
  });

  expect(save).not.toHaveBeenCalled();
  expect(result.current.status).toBe("idle");
});
