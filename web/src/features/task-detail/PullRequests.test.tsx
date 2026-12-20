import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import { afterEach, expect, test, vi } from "vitest";
import type { components } from "../../api/schema";
import { toast } from "../../components/Toast";
import { tasks } from "../../test/handlers";
import { renderWithProviders } from "../../test/render";
import { server } from "../../test/server";
import { taskRefetchIntervalFor } from "../../api/queries";
import { PullRequests } from "./PullRequests";

type Schemas = components["schemas"];

afterEach(() => {
  vi.restoreAllMocks();
});

const baseTask = tasks[0] as Schemas["Task"];
const agentId = "0123456789abcdef-agent";

function pullRequest(overrides: Partial<Schemas["PullRequest"]> = {}): Schemas["PullRequest"] {
  return {
    id: "01PR1",
    task_id: baseTask.id,
    url: "https://github.com/o/r/pull/33",
    number: 33,
    branch: "feat/x",
    agent_id: agentId,
    actor: "claude-code",
    created_at: "2026-10-24T11:00:00.000000000Z",
    updated_at: "2026-10-24T11:00:00.000000000Z",
    state: null,
    is_draft: false,
    mergeable: null,
    checks: null,
    checked_at: null,
    watching: false,
    watch_until: null,
    ...overrides,
  };
}

function detail(pull_requests: Schemas["PullRequest"][]): Schemas["TaskDetail"] {
  return {
    ...baseTask,
    parent: { ...baseTask, id: "", display_id: "" },
    children: [],
    related: [],
    comments: [],
    activity: [],
    refinements: [],
    pull_requests,
    branches: [],
    agent_sessions: [],
    images: [],
  };
}

test("showsTheAddActionWithoutPullRequests", () => {
  renderWithProviders(<PullRequests task={detail([])} />);
  expect(screen.getByRole("heading", { name: "Pull requests" })).toBeInTheDocument();
  expect(screen.getByRole("button", { name: "Add" })).toBeInTheDocument();
  expect(screen.queryByRole("list")).not.toBeInTheDocument();
});

test("addLinksThePullRequestAndCloses", async () => {
  const user = userEvent.setup();
  let body: unknown = null;
  server.use(
    http.post("*/api/v1/tasks/:id/pull-requests", async ({ request, params }) => {
      expect(params.id).toBe("MOD-1");
      body = await request.json();
      return HttpResponse.json(detail([pullRequest()]), { status: 201 });
    }),
  );
  renderWithProviders(<PullRequests task={detail([])} />);

  await user.click(screen.getByRole("button", { name: "Add" }));
  const url = screen.getByRole("textbox", { name: "Pull request URL" });
  expect(url).toHaveFocus();
  await user.type(url, "  https://github.com/o/r/pull/33  ");
  await user.type(screen.getByRole("textbox", { name: "Branch (optional)" }), "feat/x");
  await user.click(screen.getByRole("button", { name: "Link" }));

  await waitFor(() =>
    expect(body).toEqual({ url: "https://github.com/o/r/pull/33", branch: "feat/x" }),
  );
  await waitFor(() =>
    expect(screen.queryByRole("textbox", { name: "Pull request URL" })).not.toBeInTheDocument(),
  );
});

test("addWithoutBranchSendsOnlyTheUrl", async () => {
  const user = userEvent.setup();
  let body: unknown = null;
  server.use(
    http.post("*/api/v1/tasks/:id/pull-requests", async ({ request }) => {
      body = await request.json();
      return HttpResponse.json(detail([pullRequest()]));
    }),
  );
  renderWithProviders(<PullRequests task={detail([])} />);

  await user.click(screen.getByRole("button", { name: "Add" }));
  await user.type(
    screen.getByRole("textbox", { name: "Pull request URL" }),
    "https://github.com/o/r/pull/33{Enter}",
  );

  await waitFor(() => expect(body).toEqual({ url: "https://github.com/o/r/pull/33" }));
});

test("addRefusedKeepsTheFormAndShowsTheReason", async () => {
  const user = userEvent.setup();
  const toastError = vi.spyOn(toast, "error");
  server.use(
    http.post("*/api/v1/tasks/:id/pull-requests", () =>
      HttpResponse.json(
        { title: "Unprocessable Entity", status: 422, detail: "not a pull request URL" },
        { status: 422, headers: { "Content-Type": "application/problem+json" } },
      ),
    ),
  );
  renderWithProviders(<PullRequests task={detail([])} />);

  await user.click(screen.getByRole("button", { name: "Add" }));
  await user.type(
    screen.getByRole("textbox", { name: "Pull request URL" }),
    "https://github.com/o/r{Enter}",
  );

  await waitFor(() =>
    expect(toastError).toHaveBeenCalledWith(
      expect.stringContaining("not a pull request URL"),
      expect.anything(),
    ),
  );
  expect(screen.getByRole("textbox", { name: "Pull request URL" })).toHaveValue(
    "https://github.com/o/r",
  );
});

test("addIsDisabledUntilAUrlIsTyped", async () => {
  const user = userEvent.setup();
  renderWithProviders(<PullRequests task={detail([])} />);

  await user.click(screen.getByRole("button", { name: "Add" }));
  expect(screen.getByRole("button", { name: "Link" })).toBeDisabled();
  await user.type(screen.getByRole("textbox", { name: "Pull request URL" }), "   ");
  expect(screen.getByRole("button", { name: "Link" })).toBeDisabled();
});

test("escapeAndCancelCloseTheForm", async () => {
  const user = userEvent.setup();
  renderWithProviders(<PullRequests task={detail([])} />);

  await user.click(screen.getByRole("button", { name: "Add" }));
  await user.keyboard("{Escape}");
  expect(screen.queryByRole("textbox", { name: "Pull request URL" })).not.toBeInTheDocument();

  await user.click(screen.getByRole("button", { name: "Add" }));
  await user.click(screen.getByRole("button", { name: "Cancel" }));
  expect(screen.queryByRole("textbox", { name: "Pull request URL" })).not.toBeInTheDocument();
});

test("showsPullRequestDetails", () => {
  renderWithProviders(<PullRequests task={detail([pullRequest()])} />);

  expect(screen.getByRole("heading", { name: "Pull requests" })).toBeInTheDocument();
  const link = screen.getByRole("link", { name: "#33" });
  expect(link).toHaveAttribute("href", "https://github.com/o/r/pull/33");
  expect(link).toHaveAttribute("target", "_blank");
  expect(screen.getByText("o/r")).toBeInTheDocument();
  expect(screen.getByText("feat/x")).toBeInTheDocument();
  expect(screen.getByText(agentId)).toHaveAttribute("title", agentId);
});

test("removeAsksThenDeletes", async () => {
  const user = userEvent.setup();
  const confirm = vi.spyOn(window, "confirm").mockReturnValue(true);
  let deleted = "";
  server.use(
    http.delete("*/api/v1/tasks/:id/pull-requests/:prId", ({ params }) => {
      deleted = `${String(params.id)}/${String(params.prId)}`;
      return new HttpResponse(null, { status: 204 });
    }),
  );
  renderWithProviders(<PullRequests task={detail([pullRequest()])} />);

  await user.click(screen.getByRole("button", { name: "Remove PR #33" }));

  expect(confirm).toHaveBeenCalledWith("Remove PR #33 from this task?");
  await waitFor(() => expect(deleted).toBe("MOD-1/01PR1"));
});

test("removeDeclinedDoesNotDelete", async () => {
  const user = userEvent.setup();
  vi.spyOn(window, "confirm").mockReturnValue(false);
  let called = false;
  server.use(
    http.delete("*/api/v1/tasks/:id/pull-requests/:prId", () => {
      called = true;
      return new HttpResponse(null, { status: 204 });
    }),
  );
  renderWithProviders(<PullRequests task={detail([pullRequest()])} />);

  await user.click(screen.getByRole("button", { name: "Remove PR #33" }));

  expect(called).toBe(false);
});

test("prLinksToSession", async () => {
  const withSession: Schemas["TaskDetail"] = {
    ...detail([pullRequest({ agent_id: "s1" })]),
    agent_sessions: [{ id: "s1" } as Schemas["AgentSession"]],
  };
  renderWithProviders(<PullRequests task={withSession} />, { route: "/p/MOD/tasks/MOD-1" });
  const link = await screen.findByRole("link", { name: "Open agent session" });
  expect(link.getAttribute("href")).toContain("tab=agent");
  expect(link.getAttribute("href")).toContain("session=s1");
});

function ago(ms: number): string {
  return new Date(Date.now() - ms).toISOString();
}

test("showsStatusOfAWatchedPullRequest", () => {
  const checkedAt = ago(20_000);
  renderWithProviders(
    <PullRequests
      task={detail([
        pullRequest({
          state: "OPEN",
          checks: "failing",
          mergeable: "MERGEABLE",
          checked_at: checkedAt,
          watching: true,
          watch_until: ago(-600_000),
        }),
      ])}
    />,
  );
  expect(screen.getByText("Open · ✗ Checks failing · Mergeable")).toBeInTheDocument();
  const time = screen.getByText("Watching, checked just now");
  expect(time).toHaveAttribute("title", new Date(checkedAt).toLocaleString());
});

test("showsCheckedTimeOfAPullRequestNotWatched", () => {
  renderWithProviders(
    <PullRequests
      task={detail([pullRequest({ state: "MERGED", checked_at: ago(2 * 3_600_000) })])}
    />,
  );
  expect(screen.getByText("Merged")).toBeInTheDocument();
  expect(screen.getByText("checked 2h ago")).toBeInTheDocument();
});

test("showsUnknownStatusForAPullRequestNeverChecked", () => {
  renderWithProviders(<PullRequests task={detail([pullRequest()])} />);
  expect(screen.getByText("Status unknown")).toBeInTheDocument();
});

test("refreshesOncePerTaskOpened", async () => {
  // Refreshes fired by earlier tests may still be in flight; let them land
  // on the default handler before this test's handler is installed.
  await new Promise((resolve) => setTimeout(resolve, 100));
  const posted: string[] = [];
  server.use(
    http.post("*/api/v1/tasks/:id/pull-requests/refresh", ({ params }) => {
      posted.push(String(params.id));
      return HttpResponse.json(detail([pullRequest()]));
    }),
  );
  const view = renderWithProviders(<PullRequests task={detail([pullRequest()])} />);
  await waitFor(() => expect(posted).toEqual([baseTask.display_id]));

  view.rerender(<PullRequests task={detail([pullRequest({ checks: "passing" })])} />);
  await new Promise((resolve) => setTimeout(resolve, 50));
  expect(posted).toHaveLength(1);

  view.rerender(<PullRequests task={{ ...detail([pullRequest()]), display_id: "MOD-9" }} />);
  await waitFor(() => expect(posted).toEqual([baseTask.display_id, "MOD-9"]));
});

test("pollsTheDetailWhileAPullRequestIsWatched", () => {
  const watching = detail([pullRequest({ watching: true })]);
  expect(taskRefetchIntervalFor(watching)).toBe(10_000);
  expect(taskRefetchIntervalFor(detail([pullRequest()]))).toBe(false);
  const refining = { ...detail([]), refinements: [{ state: "running" }] } as Schemas["TaskDetail"];
  expect(taskRefetchIntervalFor(refining)).not.toBe(false);
  expect(taskRefetchIntervalFor(undefined)).toBe(false);
});

test("putsTheStateIconBeforeTheNumberInTheLink", () => {
  const { container } = renderWithProviders(
    <PullRequests task={detail([pullRequest({ state: "OPEN", checked_at: ago(1000) })])} />,
  );
  const link = screen.getByRole("link", { name: "#33" });
  expect(link.firstElementChild?.tagName.toLowerCase()).toBe("svg");
  expect(link.textContent).toBe("#33");
  expect(container.querySelectorAll("svg[data-state]")).toHaveLength(1);
});

test("showsNoIconForAPullRequestNeverChecked", () => {
  renderWithProviders(<PullRequests task={detail([pullRequest()])} />);
  expect(screen.getByRole("link", { name: "#33" }).querySelector("svg")).toBeNull();
});
