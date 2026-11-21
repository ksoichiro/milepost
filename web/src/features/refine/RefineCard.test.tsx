import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import { afterEach, expect, test, vi } from "vitest";
import type { components } from "../../api/schema";
import { tasks } from "../../test/handlers";
import { renderWithProviders } from "../../test/render";
import { server } from "../../test/server";
import { refinement } from "./fixtures";
import styles from "./RefineCard.module.css";
import { RefineCard } from "./RefineCard";

type Schemas = components["schemas"];

afterEach(() => {
  vi.restoreAllMocks();
});

const baseTask = tasks[0] as Schemas["Task"];

function detail(overrides: Partial<Schemas["TaskDetail"]> = {}): Schemas["TaskDetail"] {
  return {
    ...baseTask,
    parent: { ...baseTask, id: "", display_id: "" },
    children: [],
    related: [],
    comments: [],
    activity: [],
    refinements: [],
    pull_requests: [],
    branches: [],
    agent_sessions: [],
    images: [],
    ...overrides,
  };
}

function comment(body: string): Schemas["Comment"] {
  return {
    id: "01CMTREF",
    task_id: baseTask.id,
    body,
    actor: "claude-code",
    created_at: "2026-10-24T11:01:00.000000000Z",
    updated_at: "2026-10-24T11:01:00.000000000Z",
    images: [],
  };
}

const proposalComment = comment("Refine proposal\n\n**Title:** x\n\ny");

function watchApply() {
  const applied: string[] = [];
  server.use(
    http.post("*/api/v1/tasks/MOD-1/refinements/:rid/apply", ({ params }) => {
      applied.push(String(params.rid));
      return HttpResponse.json(baseTask);
    }),
  );
  return applied;
}

test("proposalCardApplies", async () => {
  const user = userEvent.setup();
  const run = refinement();
  const applied = watchApply();
  // The task is unchanged since refine started, so no confirmation is asked.
  server.use(
    http.get("*/api/v1/tasks/MOD-1", () =>
      HttpResponse.json(detail({ refinements: [{ ...run, applied_at: "2026-10-24T12:00:00Z" }] })),
    ),
  );
  renderWithProviders(
    <RefineCard refinement={run} comment={proposalComment} task={detail({ refinements: [run] })} />,
  );

  expect(screen.getByText("Refine proposal")).toBeInTheDocument();
  await user.click(screen.getByRole("button", { name: "Apply" }));

  await waitFor(() => expect(applied).toEqual([run.id]));
});

test("appliedProposalShowsDisabledApplied", () => {
  const run = refinement({ applied_at: "2026-10-24T12:00:00Z" });
  renderWithProviders(
    <RefineCard refinement={run} comment={proposalComment} task={detail({ refinements: [run] })} />,
  );

  expect(screen.getByRole("button", { name: "Applied" })).toBeDisabled();
});

test("applyConfirmsOnlyOnTitleOrBodyChange", async () => {
  const user = userEvent.setup();
  const run = refinement();
  const applied = watchApply();
  const confirm = vi.spyOn(window, "confirm").mockReturnValue(false);
  const copy =
    "This task was edited after refine started. The proposal does not include those edits. Apply anyway?";

  const { unmount } = renderWithProviders(
    <RefineCard
      refinement={run}
      comment={proposalComment}
      task={detail({ title: "Edited title", refinements: [run] })}
    />,
  );
  await user.click(screen.getByRole("button", { name: "Apply" }));
  expect(confirm).toHaveBeenCalledWith(copy);
  expect(applied).toEqual([]);
  unmount();

  confirm.mockClear();
  const second = renderWithProviders(
    <RefineCard
      refinement={run}
      comment={proposalComment}
      task={detail({ body: "Edited body", refinements: [run] })}
    />,
  );
  await user.click(screen.getByRole("button", { name: "Apply" }));
  expect(confirm).toHaveBeenCalledWith(copy);
  expect(applied).toEqual([]);
  second.unmount();

  confirm.mockClear();
  renderWithProviders(
    <RefineCard
      refinement={run}
      comment={proposalComment}
      task={detail({ priority: "P3", refinements: [run] })}
    />,
  );
  await user.click(screen.getByRole("button", { name: "Apply" }));
  expect(confirm).not.toHaveBeenCalled();
  await waitFor(() => expect(applied).toEqual([run.id]));
});

test("applyTreatsNullAndEmptyBodyAsEqual", async () => {
  const user = userEvent.setup();
  const run = refinement({ base_body: null });
  const applied = watchApply();
  const confirm = vi.spyOn(window, "confirm").mockReturnValue(false);
  renderWithProviders(
    <RefineCard
      refinement={run}
      comment={proposalComment}
      task={detail({ body: "", title: run.base_title, refinements: [run] })}
    />,
  );

  await user.click(screen.getByRole("button", { name: "Apply" }));

  expect(confirm).not.toHaveBeenCalled();
  await waitFor(() => expect(applied).toHaveLength(1));
});

test("failureCardRetriesOnTheBackendThatFailed", async () => {
  const user = userEvent.setup();
  const run = refinement({ state: "failed", backend: "codex", comment_id: "01CMTREF" });
  const bodies: unknown[] = [];
  server.use(
    http.post("*/api/v1/tasks/MOD-1/refinements", async ({ request }) => {
      bodies.push(await request.json());
      return HttpResponse.json(refinement({ id: "01REF2", state: "running" }), { status: 202 });
    }),
  );
  renderWithProviders(
    <RefineCard
      refinement={run}
      comment={comment("Refine failed: Codex is not signed in.")}
      task={detail({ refinements: [run] })}
    />,
  );

  expect(screen.getByText("Ran with Codex")).toBeInTheDocument();
  await user.click(screen.getByRole("button", { name: "Retry" }));
  await waitFor(() => expect(bodies).toEqual([{ backend: "codex" }]));
});

test("failureCardShowsThatAutoRefineWillRetryAfterTheSignIn", () => {
  const run = refinement({
    state: "failed",
    comment_id: "01CMTREF",
    error_kind: "auth",
    sign_in_retry_at: "2026-10-24T11:16:00.000000000Z",
  });
  renderWithProviders(
    <RefineCard
      refinement={run}
      comment={comment("Refine failed: Claude Code is not signed in.")}
      task={detail({ refinements: [run] })}
    />,
  );

  expect(
    screen.getByText(/Auto refine will try again after .* if the sign-in is restored\./),
  ).toBeInTheDocument();
});

test("failureCardWithoutASchedulePromisesNoRetry", () => {
  const run = refinement({ state: "failed", comment_id: "01CMTREF", error_kind: "auth" });
  renderWithProviders(
    <RefineCard
      refinement={run}
      comment={comment("Refine failed: Claude Code is not signed in.")}
      task={detail({ refinements: [run] })}
    />,
  );

  expect(screen.queryByText(/Auto refine will try again/)).not.toBeInTheDocument();
});

test("failureCardRetries", async () => {
  const user = userEvent.setup();
  const run = refinement({ state: "failed", comment_id: "01CMTREF", error_kind: "timeout" });
  const started: string[] = [];
  server.use(
    http.post("*/api/v1/tasks/MOD-1/refinements", () => {
      started.push("start");
      return HttpResponse.json(refinement({ id: "01REF2", state: "running" }), { status: 202 });
    }),
  );
  renderWithProviders(
    <RefineCard
      refinement={run}
      comment={comment("Refine failed: timed out after 5m0s.")}
      task={detail({ refinements: [run] })}
    />,
  );

  expect(screen.getByText("Refine failed")).toBeInTheDocument();
  expect(screen.getByText(/timed out after 5m0s\./)).toBeInTheDocument();
  await user.click(screen.getByRole("button", { name: "Retry" }));

  await waitFor(() => expect(started).toHaveLength(1));
});

test("stoppedCardSaysStoppedAndRetries", async () => {
  const user = userEvent.setup();
  const run = refinement({ state: "failed", comment_id: "01CMTREF", error_kind: "cancelled" });
  const started: string[] = [];
  server.use(
    http.post("*/api/v1/tasks/MOD-1/refinements", () => {
      started.push("start");
      return HttpResponse.json(refinement({ id: "01REF2", state: "running" }), { status: 202 });
    }),
  );
  renderWithProviders(
    <RefineCard
      refinement={run}
      comment={comment("Refine was stopped.")}
      task={detail({ refinements: [run] })}
    />,
  );

  expect(screen.getByText("Refine stopped")).toBeInTheDocument();
  expect(screen.queryByText("Refine failed")).toBeNull();
  await user.click(screen.getByRole("button", { name: "Retry" }));
  await waitFor(() => expect(started).toHaveLength(1));
});

test("tbdBlankHighlighted", () => {
  const run = refinement({
    proposed_body: "**[TBD: version]** and **[要確認: version]** and **plain**",
  });
  renderWithProviders(
    <RefineCard refinement={run} comment={proposalComment} task={detail({ refinements: [run] })} />,
  );

  expect(screen.getByText("[TBD: version]")).toHaveClass(styles.blank!);
  expect(screen.getByText("[要確認: version]")).toHaveClass(styles.blank!);
  expect(screen.getByText("plain")).not.toHaveClass(styles.blank!);
});

test("appliedProposalStartsCollapsed", async () => {
  const user = userEvent.setup();
  const run = refinement({ applied_at: "2026-10-24T12:00:00Z" });
  renderWithProviders(
    <RefineCard refinement={run} comment={proposalComment} task={detail({ refinements: [run] })} />,
  );

  expect(screen.getByText("Refine proposal (applied)")).toBeInTheDocument();
  expect(screen.getByText("Make veins configurable.")).not.toBeVisible();
  await user.click(screen.getByText("Refine proposal (applied)"));
  expect(screen.getByText("Make veins configurable.")).toBeVisible();
});

test("onlyLatestUnappliedProposalStaysOpen", () => {
  const older = refinement();
  const newer = refinement({
    id: "01REF2",
    comment_id: "01CMTREF2",
    proposed_body: "Newer proposal.",
    started_at: "2026-10-24T11:10:00.000000000Z",
  });
  const task = detail({ refinements: [older, newer] });
  const { unmount } = renderWithProviders(
    <RefineCard refinement={older} comment={proposalComment} task={task} />,
  );
  expect(screen.getByText("Refine proposal (superseded)")).toBeInTheDocument();
  expect(screen.getByText("Make veins configurable.")).not.toBeVisible();
  unmount();

  renderWithProviders(<RefineCard refinement={newer} comment={proposalComment} task={task} />);
  expect(screen.getByText("Refine proposal")).toBeInTheDocument();
  expect(screen.getByText("Newer proposal.")).toBeVisible();
});

test("laterFailedRunDoesNotCollapseProposal", () => {
  const proposal = refinement();
  const failed = refinement({
    id: "01REF2",
    state: "failed",
    comment_id: "01CMTREF2",
    started_at: "2026-10-24T11:10:00.000000000Z",
  });
  renderWithProviders(
    <RefineCard
      refinement={proposal}
      comment={proposalComment}
      task={detail({ refinements: [proposal, failed] })}
    />,
  );

  expect(screen.getByText("Refine proposal")).toBeInTheDocument();
  expect(screen.getByText("Make veins configurable.")).toBeVisible();
});

test("proposalCardDismisses", async () => {
  const user = userEvent.setup();
  const run = refinement();
  const dismissed: string[] = [];
  const confirm = vi.spyOn(window, "confirm");
  server.use(
    http.post("*/api/v1/tasks/MOD-1/refinements/:rid/dismiss", ({ params }) => {
      dismissed.push(String(params.rid));
      return HttpResponse.json(baseTask);
    }),
  );
  renderWithProviders(
    <RefineCard refinement={run} comment={proposalComment} task={detail({ refinements: [run] })} />,
  );

  await user.click(screen.getByRole("button", { name: "Dismiss" }));

  await waitFor(() => expect(dismissed).toEqual([run.id]));
  expect(confirm).not.toHaveBeenCalled();
});

test("dismissedProposalIsFolded", () => {
  const run = refinement({ dismissed_at: "2026-10-24T12:00:00Z" });
  renderWithProviders(
    <RefineCard refinement={run} comment={proposalComment} task={detail({ refinements: [run] })} />,
  );

  expect(screen.getByText("Refine proposal (dismissed)")).toBeInTheDocument();
  expect(screen.getByRole("button", { name: "Dismissed", hidden: true })).toBeDisabled();
  expect(screen.queryByRole("button", { name: "Dismiss", hidden: true })).toBeNull();
});

test("foldedProposalsHaveNoDismiss", () => {
  const applied = refinement({ applied_at: "2026-10-24T12:00:00Z" });
  const { unmount } = renderWithProviders(
    <RefineCard
      refinement={applied}
      comment={proposalComment}
      task={detail({ refinements: [applied] })}
    />,
  );
  expect(screen.queryByRole("button", { name: "Dismiss", hidden: true })).toBeNull();
  unmount();

  const older = refinement();
  const newer = refinement({ id: "01REF2", started_at: "2026-10-24T11:10:00.000000000Z" });
  renderWithProviders(
    <RefineCard
      refinement={older}
      comment={proposalComment}
      task={detail({ refinements: [older, newer] })}
    />,
  );
  expect(screen.getByText("Refine proposal (superseded)")).toBeInTheDocument();
  expect(screen.queryByRole("button", { name: "Dismiss", hidden: true })).toBeNull();
});

test("objectionShownAboveTitle", () => {
  const run = refinement({
    objection_kind: "gone",
    objection_label: "target gone",
    objection_reason: "Removed in `web/src/x.tsx`.",
  });
  renderWithProviders(
    <RefineCard refinement={run} comment={proposalComment} task={detail({ refinements: [run] })} />,
  );

  const heading = screen.getByText("Objection (target gone)");
  const box = heading.closest(`.${styles.objection}`);
  expect(box).not.toBeNull();
  expect(screen.getByText("web/src/x.tsx").tagName).toBe("CODE");
  const title = screen.getByText("Title:");
  expect(box!.compareDocumentPosition(title) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
});

test("noObjectionNoBox", () => {
  const run = refinement();
  const { container } = renderWithProviders(
    <RefineCard refinement={run} comment={proposalComment} task={detail({ refinements: [run] })} />,
  );

  expect(container.querySelector(`.${styles.objection}`)).toBeNull();
});

test("appliedProposalKeepsObjectionInFold", () => {
  const run = refinement({
    applied_at: "2026-10-24T12:00:00Z",
    objection_kind: "conflict",
    objection_label: "conflicts with the repository",
    objection_reason: "Contradicts the spec.",
  });
  renderWithProviders(
    <RefineCard refinement={run} comment={proposalComment} task={detail({ refinements: [run] })} />,
  );

  const heading = screen.getByText("Objection (conflicts with the repository)");
  expect(heading.closest("details")).not.toBeNull();
  expect(heading).not.toBeVisible();
  // The folded card keeps an h4 (in its summary) above the objection's h5.
  expect(screen.getByText("Refine proposal (applied)").tagName).toBe("H4");
});

test("autoAppliedProposalFoldsWithoutDismiss", () => {
  const run = refinement({ applied_at: "2026-10-24T12:00:00Z", auto_applied: true });
  renderWithProviders(
    <RefineCard refinement={run} comment={proposalComment} task={detail({ refinements: [run] })} />,
  );

  const heading = screen.getByText("Refine proposal (auto-applied)");
  expect(heading.tagName).toBe("H4");
  expect(heading.parentElement?.tagName).toBe("SUMMARY");
  expect(screen.getByRole("button", { name: "Applied", hidden: true })).toBeDisabled();
  expect(screen.queryByRole("button", { name: "Dismiss", hidden: true })).toBeNull();
});

test("objectionOffersAskAboutThis", async () => {
  const user = userEvent.setup();
  const onAsk = vi.fn();
  const run = refinement({
    objection_kind: "gone",
    objection_label: "target gone",
    objection_reason: "Removed in `web/src/x.tsx`.",
  });
  renderWithProviders(
    <RefineCard
      refinement={run}
      comment={proposalComment}
      task={detail({ refinements: [run] })}
      onAsk={onAsk}
    />,
  );

  await user.click(screen.getByRole("button", { name: "Ask about this objection" }));

  expect(onAsk).toHaveBeenCalledWith({
    label: "target gone",
    reason: "Removed in `web/src/x.tsx`.",
  });
});

test("noObjectionNoAskButton", () => {
  const run = refinement();
  renderWithProviders(
    <RefineCard
      refinement={run}
      comment={proposalComment}
      task={detail({ refinements: [run] })}
      onAsk={vi.fn()}
    />,
  );

  expect(screen.queryByRole("button", { name: "Ask about this objection" })).toBeNull();
});

test("proposedLabelShownUnderTitle", () => {
  const run = refinement({ proposed_label: "bug" });
  renderWithProviders(
    <RefineCard refinement={run} comment={proposalComment} task={detail({ refinements: [run] })} />,
  );

  const label = screen.getByText("Label:");
  expect(label.parentElement).toHaveTextContent("Label: bug");
  const title = screen.getByText("Title:");
  expect(title.compareDocumentPosition(label) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
});

test("noProposedLabelNoLine", () => {
  const run = refinement();
  renderWithProviders(
    <RefineCard refinement={run} comment={proposalComment} task={detail({ refinements: [run] })} />,
  );

  expect(screen.queryByText("Label:")).toBeNull();
});
