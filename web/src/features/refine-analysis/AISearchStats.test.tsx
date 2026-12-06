import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { beforeEach, expect, test } from "vitest";
import type { components } from "../../api/schema";
import { renderApp } from "../../test/render";
import { server } from "../../test/server";

type Stats = components["schemas"]["AISearchStats"];

function stats(over: Partial<Stats> = {}): Stats {
  return {
    searches: 5,
    oldest: "2026-12-01T00:00:00Z",
    newest: "2026-12-05T00:00:00Z",
    succeeded: 4,
    failed: 1,
    running: 0,
    filter_only: 1,
    judged: 3,
    saved: 1,
    from_saved_filter: 2,
    average_seconds: 12.4,
    longest_seconds: 75,
    backends: [
      { key: "claude", count: 4 },
      { key: "codex", count: 1 },
    ],
    conditions: [
      {
        text: "tasks an agent can do alone",
        count: 3,
        queries: ["status:Todo", "priority:P3"],
        judged: 3,
        saved: true,
        from_saved_filter: 2,
        last_at: "2026-12-05T00:00:00Z",
      },
      {
        text: "p1 bugs",
        count: 1,
        queries: [],
        judged: 0,
        saved: false,
        from_saved_filter: 0,
        last_at: "2026-12-02T00:00:00Z",
      },
    ],
    judged_searches: [
      {
        id: "s1",
        project: "MOD",
        actor: "owner",
        backend: "claude",
        text: "tasks an agent can do alone",
        query: "status:Todo",
        judged: true,
        remainder: "needs no manual step",
        compared: 12,
        state: "succeeded",
        error: "",
        saved_filter_id: "",
        saved: false,
        created_at: "2026-12-05T00:00:00Z",
        finished_at: "2026-12-05T00:00:20Z",
        matches: [
          { task_id: "t1", display_id: "MOD-1", title: "Fix typo", reason: "a one line change" },
        ],
      },
    ],
    failures: [{ error: "timeout", count: 1, last_at: "2026-12-03T00:00:00Z" }],
    ...over,
  };
}

let current: Stats;
let requests: URLSearchParams[] = [];

beforeEach(() => {
  current = stats();
  requests = [];
  server.use(
    http.get("*/api/v1/projects/:prefix/refine-analyses", () => HttpResponse.json([])),
    http.get("*/api/v1/projects/:prefix/ai-search-stats", ({ request }) => {
      requests.push(new URL(request.url).searchParams);
      return HttpResponse.json(current);
    }),
  );
});

test("showsTheTotalsOfTheRecordedSearches", async () => {
  renderApp("/p/MOD/refine");

  const list = await screen.findByLabelText("AI search totals");
  expect(within(list).getByText("4 succeeded, 1 failed")).toBeInTheDocument();
  expect(within(list).getByText("1 Filter (25%), 3 AI picked (75%)")).toBeInTheDocument();
  expect(within(list).getByText("1 saved, 2 from a saved filter")).toBeInTheDocument();
  expect(within(list).getByText("claude 4, codex 1")).toBeInTheDocument();
  expect(within(list).getByText("12 s on average, 1 min 15 s at most")).toBeInTheDocument();
  expect(requests[0]?.get("days")).toBe("0");
  expect(requests[0]?.get("limit")).toBe("1000");
});

test("listsConditionsWithTheirFilters", async () => {
  renderApp("/p/MOD/refine");

  const list = await screen.findByRole("list", { name: "Conditions" });
  const items = within(list).getAllByRole("listitem");
  expect(items).toHaveLength(2);
  expect(within(items[0]!).getByText("tasks an agent can do alone")).toBeInTheDocument();
  expect(
    within(items[0]!).getByText(/3 runs, 3 AI picked, saved, 2 from a saved filter/),
  ).toBeInTheDocument();
  expect(within(items[0]!).getByText("status:Todo")).toBeInTheDocument();
  expect(within(items[0]!).getByText("priority:P3")).toBeInTheDocument();
  expect(within(items[1]!).queryByText(/Filter:/)).not.toBeInTheDocument();
});

test("showsWhatTheAIPickedAndWhy", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD/refine");

  const list = await screen.findByRole("list", { name: "AI picked searches" });
  expect(within(list).getByText("Judged: needs no manual step")).toBeInTheDocument();
  expect(within(list).getByText(/Picked 1 of 12 tasks/)).toBeInTheDocument();
  await user.click(within(list).getByText("Picked tasks"));
  expect(within(list).getByText("MOD-1")).toBeVisible();
  expect(within(list).getByText(/a one line change/)).toBeVisible();
});

test("groupsFailuresByError", async () => {
  renderApp("/p/MOD/refine");

  const list = await screen.findByRole("list", { name: "Failures" });
  expect(within(list).getByText("timeout")).toBeInTheDocument();
  expect(within(list).getByText(/1 search, last/)).toBeInTheDocument();
});

test("saysWhenNoSearchWasRecorded", async () => {
  current = stats({ searches: 0, oldest: null, newest: null });
  renderApp("/p/MOD/refine");

  expect(await screen.findByText("No AI searches in this range.")).toBeInTheDocument();
  expect(screen.queryByLabelText("AI search totals")).not.toBeInTheDocument();
});

test("saysWhenEveryRunWasAFilterAndNothingFailed", async () => {
  current = stats({ judged_searches: [], failures: [] });
  renderApp("/p/MOD/refine");

  expect(await screen.findByText(/answered by the filter alone/)).toBeInTheDocument();
  expect(screen.getByText("No failed searches.")).toBeInTheDocument();
});

test("theRangeFieldsAskAgainAndAnInvalidValueKeepsTheLastRange", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD/refine");
  const days = await screen.findByLabelText("Search period (days)");
  const limit = screen.getByLabelText("Max searches");

  await user.type(days, "30");
  await waitFor(() => expect(requests.at(-1)?.get("days")).toBe("30"));

  await user.clear(limit);
  // "5", "50" and "500" are valid on the way; "5000" is not and is not asked.
  await user.type(limit, "5000");
  expect(limit).toHaveAttribute("aria-invalid", "true");
  await waitFor(() => expect(requests.at(-1)?.get("limit")).toBe("500"));
  expect(requests.some((params) => params.get("limit") === "5000")).toBe(false);
  expect(screen.getByLabelText("AI search totals")).toBeInTheDocument();

  await user.clear(limit);
  await user.type(limit, "20");
  await waitFor(() => expect(requests.at(-1)?.get("limit")).toBe("20"));
  expect(limit).toHaveAttribute("aria-invalid", "false");
});

test("reportsALoadError", async () => {
  server.use(
    http.get("*/api/v1/projects/:prefix/ai-search-stats", () =>
      HttpResponse.json({ title: "error", status: 500, detail: "boom" }, { status: 500 }),
    ),
  );
  renderApp("/p/MOD/refine");

  expect(await screen.findByText("Could not load AI searches.")).toBeInTheDocument();
});
