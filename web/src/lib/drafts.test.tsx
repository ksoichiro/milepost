import { act, renderHook } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { clearDraft, readDraft, useDraft, writeDraft } from "./drafts";

describe("drafts", () => {
  beforeEach(() => localStorage.clear());

  it("storesADraftPerKindAndId", () => {
    writeDraft("comment", "A-1", "one");
    writeDraft("comment", "A-2", "two");
    writeDraft("message", "A-1", "three");
    expect(readDraft("comment", "A-1")).toBe("one");
    expect(readDraft("comment", "A-2")).toBe("two");
    expect(readDraft("message", "A-1")).toBe("three");
    expect(readDraft("comment", "A-3")).toBe("");
  });

  it("removesTheKeyWhenTheDraftIsBlank", () => {
    writeDraft("comment", "A-1", "one");
    writeDraft("comment", "A-1", "  \n");
    expect(localStorage.length).toBe(0);
    writeDraft("comment", "A-1", "one");
    clearDraft("comment", "A-1");
    expect(localStorage.length).toBe(0);
  });

  it("swallowsStorageFailures", () => {
    const broken = vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => {
      throw new Error("full");
    });
    expect(() => writeDraft("comment", "A-1", "one")).not.toThrow();
    broken.mockRestore();
    const denied = vi.spyOn(Storage.prototype, "getItem").mockImplementation(() => {
      throw new Error("denied");
    });
    expect(readDraft("comment", "A-1")).toBe("");
    denied.mockRestore();
  });

  it("useDraftRestoresSavesAndClears", () => {
    writeDraft("comment", "A-1", "saved");
    const { result, rerender } = renderHook(({ id }) => useDraft("comment", id), {
      initialProps: { id: "A-1" },
    });
    expect(result.current[0]).toBe("saved");

    act(() => result.current[1]("edited"));
    expect(readDraft("comment", "A-1")).toBe("edited");

    // Switching the id (a different task) loads that task's draft.
    rerender({ id: "A-2" });
    expect(result.current[0]).toBe("");
    act(() => result.current[1]("other"));
    rerender({ id: "A-1" });
    expect(result.current[0]).toBe("edited");

    act(() => result.current[2]());
    expect(result.current[0]).toBe("");
    expect(readDraft("comment", "A-1")).toBe("");
    expect(readDraft("comment", "A-2")).toBe("other");
  });
});
