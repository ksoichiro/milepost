import { expect, test } from "vitest";
import type { PaseoStatus, Project } from "../../api/types";
import { startBlockReason } from "./startability";

const available: PaseoStatus = { available: true, reason: "" };
const withRepo = { repo_path: "/src/mod" } as Project;
const todo = { status_category: "todo" } as const;

test("startableReturnsNull", () => {
  expect(startBlockReason(available, withRepo, todo, true)).toBeNull();
});

test("offlineComesFirst", () => {
  const unavailable: PaseoStatus = { available: false, reason: "no token" };
  expect(startBlockReason(unavailable, { repo_path: null } as Project, todo, false)).toBe(
    "You are offline",
  );
});

test("unavailableStatusReturnsItsReason", () => {
  const unavailable: PaseoStatus = {
    available: false,
    reason: "Starting agents requires a server token",
  };
  expect(startBlockReason(unavailable, { repo_path: null } as Project, todo, true)).toBe(
    "Starting agents requires a server token",
  );
});

test("missingRepoPathIsReported", () => {
  const message = "Set the repository path in project settings";
  expect(startBlockReason(available, { repo_path: null } as Project, todo, true)).toBe(message);
  expect(startBlockReason(available, { repo_path: "" } as Project, todo, true)).toBe(message);
});

test("finishedTasksAreReportedLast", () => {
  for (const status_category of ["done", "canceled"] as const) {
    expect(startBlockReason(available, withRepo, { status_category }, true)).toBe(
      "Finished tasks cannot be started",
    );
  }
});

test("loadingStatusDoesNotBlock", () => {
  expect(startBlockReason(undefined, withRepo, todo, true)).toBeNull();
});
