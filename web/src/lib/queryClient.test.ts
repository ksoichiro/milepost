import { expect, test } from "vitest";
import { ApiError } from "../api/client";
import { shouldRetry } from "./queryClient";

test("doesNotRetryClientErrors", () => {
  expect(shouldRetry(0, new ApiError(401, "unauthorized"))).toBe(false);
  expect(shouldRetry(0, new ApiError(404, "not found"))).toBe(false);
});

test("retriesOtherFailuresOnce", () => {
  expect(shouldRetry(0, new ApiError(503, "unavailable"))).toBe(true);
  expect(shouldRetry(0, new TypeError("Failed to fetch"))).toBe(true);
  expect(shouldRetry(1, new TypeError("Failed to fetch"))).toBe(false);
});
