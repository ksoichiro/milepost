import { cleanup, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import { expect, test, vi } from "vitest";
import type { components } from "../../api/schema";
import { agentJob } from "../../test/handlers";
import { renderWithProviders } from "../../test/render";
import { server } from "../../test/server";
import { AgentToolbar } from "./AgentToolbar";
import { selectOption } from "../../test/select";

type Schemas = components["schemas"];

function session(over: Partial<Schemas["AgentSession"]> = {}): Schemas["AgentSession"] {
  return {
    id: "s1",
    task_id: "t",
    state: "idle",
    branch: "agent/one",
    worktree_path: "/w/one",
    preview_url: null,
    created_at: "2026-10-31T01:00:00Z",
    ...over,
  } as Schemas["AgentSession"];
}

function serve(
  opts: {
    preview?: string | null;
    changes?: Schemas["Change"][];
    status?: Partial<Schemas["AgentStatus"]>;
    // Pull requests recorded on the task, tied to a session or not.
    pullRequests?: Partial<Schemas["PullRequest"]>[];
  } = {},
) {
  if (opts.pullRequests !== undefined) {
    const pull_requests = opts.pullRequests.map((pr, i) => ({
      id: `pr${i}`,
      url: `https://github.com/o/r/pull/${i + 1}`,
      number: i + 1,
      agent_id: "",
      branch: "",
      ...pr,
    }));
    server.use(
      http.post("*/api/v1/tasks/MOD-1/pull-requests/refresh", () =>
        HttpResponse.json({ id: "t", display_id: "MOD-1", pull_requests }),
      ),
      http.get("*/api/v1/tasks/MOD-1", () =>
        HttpResponse.json({ id: "t", display_id: "MOD-1", pull_requests }),
      ),
    );
  }
  server.use(
    http.get("*/api/v1/agent-sessions/status", () =>
      HttpResponse.json({ available: true, reason: "", finish_available: true, ...opts.status }),
    ),
    http.get("*/api/v1/agent-sessions/s1", () =>
      HttpResponse.json(session({ preview_url: opts.preview ?? null })),
    ),
    http.get("*/api/v1/agent-sessions/s1/changes", () =>
      HttpResponse.json({ changes: opts.changes ?? [] }),
    ),
  );
}

function renderToolbar(s = session(), sessions = [s], question = false) {
  renderWithProviders(
    <AgentToolbar
      taskId="MOD-1"
      sessions={sessions}
      session={s}
      question={question}
      onSelect={vi.fn()}
    />,
  );
}

test("previewHiddenWithoutUrl", async () => {
  serve({ preview: null });
  renderToolbar();
  await screen.findByRole("button", { name: /Changes/ });
  expect(screen.queryByRole("link", { name: "Preview" })).not.toBeInTheDocument();
});

test("previewOpensInNewTab", async () => {
  serve({ preview: "https://x.ts.net:8443/p/abc/" });
  renderToolbar();
  const link = await screen.findByRole("link", { name: "Preview" });
  expect(link).toHaveAttribute("href", "https://x.ts.net:8443/p/abc/");
  expect(link).toHaveAttribute("target", "_blank");
  expect(link.getAttribute("rel")).toContain("noopener");
});

test("copyPathWritesWorktree", async () => {
  const user = userEvent.setup();
  serve();
  const writeText = vi.fn().mockResolvedValue(undefined);
  Object.defineProperty(navigator, "clipboard", { value: { writeText }, configurable: true });
  renderToolbar();
  await user.click(screen.getByRole("button", { name: "Copy path" }));
  expect(writeText).toHaveBeenCalledWith("/w/one");
});

test("copyLinkWritesTheSessionUrl", async () => {
  const user = userEvent.setup();
  serve();
  const writeText = vi.fn().mockResolvedValue(undefined);
  Object.defineProperty(navigator, "clipboard", { value: { writeText }, configurable: true });
  renderToolbar();
  await user.click(screen.getByRole("button", { name: "Copy link" }));
  expect(writeText).toHaveBeenCalledOnce();
  expect(String(writeText.mock.calls[0]?.[0])).toContain("session=s1");
});

test("changesCountAndList", async () => {
  const user = userEvent.setup();
  serve({
    changes: [
      { path: "a.go", status: "M" },
      { path: "b.go", status: "?" },
    ],
  });
  renderToolbar();
  const button = await screen.findByRole("button", { name: "Changes (2)" });
  await user.click(button);
  expect(await screen.findByText("a.go")).toBeInTheDocument();
  expect(screen.getByText("b.go")).toBeInTheDocument();
});

test("changesHiddenWhenFinished", async () => {
  serve();
  renderToolbar(session({ state: "finished" }));
  await screen.findByText("Finished");
  expect(screen.queryByRole("button", { name: /Changes/ })).not.toBeInTheDocument();
  expect(screen.queryByRole("button", { name: "Copy path" })).not.toBeInTheDocument();
  expect(screen.queryByRole("button", { name: "Review" })).not.toBeInTheDocument();
});

test("mergeAndFinishNeedsASessionThatIsNotFinished", async () => {
  serve();
  const done = session({ state: "finished" });
  renderWithProviders(
    <AgentToolbar taskId="MOD-1" sessions={[done]} session={done} onSelect={vi.fn()} />,
  );
  await screen.findByText("Finished");
  expect(screen.queryByRole("button", { name: "Merge and finish" })).not.toBeInTheDocument();
});

test("selectListsSessionsAndSwitches", async () => {
  const user = userEvent.setup();
  serve();
  const a = session({ id: "s1", created_at: "2026-10-31T01:00:00Z", branch: "agent/one" });
  const b = session({ id: "s2", created_at: "2026-10-31T02:00:00Z", branch: "agent/two" });
  const onSelect = vi.fn();
  renderWithProviders(
    <AgentToolbar taskId="MOD-1" sessions={[b, a]} session={a} onSelect={onSelect} />,
  );
  const select = screen.getByRole("combobox", { name: "Session" });
  expect(select).toHaveAttribute("data-value", "s1");
  await selectOption(user, select, "s2");
  expect(onSelect).toHaveBeenCalledWith("s2");
});

test("toolbarHasNoInterruptButton", async () => {
  serve();
  renderToolbar(session({ state: "running" }));
  await screen.findByText("Working");
  expect(screen.queryByRole("button", { name: "Interrupt" })).not.toBeInTheDocument();
});

test("toolbarMarksWorkingToPulse", async () => {
  serve();
  renderToolbar(session({ state: "running" }));
  expect(await screen.findByText("Working")).toHaveAttribute("data-working");
});

test("toolbarDoesNotPulseWhenIdle", async () => {
  serve();
  renderToolbar(session({ state: "idle" }));
  expect(await screen.findByText("Your turn")).not.toHaveAttribute("data-working");
});

test.each([
  ["starting", false, "Starting"],
  ["running", false, "Working"],
  ["requires_action", false, "Approval needed"],
  ["requires_action", true, "Question"],
  ["idle", false, "Your turn"],
  ["stopped", false, "Stopped"],
  ["failed", false, "Failed"],
  ["finished", false, "Finished"],
] as const)("stateLabel %s question=%s is %s", async (state, question, label) => {
  serve();
  renderToolbar(session({ state }), undefined, question);
  expect(await screen.findByText(label)).toBeInTheDocument();
});

test("mergeAndFinishWithoutClaude", async () => {
  // claude missing makes sessions unavailable, but finishing does not run it.
  serve({
    status: { available: false, reason: "claude not found", finish_available: true },
    pullRequests: [{ agent_id: "s1" }],
  });
  renderToolbar();
  // Changes runs git through the session endpoints, so it goes once the
  // status is in; Merge and finish stays.
  await waitFor(() =>
    expect(screen.queryByRole("button", { name: /Changes/ })).not.toBeInTheDocument(),
  );
  expect(screen.getByRole("button", { name: "Merge and finish" })).toBeInTheDocument();
});

test("finishIsOfferedUntilASessionPullRequestExists", async () => {
  serve();
  renderToolbar();
  expect(await screen.findByRole("button", { name: "Finish" })).toBeInTheDocument();
  expect(screen.queryByRole("button", { name: "Merge and finish" })).not.toBeInTheDocument();
});

test.each([
  ["its agent_id", { agent_id: "s1" }],
  ["its branch", { branch: "agent/one" }],
])("mergeAndFinishReplacesFinishWhenAPullRequestHas %s", async (_, pr) => {
  serve({ pullRequests: [pr] });
  renderToolbar();
  expect(await screen.findByRole("button", { name: "Merge and finish" })).toBeInTheDocument();
  expect(screen.queryByRole("button", { name: "Finish" })).not.toBeInTheDocument();
});

test("aPullRequestOfNoSessionKeepsFinish", async () => {
  serve({ pullRequests: [{ agent_id: "other", branch: "elsewhere" }] });
  renderToolbar();
  // Wait for the task so the label is not the default of an unloaded query.
  await screen.findByText("Your turn");
  expect(await screen.findByRole("button", { name: "Finish" })).toBeInTheDocument();
});

test("mergeAndFinishHiddenWithoutToken", async () => {
  serve({
    status: {
      available: false,
      reason: "Agent sessions require a server token",
      finish_available: false,
    },
  });
  renderToolbar();
  await screen.findByText("Your turn");
  await waitFor(() =>
    expect(screen.queryByRole("button", { name: "Merge and finish" })).not.toBeInTheDocument(),
  );
});

test("mergeIsOfferedNextToMergeAndFinish", async () => {
  const user = userEvent.setup();
  serve({ pullRequests: [{ agent_id: "s1" }] });
  renderToolbar();
  expect(await screen.findByRole("button", { name: "Merge and finish" })).toBeInTheDocument();
  await user.click(screen.getByRole("button", { name: "Merge" }));
  expect(await screen.findByText("Merge pull requests of MOD-1")).toBeInTheDocument();
});

test("mergeExplainsThatSessionsAreKept", async () => {
  serve({ pullRequests: [{ agent_id: "s1" }] });
  renderToolbar();
  const button = await screen.findByRole("button", { name: "Merge" });
  expect(button).toHaveAttribute("title", "Merge pull requests (keep sessions)");
  expect(button).toHaveAccessibleDescription("Merge pull requests (keep sessions)");
});

test("mergeHiddenWithoutToken", async () => {
  serve({
    status: {
      available: false,
      reason: "Agent sessions require a server token",
      finish_available: false,
    },
  });
  renderToolbar();
  await screen.findByText("Your turn");
  await waitFor(() =>
    expect(screen.queryByRole("button", { name: "Merge" })).not.toBeInTheDocument(),
  );
});

test("mergeNeedsASessionThatIsNotFinished", async () => {
  serve();
  const done = session({ state: "finished" });
  renderWithProviders(
    <AgentToolbar taskId="MOD-1" sessions={[done]} session={done} onSelect={vi.fn()} />,
  );
  await screen.findByText("Finished");
  expect(screen.queryByRole("button", { name: "Merge" })).not.toBeInTheDocument();
});

test("mergeAndFinishIsDisabledWhileAJobRuns", async () => {
  serve({ pullRequests: [{ agent_id: "s1" }] });
  server.use(http.get("*/api/v1/agent-jobs", () => HttpResponse.json({ items: [agentJob()] })));
  renderToolbar();
  const button = await screen.findByRole("button", { name: "Merge and finish" });
  await waitFor(() => expect(button).toBeDisabled());
  expect(button).toHaveAttribute("title", "A finish is running on this task");
  expect(screen.getByRole("button", { name: "Merge" })).toBeDisabled();
});

test("mergeAndFinishAreDisabledWhileASessionIsStarting", async () => {
  serve({ pullRequests: [{ agent_id: "s1" }] });
  const starting = session({ state: "starting" });
  renderWithProviders(
    <AgentToolbar taskId="MOD-1" sessions={[starting]} session={starting} onSelect={vi.fn()} />,
  );
  const button = await screen.findByRole("button", { name: "Merge and finish" });
  expect(button).toBeDisabled();
  expect(button).toHaveAttribute("title", "An agent session is still starting");
  expect(screen.getByRole("button", { name: "Merge" })).toBeDisabled();
});

test("opens an editable review prompt", async () => {
  const user = userEvent.setup();
  serve();
  server.use(
    http.get("*/api/v1/tasks/MOD-1/agent-sessions/s1/review-prompt", () =>
      HttpResponse.json({ prompt: "Inspect the changes" }),
    ),
  );
  renderToolbar();
  await user.click(await screen.findByRole("button", { name: "Review" }));
  expect(await screen.findByDisplayValue("Inspect the changes")).toBeInTheDocument();
  expect(screen.getByRole("button", { name: "Start review" })).toBeEnabled();
});

test("review explains the Codex command restriction", async () => {
  const user = userEvent.setup();
  serve();
  server.use(
    http.get("*/api/v1/tasks/MOD-1/agent-sessions/s1/review-prompt", () =>
      HttpResponse.json({ prompt: "Inspect" }),
    ),
  );
  renderToolbar();
  await user.click(await screen.findByRole("button", { name: "Review" }));
  await selectOption(user, screen.getByRole("combobox", { name: "Backend" }), "codex");
  expect(
    screen.getByText("Codex chats run commands in a read-only sandbox without approvals."),
  ).toBeInTheDocument();
});

test("no pull request links when none are recorded", async () => {
  serve({ pullRequests: [] });
  renderToolbar();
  await screen.findByText("Your turn");
  expect(screen.queryByRole("link", { name: /Pull request/ })).not.toBeInTheDocument();
});

test.each(["running", "idle", "finished"] as const)(
  "all pull requests remain visible when %s",
  async (state) => {
    serve({
      pullRequests: [
        { number: 1, state: "OPEN", agent_id: "s1" },
        { number: 2, state: "MERGED", agent_id: "other" },
        { number: 3, state: "CLOSED", agent_id: "" },
      ],
    });
    renderToolbar(session({ state }));
    for (const number of [1, 2, 3]) {
      const link = await screen.findByRole("link", { name: `Pull request #${number}` });
      expect(link).toHaveAttribute("href", `https://github.com/o/r/pull/${number}`);
      expect(link).toHaveAttribute("target", "_blank");
      expect(link.getAttribute("rel")).toContain("noopener");
      expect(link.querySelector("svg")).toHaveAttribute(
        "data-state",
        ["open", "merged", "closed"][number - 1],
      );
    }
  },
);

test("one unrelated pull request is visible and refreshed", async () => {
  serve({ pullRequests: [{ number: 42, agent_id: "other", state: "OPEN" }] });
  const refresh = vi.fn(() =>
    HttpResponse.json({
      id: "t",
      display_id: "MOD-1",
      pull_requests: [
        { id: "pr0", number: 42, url: "https://github.com/o/r/pull/42", state: "MERGED" },
      ],
    }),
  );
  server.use(http.post("*/api/v1/tasks/MOD-1/pull-requests/refresh", refresh));
  renderToolbar();
  const link = await screen.findByRole("link", { name: "Pull request #42" });
  await waitFor(() => expect(link.querySelector("svg")).toHaveAttribute("data-state", "merged"));
  expect(refresh).toHaveBeenCalledTimes(1);
});

test("newly linked pull requests appear without reloading", async () => {
  serve({ pullRequests: [] });
  renderToolbar();
  await screen.findByText("Your turn");
  serve({ pullRequests: [{ number: 9, state: "OPEN" }] });
  expect(
    await screen.findByRole("link", { name: "Pull request #9" }, { timeout: 7000 }),
  ).toBeInTheDocument();
}, 10000);

test("terminalIsOfferedWhileTheWorktreeExistsAndTheServerAllowsIt", async () => {
  serve();
  server.use(
    http.get("*/api/v1/terminals", () => HttpResponse.json({ available: true, terminals: [] })),
  );
  renderToolbar(session({ state: "exited" } as Partial<Schemas["AgentSession"]>));
  expect(await screen.findByRole("button", { name: "Terminal" })).toBeInTheDocument();
  cleanup();
  renderToolbar(session({ state: "finished" }));
  await screen.findByRole("button", { name: "Copy link" });
  expect(screen.queryByRole("button", { name: "Terminal" })).not.toBeInTheDocument();
});
