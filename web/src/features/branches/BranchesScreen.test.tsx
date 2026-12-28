import { screen, within } from "@testing-library/react";
import { http, HttpResponse } from "msw";
import { expect, test, vi } from "vitest";
import type { components } from "../../api/schema";
import { renderApp } from "../../test/render";
import { server } from "../../test/server";

type ProjectBranches = components["schemas"]["ProjectBranches"];
type ProjectBranch = components["schemas"]["ProjectBranch"];

function branch(over: Partial<ProjectBranch> = {}): ProjectBranch {
  return {
    name: "feat/x",
    exists: true,
    tip: "0123456789abcdef0123456789abcdef01234567",
    subject: "add x",
    committed_at: "2026-11-08T10:00:00Z",
    base: { branch: "main", commit: "fedcba9876543210fedcba9876543210fedcba98", task_ids: [] },
    merge: { known: true, stage: "branch", merge_commit: "", tip: "" },
    worktree: "",
    tasks: [],
    ...over,
  };
}

function serve(body: Partial<ProjectBranches>) {
  server.use(
    http.get("*/api/v1/projects/:prefix/branches", () =>
      HttpResponse.json({
        repo_path: "/repo",
        branches: [],
        next_cursor: "",
        ...body,
      }),
    ),
  );
}

test("listsBranchesWithTaskBaseStageAndWorktree", async () => {
  serve({
    branches: [
      branch({
        name: "dep",
        worktree: "/wt/dep",
        base: { branch: "pre", commit: "abcdef0123", task_ids: ["MOD-1"] },
        tasks: [{ display_id: "MOD-2", title: "Second", record_id: "r2" }],
      }),
      branch({
        name: "old",
        exists: false,
        merge: { known: true, stage: "merged", merge_commit: "11223344556677", tip: "" },
        base: undefined,
        tasks: [{ display_id: "MOD-3", title: "Third", record_id: "r3" }],
      }),
      branch({ name: "manual" }),
    ],
  });
  renderApp("/p/MOD/branches");

  const dep = await screen.findByRole("listitem", { name: "Branch dep" });
  expect(within(dep).getByRole("link", { name: "MOD-2" })).toHaveAttribute(
    "href",
    "/p/MOD/tasks/MOD-2",
  );
  expect(within(dep).getByRole("link", { name: "MOD-1" })).toHaveAttribute(
    "href",
    "/p/MOD/tasks/MOD-1",
  );
  expect(dep).toHaveTextContent("from pre");
  expect(dep).toHaveTextContent("/wt/dep");
  expect(within(dep).getByText("Branch")).toBeInTheDocument();

  const old = screen.getByRole("listitem", { name: "Branch old" });
  expect(within(old).getByText("Merged")).toBeInTheDocument();
  expect(within(old).getByText("Deleted")).toBeInTheDocument();
  expect(old).toHaveTextContent("merge 1122334");

  expect(screen.getByRole("listitem", { name: "Branch manual" })).toHaveTextContent("No task");
});

test("highlightsTheBranchNamedInTheSearch", async () => {
  serve({ branches: [branch({ name: "a" }), branch({ name: "feat/x" })] });
  renderApp("/p/MOD/branches?branch=feat%2Fx");

  const row = await screen.findByRole("listitem", { name: "Branch feat/x" });
  expect(row).toHaveAttribute("aria-current", "true");
  expect(screen.getByRole("listitem", { name: "Branch a" })).not.toHaveAttribute("aria-current");
});

test("showsGitNotesWithoutFailing", async () => {
  serve({ error: "git for-each-ref failed (exit 128)", branches: [branch()] });
  renderApp("/p/MOD/branches");

  expect(await screen.findByText("git for-each-ref failed (exit 128)")).toBeInTheDocument();
  expect(screen.getByText(/not detected and stay at Branch/)).toBeInTheDocument();
});

test("doesNotClaimThereAreNoBranchesWhenTheRunnerIsOffline", async () => {
  serve({ error: "Runner studio is offline" });
  renderApp("/p/MOD/branches");

  expect(await screen.findByText("Runner studio is offline")).toBeInTheDocument();
  expect(screen.queryByText("No branches.")).not.toBeInTheDocument();
});

test("showsAnEmptyState", async () => {
  serve({});
  renderApp("/p/MOD/branches");

  expect(await screen.findByText("No branches.")).toBeInTheDocument();
});

test("showsAnAlertWhenTheRequestFails", async () => {
  server.use(
    http.get("*/api/v1/projects/:prefix/branches", () => HttpResponse.json({}, { status: 500 })),
  );
  renderApp("/p/MOD/branches");

  expect(await screen.findByRole("alert")).toHaveTextContent("Could not load branches.");
});

function servePages(pages: Record<string, ProjectBranches>, seen: string[] = []) {
  server.use(
    http.get("*/api/v1/projects/:prefix/branches", ({ request }) => {
      const cursor = new URL(request.url).searchParams.get("cursor") ?? "";
      seen.push(cursor);
      return HttpResponse.json(pages[cursor]);
    }),
  );
}

test("followsNextCursorUntilTheLastPage", async () => {
  const seen: string[] = [];
  servePages(
    {
      "": { repo_path: "/repo", branches: [branch({ name: "p1" })], next_cursor: "c1" },
      c1: { repo_path: "/repo", branches: [branch({ name: "p2" })], next_cursor: "c2" },
      c2: { repo_path: "/repo", branches: [branch({ name: "p3" })], next_cursor: "" },
    },
    seen,
  );
  renderApp("/p/MOD/branches");

  // jsdom has no IntersectionObserver, so every page loads at once.
  expect(await screen.findByRole("listitem", { name: "Branch p3" })).toBeInTheDocument();
  expect(screen.getByRole("listitem", { name: "Branch p1" })).toBeInTheDocument();
  expect(screen.getByRole("listitem", { name: "Branch p2" })).toBeInTheDocument();
  expect(seen).toEqual(["", "c1", "c2"]);
  expect(screen.queryByText("Loading more…")).not.toBeInTheDocument();
});

test("keepsLoadingUntilTheHighlightedBranchAppears", async () => {
  servePages({
    "": { repo_path: "/repo", branches: [branch({ name: "p1" })], next_cursor: "c1" },
    c1: { repo_path: "/repo", branches: [branch({ name: "target" })], next_cursor: "" },
  });
  renderApp("/p/MOD/branches?branch=target");

  const row = await screen.findByRole("listitem", { name: "Branch target" });
  expect(row).toHaveAttribute("aria-current", "true");
});

test("loadsTheNextPageWhenTheEndComesIntoView", async () => {
  const observers: Array<(entries: Array<{ isIntersecting: boolean }>) => void> = [];
  vi.stubGlobal(
    "IntersectionObserver",
    class {
      constructor(cb: (entries: Array<{ isIntersecting: boolean }>) => void) {
        observers.push(cb);
      }
      observe() {}
      disconnect() {}
    },
  );
  try {
    const seen: string[] = [];
    servePages(
      {
        "": { repo_path: "/repo", branches: [branch({ name: "p1" })], next_cursor: "c1" },
        c1: { repo_path: "/repo", branches: [branch({ name: "p2" })], next_cursor: "" },
      },
      seen,
    );
    renderApp("/p/MOD/branches");

    expect(await screen.findByText("Loading more…")).toBeInTheDocument();
    expect(seen).toEqual([""]);
    observers.at(-1)?.([{ isIntersecting: true }]);
    expect(await screen.findByRole("listitem", { name: "Branch p2" })).toBeInTheDocument();
    expect(seen).toEqual(["", "c1"]);
    expect(screen.queryByText("Loading more…")).not.toBeInTheDocument();
  } finally {
    vi.unstubAllGlobals();
  }
});

test("showsTheMergeReviewAndLinksToItsMergedRow", async () => {
  const sha = "11223344556677889900aabbccddeeff00112233";
  serve({
    branches: [
      branch({
        name: "old",
        exists: false,
        merge: {
          known: true,
          stage: "merged",
          merge_commit: sha,
          tip: "",
          review: {
            verdict: "ok",
            note: "",
            actor: "owner",
            created_at: "2026-11-28T01:00:00Z",
            updated_at: "2026-11-28T01:00:00Z",
          },
        },
      }),
    ],
  });
  renderApp("/p/MOD/branches");

  const row = await screen.findByRole("listitem", { name: "Branch old" });
  const link = within(row).getByRole("link", { name: "Merge review: OK" });
  expect(link).toHaveAttribute("href", expect.stringContaining(`sha=${sha}`));
});
