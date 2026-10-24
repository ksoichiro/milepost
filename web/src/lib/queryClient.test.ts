import { MutationObserver } from "@tanstack/react-query";
import { expect, test } from "vitest";
import { ApiError } from "../api/client";
import { isOnline, markNetworkOk } from "./online";
import { createQueryClient, shouldRetry } from "./queryClient";

test("doesNotRetryClientErrors", () => {
  expect(shouldRetry(0, new ApiError(401, "unauthorized"))).toBe(false);
  expect(shouldRetry(0, new ApiError(404, "not found"))).toBe(false);
});

test("retriesOtherFailuresOnce", () => {
  expect(shouldRetry(0, new ApiError(503, "unavailable"))).toBe(true);
  expect(shouldRetry(0, new TypeError("Failed to fetch"))).toBe(true);
  expect(shouldRetry(1, new TypeError("Failed to fetch"))).toBe(false);
});

test("aMutationThatNeverGotAResponseMarksOffline", async () => {
  const observer = new MutationObserver(createQueryClient(), {
    mutationFn: () => Promise.reject(new TypeError("Failed to fetch")),
  });
  try {
    await observer.mutate().catch(() => {});
    expect(isOnline()).toBe(false);
  } finally {
    markNetworkOk();
  }
});

test("aMutationTheServerRefusedDoesNotMarkOffline", async () => {
  const observer = new MutationObserver(createQueryClient(), {
    mutationFn: () => Promise.reject(new ApiError(500, "database is locked")),
  });
  await observer.mutate().catch(() => {});
  expect(isOnline()).toBe(true);
});
