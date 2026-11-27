import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { beforeEach, expect, test } from "vitest";
import type { components } from "../../api/schema";
import { renderApp } from "../../test/render";
import { server } from "../../test/server";

type Analysis = components["schemas"]["RefineAnalysis"];
type Suggestion = components["schemas"]["RefineSuggestion"];

function suggestion(over: Partial<Suggestion> = {}): Suggestion {
  return {
    id: "s1",
    analysis_id: "a1",
    project_id: "01PROJMOD",
    text: "Do not ask about naming",
    rationale: "Asked 4 times",
    reject_reason: "",
    status: "pending",
    decided_at: null,
    created_at: "2026-11-01T00:00:00Z",
    ...over,
  };
}

function analysis(over: Partial<Analysis> = {}): Analysis {
  return {
    id: "a1",
    project_id: "01PROJMOD",
    state: "succeeded",
    trigger: "manual",
    actor: "owner",
    backend: "claude",
    period_days: 7,
    max_runs: 100,
    refinements: 12,
    blanks: 3,
    error: "",
    created_at: "2026-11-01T00:00:00Z",
    finished_at: "2026-11-01T00:01:00Z",
    suggestions: [suggestion()],
    ...over,
  };
}

let analyses: Analysis[] = [];
let posts: unknown[] = [];
let patches: { id: string; body: Record<string, unknown> }[] = [];
let postStatus: { status: number; detail: string } | null = null;

beforeEach(() => {
  analyses = [];
  posts = [];
  patches = [];
  postStatus = null;
  server.use(
    http.get("*/api/v1/projects/:prefix/refine-analyses", () => HttpResponse.json(analyses)),
    http.post("*/api/v1/projects/:prefix/refine-analyses", async ({ request }) => {
      posts.push(await request.json());
      if (postStatus) {
        return HttpResponse.json(
          { title: "error", status: postStatus.status, detail: postStatus.detail },
          { status: postStatus.status },
        );
      }
      const created = analysis({ id: "new", state: "running", suggestions: null });
      analyses = [created, ...analyses];
      return HttpResponse.json(created, { status: 201 });
    }),
    http.patch("*/api/v1/refine-suggestions/:id", async ({ params, request }) => {
      const body = (await request.json()) as Record<string, unknown>;
      patches.push({ id: String(params.id), body });
      for (const item of analyses) {
        for (const s of item.suggestions ?? []) {
          if (s.id === params.id) Object.assign(s, body);
        }
      }
      return HttpResponse.json({});
    }),
  );
});

test("explainsWhatTheScreenIsFor", async () => {
  renderApp("/p/MOD/refine");

  expect(await screen.findByText(/added to this project's Refine prompt/)).toBeInTheDocument();
});

test("showsAnEmptyStateAndTheDefaultsOfTheRunForm", async () => {
  renderApp("/p/MOD/refine");

  expect(await screen.findByText(/No analyses yet/)).toBeInTheDocument();
  expect(screen.getByLabelText("Period (days)")).toHaveValue(7);
  expect(screen.getByLabelText("Max runs")).toHaveValue(100);
  expect(screen.getByRole("button", { name: "Run" })).toBeEnabled();
  expect(screen.getByText(/Nothing in effect/)).toBeInTheDocument();
});

test("runPostsTheFormValues", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD/refine");
  const days = await screen.findByLabelText("Period (days)");

  await user.clear(days);
  await user.type(days, "14");
  await user.click(screen.getByRole("button", { name: "Run" }));

  await waitFor(() => expect(posts).toEqual([{ period_days: 14, max_runs: 100 }]));
});

test("runIsDisabledForOutOfRangeValues", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD/refine");
  const days = await screen.findByLabelText("Period (days)");

  await user.clear(days);
  await user.type(days, "91");

  expect(screen.getByRole("button", { name: "Run" })).toBeDisabled();
});

test("runIsDisabledWhileAnAnalysisRuns", async () => {
  analyses = [analysis({ state: "running", suggestions: null, finished_at: null })];
  renderApp("/p/MOD/refine");

  const run = await screen.findByRole("button", { name: "Run" });
  expect(run).toBeDisabled();
  expect(screen.getByText("Running")).toBeInTheDocument();
});

test.each([
  [409, "an analysis is already running"],
  [422, "period_days must be between 1 and 90"],
  [503, "refine is unavailable"],
])("showsTheMessageOfARefused%iRun", async (status, detail) => {
  postStatus = { status, detail };
  const user = userEvent.setup();
  renderApp("/p/MOD/refine");

  await user.click(await screen.findByRole("button", { name: "Run" }));

  expect(await screen.findByRole("alert")).toHaveTextContent(detail);
});

test("listsAnalysesWithStateTriggerCountsAndErrors", async () => {
  analyses = [
    analysis({
      id: "a2",
      state: "failed",
      trigger: "auto",
      error: "claude exited",
      suggestions: [],
    }),
    analysis({ suggestions: [suggestion({ status: "rejected" })] }),
  ];
  renderApp("/p/MOD/refine");

  const list = await screen.findByRole("list", { name: "Analyses" });
  const [failed, done] = within(list).getAllByRole("listitem", { name: /analysis/i });
  expect(failed).toHaveTextContent("Failed");
  expect(failed).toHaveTextContent("Auto");
  expect(failed).toHaveTextContent("claude exited");
  expect(done).toHaveTextContent("Succeeded");
  expect(done).toHaveTextContent("Manual");
  expect(done).toHaveTextContent("12 refinements");
  expect(done).toHaveTextContent("3 blanks");
  expect(done).toHaveTextContent("Do not ask about naming");
  expect(done).toHaveTextContent("Asked 4 times");
});

test("approveAndRejectPatchTheStatus", async () => {
  const user = userEvent.setup();
  analyses = [analysis({ suggestions: [suggestion(), suggestion({ id: "s2", text: "Other" })] })];
  renderApp("/p/MOD/refine");

  const first = (await screen.findByText("Do not ask about naming")).closest("li") as HTMLElement;
  await user.click(within(first).getByRole("button", { name: "Approve" }));
  await waitFor(() => expect(patches).toContainEqual({ id: "s1", body: { status: "approved" } }));

  const second = screen.getByText("Other").closest("li") as HTMLElement;
  await user.click(within(second).getByRole("button", { name: "Reject" }));
  await user.type(within(second).getByRole("textbox"), " only for docs ");
  await user.click(within(second).getByRole("button", { name: "Confirm reject" }));
  await waitFor(() =>
    expect(patches).toContainEqual({
      id: "s2",
      body: { status: "rejected", reject_reason: "only for docs" },
    }),
  );
});

test("inEffectListsApprovedSuggestionsAndRevokeRejectsThem", async () => {
  const user = userEvent.setup();
  analyses = [analysis({ suggestions: [suggestion({ status: "approved" })] })];
  renderApp("/p/MOD/refine");

  const section = await screen.findByRole("region", { name: "In effect" });
  expect(within(section).getByText("Do not ask about naming")).toBeInTheDocument();
  await user.click(within(section).getByRole("button", { name: "Revoke" }));

  await user.click(within(section).getByRole("button", { name: "Confirm revoke" }));
  await waitFor(() =>
    expect(patches).toContainEqual({ id: "s1", body: { status: "rejected", reject_reason: "" } }),
  );
  await waitFor(() => expect(screen.queryByRole("button", { name: "Revoke" })).toBeNull());
});

test("rejectedSuggestionShowsItsReasonAndCancelSendsNothing", async () => {
  const user = userEvent.setup();
  analyses = [
    analysis({
      suggestions: [
        suggestion({ status: "rejected", reject_reason: "ok if scoped to docs" }),
        suggestion({ id: "s2", text: "Other" }),
      ],
    }),
  ];
  renderApp("/p/MOD/refine");

  expect(await screen.findByText("Reason: ok if scoped to docs")).toBeInTheDocument();
  const other = screen.getByText("Other").closest("li") as HTMLElement;
  await user.click(within(other).getByRole("button", { name: "Reject" }));
  await user.click(within(other).getByRole("button", { name: "Cancel" }));
  expect(within(other).getByRole("button", { name: "Reject" })).toBeInTheDocument();
  expect(patches).toEqual([]);
});

test("putBackReturnsADecidedSuggestionToPending", async () => {
  const user = userEvent.setup();
  analyses = [analysis({ suggestions: [suggestion({ status: "rejected" })] })];
  renderApp("/p/MOD/refine");

  await user.click(await screen.findByRole("button", { name: "Put back" }));

  await waitFor(() => expect(patches).toContainEqual({ id: "s1", body: { status: "pending" } }));
});

test("editSavesTheNewText", async () => {
  const user = userEvent.setup();
  analyses = [analysis()];
  renderApp("/p/MOD/refine");

  await user.click(await screen.findByRole("button", { name: "Edit" }));
  const box = screen.getByLabelText("Suggestion text");
  await user.clear(box);
  await user.type(box, "Ask about naming only once");
  await user.click(screen.getByRole("button", { name: "Save" }));

  await waitFor(() =>
    expect(patches).toContainEqual({ id: "s1", body: { text: "Ask about naming only once" } }),
  );
  await waitFor(() => expect(screen.queryByLabelText("Suggestion text")).toBeNull());
});

test("saveIsDisabledForEmptyOrOverlongText", async () => {
  const user = userEvent.setup();
  analyses = [analysis()];
  renderApp("/p/MOD/refine");

  await user.click(await screen.findByRole("button", { name: "Edit" }));
  const box = screen.getByLabelText("Suggestion text");
  await user.clear(box);
  expect(screen.getByRole("button", { name: "Save" })).toBeDisabled();

  // 167 * 3 bytes is over the 500 byte limit although it is only 167 characters.
  await user.click(box);
  await user.paste("あ".repeat(167));
  expect(screen.getByRole("button", { name: "Save" })).toBeDisabled();
  expect(screen.getByText(/501 \/ 500 bytes/)).toBeInTheDocument();

  await user.click(screen.getByRole("button", { name: "Cancel" }));
  expect(screen.queryByLabelText("Suggestion text")).toBeNull();
});

test("summarizesPendingSuggestionsPerAnalysisAtTheTop", async () => {
  analyses = [
    analysis({
      suggestions: [
        suggestion(),
        suggestion({ id: "s2", text: "Other" }),
        suggestion({ id: "s3", text: "Done", status: "approved" }),
      ],
    }),
  ];
  renderApp("/p/MOD/refine");

  const section = await screen.findByRole("region", { name: /Waiting for your decision/ });
  expect(section).toHaveTextContent("(2)");
  expect(within(section).getByRole("button")).toHaveTextContent("2 pending suggestions");
});

test("hidesThePendingSummaryWhenNothingWaits", async () => {
  analyses = [analysis({ suggestions: [suggestion({ status: "approved" })] })];
  renderApp("/p/MOD/refine");

  await screen.findByRole("region", { name: "In effect" });
  expect(screen.queryByRole("region", { name: /Waiting for your decision/ })).toBeNull();
});
