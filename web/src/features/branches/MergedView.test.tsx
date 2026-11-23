import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { expect, test } from "vitest";
import { renderApp } from "../../test/render";
import { server } from "../../test/server";

test("opens the merged view and displays merge information", async () => {
  server.use(
    http.get("*/api/v1/projects/:prefix/merged", () =>
      HttpResponse.json({
        repo_path: "/repo",
        from: "2026-11-22",
        to: "2026-11-22",
        items: [
          {
            sha: "abc",
            merged_at: "2026-11-22T10:00:00+02:00",
            branch: "feature",
            tasks: [],
            pull_requests: [],
            diff: { files: 12, additions: 340, deletions: 58 },
            kinds: ["instruction", "go"],
            review: null,
          },
        ],
      }),
    ),
  );
  renderApp("/p/MOD/branches?view=merged");
  expect(await screen.findByText("12 files +340 -58")).toBeInTheDocument();
  expect(screen.getByText("No task")).toBeInTheDocument();
  expect(screen.getByText("instruction")).toBeInTheDocument();
  expect(screen.getByText("10:00")).toBeInTheDocument();
  expect(screen.getByRole("checkbox", { name: "Hide reviewed" })).toBeInTheDocument();
});

test("changes dates and hides reviewed items using URL state", async () => {
  const user = userEvent.setup();
  const requests: string[] = [];
  server.use(
    http.get("*/api/v1/projects/:prefix/merged", ({ request }) => {
      const url = new URL(request.url);
      requests.push(url.search);
      return HttpResponse.json({
        repo_path: "/repo",
        from: url.searchParams.get("from") ?? "2026-11-21",
        to: url.searchParams.get("to") ?? "2026-11-22",
        items: [
          {
            sha: "a",
            merged_at: "2026-11-22T10:00:00Z",
            branch: "first",
            tasks: [],
            pull_requests: [],
            diff: { files: 1, additions: 2, deletions: 3 },
            kinds: ["docs"],
            review: { verdict: "ok" },
          },
          {
            sha: "b",
            merged_at: "2026-11-21T10:00:00Z",
            branch: "second",
            tasks: [{ record_id: "r", display_id: "MOD-1", title: "A task" }],
            pull_requests: [],
            diff: { files: 2, additions: 4, deletions: 6 },
            kinds: ["web"],
            review: null,
          },
        ],
      });
    }),
  );
  const { router } = renderApp("/p/MOD/branches?view=merged&branch=feature");
  expect(await screen.findByRole("heading", { name: "2026-11-22" })).toBeInTheDocument();
  expect(screen.getByRole("heading", { name: "2026-11-21" })).toBeInTheDocument();
  expect(screen.getByRole("link", { name: "MOD-1" })).toHaveAttribute("href", "/p/MOD/tasks/MOD-1");
  await user.click(screen.getByRole("checkbox", { name: "Hide reviewed" }));
  expect(screen.queryByText("first")).not.toBeInTheDocument();
  expect(screen.getByText("second")).toBeInTheDocument();
  expect(router.state.location.searchStr).toContain("hide_reviewed=1");
  await user.clear(screen.getByLabelText("Pick date"));
  await user.type(screen.getByLabelText("Pick date"), "2026-11-20");
  await waitFor(() =>
    expect(
      requests.some(
        (request) => request.includes("from=2026-11-20") && request.includes("to=2026-11-20"),
      ),
    ).toBe(true),
  );
  expect(screen.getByRole("link", { name: "Graph" })).toHaveAttribute(
    "href",
    expect.stringContaining("branch=feature"),
  );
});

test("shortcuts use the server's default date and preserve the selected branch", async () => {
  const user = userEvent.setup();
  let yesterday = "2026-11-22";
  server.use(
    http.get("*/api/v1/projects/:prefix/merged", ({ request }) => {
      const url = new URL(request.url);
      return HttpResponse.json({
        repo_path: "/repo",
        from: url.searchParams.get("from") ?? yesterday,
        to: url.searchParams.get("to") ?? yesterday,
        items: [],
      });
    }),
  );
  const { router } = renderApp("/p/MOD/branches?view=merged&branch=feature");
  await screen.findByText("No merged changes.");
  await user.click(screen.getByRole("button", { name: "Today" }));
  await waitFor(() =>
    expect(router.state.location.search).toMatchObject({
      from: "2026-11-23",
      to: "2026-11-23",
      branch: "feature",
    }),
  );
  await user.click(screen.getByRole("button", { name: "Last 7 days" }));
  await waitFor(() =>
    expect(router.state.location.search).toMatchObject({ from: "2026-11-17", to: "2026-11-23" }),
  );
  await user.click(screen.getByRole("button", { name: "Yesterday" }));
  await waitFor(() =>
    expect(router.state.location.search).toMatchObject({ from: "2026-11-22", to: "2026-11-22" }),
  );
  yesterday = "2026-11-23";
  await user.click(screen.getByRole("button", { name: "Today" }));
  await waitFor(() =>
    expect(router.state.location.search).toMatchObject({ from: "2026-11-24", to: "2026-11-24" }),
  );
});

test("rail opens the merged view", async () => {
  server.use(
    http.get("*/api/v1/projects/:prefix/merged", () =>
      HttpResponse.json({ repo_path: "/repo", from: "2026-11-22", to: "2026-11-22", items: [] }),
    ),
  );
  const user = userEvent.setup();
  const { router } = renderApp("/p/MOD");
  const nav = await screen.findByRole("navigation", { name: "Project sections" });
  await user.click(within(nav).getByRole("link", { name: "Merged" }));
  expect(await screen.findByText("No merged changes.")).toBeInTheDocument();
  expect(router.state.location.search).toMatchObject({ view: "merged" });
  expect(within(nav).getByRole("link", { name: "Merged" })).toHaveAttribute("aria-current", "page");
  expect(within(nav).getByRole("link", { name: "Branches" })).not.toHaveAttribute("aria-current");
});
