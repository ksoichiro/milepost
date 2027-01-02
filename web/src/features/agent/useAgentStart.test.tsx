import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import { expect, test, vi } from "vitest";
import type { components } from "../../api/schema";
import { renderWithProviders } from "../../test/render";
import { server } from "../../test/server";
import { useAgentStart } from "./useAgentStart";

type Schemas = components["schemas"];

function Harness({ category }: { category: Schemas["Task"]["status_category"] }) {
  const start = useAgentStart("MOD", {
    display_id: "MOD-1",
    title: "T",
    body: null,
    status_category: category,
  });
  return (
    <>
      <p>reason: {start.reason ?? "none"}</p>
      <button onClick={start.request}>go</button>
      {start.dialog}
    </>
  );
}

function setup(
  repoPath: string | null,
  available = true,
  runnerPaths: { runner: string; repo_path: string }[] = [],
) {
  server.use(
    http.get("*/api/v1/agent-sessions/status", () =>
      HttpResponse.json({ available, reason: available ? "" : "no token" }),
    ),
    http.get("*/api/v1/projects", () =>
      HttpResponse.json([
        {
          id: "p",
          prefix: "MOD",
          name: "Mod",
          repo_path: repoPath,
          runner_paths: runnerPaths,
          archived_at: null,
        },
      ]),
    ),
  );
}

test("shiftARequiresRepoPath", async () => {
  setup(null);
  renderWithProviders(<Harness category="todo" />, { route: "/" });
  expect(
    await screen.findByText("reason: Set the repository path in project settings"),
  ).toBeInTheDocument();
});

test("startAllowedWithACheckoutOnARunnerOnly", async () => {
  const user = userEvent.setup();
  setup(null, true, [{ runner: "studio", repo_path: "/there" }]);
  renderWithProviders(<Harness category="todo" />, { route: "/" });
  await waitFor(() => expect(screen.getByText("reason: none")).toBeInTheDocument());
  await user.click(screen.getByRole("button", { name: "go" }));
  expect(await screen.findByText("Start MOD-1 agent")).toBeInTheDocument();
  expect(screen.getByText("studio: /there")).toBeInTheDocument();
});

test("startRefusedWhenUnavailable", async () => {
  setup("/repo", false);
  renderWithProviders(<Harness category="todo" />, { route: "/" });
  expect(await screen.findByText("reason: no token")).toBeInTheDocument();
});

test("startAllowedOnFinishedTask", async () => {
  const user = userEvent.setup();
  setup("/repo");
  renderWithProviders(<Harness category="done" />, { route: "/" });
  await waitFor(() => expect(screen.getByText("reason: none")).toBeInTheDocument());
  await user.click(screen.getByRole("button", { name: "go" }));
  expect(await screen.findByText("Start MOD-1 agent")).toBeInTheDocument();
});

test("closingTheDialogReturnsFocusToTheButton", async () => {
  const user = userEvent.setup();
  setup("/repo");
  renderWithProviders(<Harness category="todo" />, { route: "/" });
  await waitFor(() => expect(screen.getByText("reason: none")).toBeInTheDocument());
  await user.click(screen.getByRole("button", { name: "go" }));
  await screen.findByText("Start MOD-1 agent");
  await user.keyboard("{Escape}");
  await waitFor(() => expect(screen.getByRole("button", { name: "go" })).toHaveFocus());
});

test("startOnWaitingTaskAsksFirst", async () => {
  const user = userEvent.setup();
  setup("/repo");
  const confirm = vi.spyOn(window, "confirm").mockReturnValue(false);
  renderWithProviders(<Harness category="waiting" />, { route: "/" });
  await waitFor(() => expect(screen.getByText("reason: none")).toBeInTheDocument());
  await user.click(screen.getByRole("button", { name: "go" }));
  expect(confirm).toHaveBeenCalledOnce();
  expect(screen.queryByText("Start MOD-1 agent")).not.toBeInTheDocument();

  confirm.mockReturnValue(true);
  await user.click(screen.getByRole("button", { name: "go" }));
  expect(await screen.findByText("Start MOD-1 agent")).toBeInTheDocument();
  confirm.mockRestore();
});

function withSession(state: string) {
  server.use(
    http.get("*/api/v1/tasks/MOD-1", () =>
      HttpResponse.json({ display_id: "MOD-1", agent_sessions: [{ id: "s1", state }] }),
    ),
  );
}

test.each(["starting", "running", "requires_action", "idle"])(
  "startBlockedWhileASessionIs %s",
  async (state) => {
    setup("/repo");
    withSession(state);
    renderWithProviders(<Harness category="todo" />, { route: "/" });
    expect(
      await screen.findByText("reason: An agent is already working on this task"),
    ).toBeInTheDocument();
  },
);

test.each(["stopped", "failed", "finished"])("startAllowedWhenTheSessionIs %s", async (state) => {
  setup("/repo");
  withSession(state);
  renderWithProviders(<Harness category="todo" />, { route: "/" });
  // The task has loaded once the status and projects have; give it a beat.
  await waitFor(() => expect(screen.getByText("reason: none")).toBeInTheDocument());
  await new Promise((resolve) => setTimeout(resolve, 50));
  expect(screen.getByText("reason: none")).toBeInTheDocument();
});

test("startWaitsForTheProjectToLoad", async () => {
  const user = userEvent.setup();
  let release!: () => void;
  const gate = new Promise<void>((resolve) => {
    release = resolve;
  });
  setup("/repo");
  server.use(
    http.get("*/api/v1/projects", async () => {
      await gate;
      return HttpResponse.json([
        { id: "p", prefix: "MOD", name: "Mod", repo_path: "/repo", archived_at: null },
      ]);
    }),
  );
  renderWithProviders(<Harness category="todo" />, { route: "/" });
  expect(await screen.findByText("reason: Loading the project")).toBeInTheDocument();
  await user.click(screen.getByRole("button", { name: "go" }));
  expect(screen.queryByText("Start MOD-1 agent")).not.toBeInTheDocument();

  release();
  await waitFor(() => expect(screen.getByText("reason: none")).toBeInTheDocument());
});
