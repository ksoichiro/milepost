import { act, renderHook } from "@testing-library/react";
import { expect, test } from "vitest";
import type { Task } from "../../api/types";
import { tasks as fixtureTasks } from "../../test/handlers";
import { useChecked, useSelection } from "./selection";

const base = fixtureTasks[0] as Task;

function task(id: string): Task {
  return { ...base, id, display_id: id };
}

const [a, b, c] = [task("a"), task("b"), task("c")];

function renderSelection(flat: Task[], urlId: string | null = null) {
  return renderHook(
    (props: { flat: Task[]; urlId: string | null }) =>
      useSelection(props.flat, { urlId: props.urlId }),
    { initialProps: { flat, urlId } },
  );
}

test("nextWrapsNowhere", () => {
  const { result } = renderSelection([a, b]);
  expect(result.current.selectedId).toBeNull();

  act(() => void result.current.next());
  expect(result.current.selectedId).toBe("a");
  act(() => void result.current.next());
  act(() => void result.current.next());
  expect(result.current.selectedId).toBe("b");

  act(() => void result.current.prev());
  act(() => void result.current.prev());
  expect(result.current.selectedId).toBe("a");
});

test("selectionFollowsIdAfterReorder", () => {
  const { result, rerender } = renderSelection([a, b, c]);
  act(() => result.current.select("b"));

  rerender({ flat: [c, b, a], urlId: null });
  expect(result.current.selectedId).toBe("b");
  act(() => void result.current.next());
  expect(result.current.selectedId).toBe("a");
});

test("removedSelectionMovesToFollowingTask", () => {
  const { result, rerender } = renderSelection([a, b, c]);
  act(() => result.current.select("b"));

  rerender({ flat: [a, c], urlId: null });
  expect(result.current.selectedId).toBe("c");
  // At the end of the list there is nothing after it, so the one before.
  rerender({ flat: [a], urlId: null });
  expect(result.current.selectedId).toBe("a");
  rerender({ flat: [], urlId: null });
  expect(result.current.selectedId).toBeNull();
});

test("selectionFollowsTheUrlTask", () => {
  // The detail route can open before the list has loaded.
  const { result, rerender } = renderSelection([], "b");
  expect(result.current.selectedId).toBeNull();
  rerender({ flat: [a, b, c], urlId: "b" });
  expect(result.current.selectedId).toBe("b");

  act(() => result.current.select("a"));
  rerender({ flat: [a, b, c], urlId: "c" });
  expect(result.current.selectedId).toBe("c");

  // Closing the detail keeps the row selected.
  rerender({ flat: [a, b, c], urlId: null });
  expect(result.current.selectedId).toBe("c");
});

test("checkedToggleAddsAndRemoves", () => {
  const { result } = renderHook(() => useChecked([a, b, c]));
  act(() => result.current.toggle("a"));
  act(() => result.current.toggle("c"));
  expect(result.current.tasks.map((t) => t.id)).toEqual(["a", "c"]);
  expect(result.current.has("a")).toBe(true);
  act(() => result.current.toggle("a"));
  expect(result.current.tasks.map((t) => t.id)).toEqual(["c"]);
});

test("checkedRangeRunsFromTheLastToggledRow", () => {
  const { result } = renderHook(() => useChecked([a, b, c]));
  act(() => result.current.toggle("a"));
  act(() => result.current.range("c", null));
  expect(result.current.tasks.map((t) => t.id)).toEqual(["a", "b", "c"]);
});

test("checkedRangeFallsBackToTheCursorRow", () => {
  const { result } = renderHook(() => useChecked([a, b, c]));
  act(() => result.current.range("c", "b"));
  expect(result.current.tasks.map((t) => t.id)).toEqual(["b", "c"]);
});

test("checkedKeepsIdsAcrossAFilterButOnlyReportsVisibleTasks", () => {
  const { result, rerender } = renderHook((props: { flat: Task[] }) => useChecked(props.flat), {
    initialProps: { flat: [a, b, c] },
  });
  act(() => result.current.toggle("a"));
  act(() => result.current.toggle("b"));
  rerender({ flat: [b, c] });
  expect(result.current.tasks.map((t) => t.id)).toEqual(["b"]);
  rerender({ flat: [a, b, c] });
  expect(result.current.tasks.map((t) => t.id)).toEqual(["a", "b"]);
});

test("checkedClearEmptiesTheSet", () => {
  const { result } = renderHook(() => useChecked([a, b]));
  act(() => result.current.toggle("a"));
  act(() => result.current.clear());
  expect(result.current.tasks).toEqual([]);
});

test("checkedRemoveUnticksOnlyTheGivenRows", () => {
  const { result } = renderHook(() => useChecked([a, b, c]));
  act(() => result.current.toggle("a"));
  act(() => result.current.toggle("b"));
  act(() => result.current.toggle("c"));
  act(() => result.current.remove(["a", "c"]));
  expect(result.current.tasks.map((t) => t.id)).toEqual(["b"]);
});
