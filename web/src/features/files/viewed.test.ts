import { act, renderHook } from "@testing-library/react";
import { beforeEach, expect, it } from "vitest";
import { useViewed, viewedSessionsLimit } from "./viewed";

const change = (path: string, digest?: string, status = "M") => ({
  path,
  status,
  ...(digest !== undefined && { digest }),
});

beforeEach(() => localStorage.clear());

it("keepsAMarkUntilTheFileChanges", () => {
  const first = renderHook(() => useViewed("s1"));
  expect(first.result.current.isViewed(change("a.go", "1"))).toBe(false);
  act(() => first.result.current.setViewed(change("a.go", "1"), true));
  expect(first.result.current.isViewed(change("a.go", "1"))).toBe(true);
  first.unmount();

  const again = renderHook(() => useViewed("s1")).result.current;
  expect(again.isViewed(change("a.go", "1"))).toBe(true);
  expect(again.isViewed(change("a.go", "2"))).toBe(false);
  expect(again.isViewed(change("b.go", "1"))).toBe(false);
  expect(renderHook(() => useViewed("s2")).result.current.isViewed(change("a.go", "1"))).toBe(
    false,
  );
});

it("removesAMark", () => {
  const { result } = renderHook(() => useViewed("s1"));
  act(() => result.current.setViewed(change("a.go", "1"), true));
  act(() => result.current.setViewed(change("a.go", "1"), false));
  expect(result.current.isViewed(change("a.go", "1"))).toBe(false);
});

// A runner of an older version sends no digest.
it("holdsAMarkWithoutADigestUntilTheStatusChanges", () => {
  const { result } = renderHook(() => useViewed("s1"));
  act(() => result.current.setViewed(change("a.go"), true));
  expect(result.current.isViewed(change("a.go"))).toBe(true);
  expect(result.current.isViewed(change("a.go", undefined, "D"))).toBe(false);
});

it("forgetsTheSessionsTouchedLongestAgo", () => {
  for (let i = 0; i <= viewedSessionsLimit; i++) {
    const { result } = renderHook(() => useViewed(`s${i}`));
    act(() => result.current.setViewed(change("a.go", "1"), true));
  }
  const viewed = (id: string) =>
    renderHook(() => useViewed(id)).result.current.isViewed(change("a.go", "1"));
  expect(viewed("s0")).toBe(false);
  expect(viewed("s1")).toBe(true);
});

it("survivesBrokenStorage", () => {
  localStorage.setItem("milepost.viewedFiles", '{"not":"a list"}');
  const { result } = renderHook(() => useViewed("s1"));
  expect(result.current.isViewed(change("a.go", "1"))).toBe(false);
  act(() => result.current.setViewed(change("a.go", "1"), true));
  expect(result.current.isViewed(change("a.go", "1"))).toBe(true);
});
