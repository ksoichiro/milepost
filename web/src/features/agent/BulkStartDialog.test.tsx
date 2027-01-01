import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import type { components } from "../../api/schema";
import { toast } from "../../components/Toast";
import { agentJob, autoStartFixture, tasks } from "../../test/handlers";
import { renderWithProviders } from "../../test/render";
import { projectRunner, runner, serveProjectRunners, serveRunners } from "../../test/runners";
import { server } from "../../test/server";
import { BulkStartDialog } from "./BulkStartDialog";
import { selectOption } from "../../test/select";

type Schemas = components["schemas"];

const [one, two, three] = tasks as [Schemas["Task"], Schemas["Task"], Schemas["Task"]];
const status = autoStartFixture.agent_auto_start_status;
const originalMax = status.max_working;
const originalWorking = status.working;

beforeEach(() => {
  status.max_working = 5;
  status.working = 0;
});

afterEach(() => {
  status.max_working = originalMax;
  status.working = originalWorking;
  vi.restoreAllMocks();
  toast.clear();
});

function renderDialog(list: Schemas["Task"][] = [one, two, three]) {
  const onClose = vi.fn();
  const onDone = vi.fn();
  renderWithProviders(
    <BulkStartDialog
      tasks={list}
      prefix="MOD"
      repoPath="/repo/mod"
      launchTemplate="Work on {id}: {title}"
      refineLanguage="Japanese"
      onClose={onClose}
      onDone={onDone}
    />,
  );
  return { onClose, onDone };
}

function captureStarts(fail: Record<string, number> = {}) {
  const bodies: { id: string; body: Schemas["AgentStartRequest"] }[] = [];
  server.use(
    http.post("*/api/v1/tasks/:id/agent-sessions", async ({ params, request }) => {
      const id = String(params.id);
      bodies.push({ id, body: (await request.json()) as Schemas["AgentStartRequest"] });
      const code = fail[id];
      if (code !== undefined) {
        return HttpResponse.json(
          { title: "Conflict", status: code, detail: "busy" },
          { status: code },
        );
      }
      return HttpResponse.json(
        {
          session: { id: `s-${id}`, state: "running" },
          job: agentJob({ kind: "start", session_id: `s-${id}` }),
        },
        { status: 202 },
      );
    }),
  );
  return bodies;
}

async function startButton(name: RegExp) {
  const button = await screen.findByRole("button", { name });
  await waitFor(() => expect(button).toBeEnabled());
  return button;
}

test("listsTheTasksAndStartsOneAgentPerTaskWithItsOwnPrompt", async () => {
  const user = userEvent.setup();
  const bodies = captureStarts();
  const { onClose, onDone } = renderDialog();
  const list = await screen.findByRole("list", { name: "Tasks" });
  expect(within(list).getAllByRole("listitem")).toHaveLength(3);

  await user.click(await startButton(/Start 3 agents/));

  await waitFor(() => expect(onDone).toHaveBeenCalledWith([one.id, two.id, three.id]));
  expect(onClose).toHaveBeenCalled();
  expect(bodies.map((item) => item.id)).toEqual([one.display_id, two.display_id, three.display_id]);
  expect(bodies[0]?.body.prompt).toBe(`Work on ${one.display_id}: ${one.title}`);
  expect(bodies[1]?.body.prompt).toBe(`Work on ${two.display_id}: ${two.title}`);
  // No base branch: each agent starts from the default branch.
  expect(bodies[0]?.body.base_branch).toBeUndefined();
});

test("startsOnlyAsManyAsThereAreFreeSlotsAndNamesTheRest", async () => {
  status.max_working = 3;
  status.working = 1;
  const user = userEvent.setup();
  const bodies = captureStarts();
  const info = vi.spyOn(toast, "info");
  const { onDone } = renderDialog();

  expect(await screen.findByRole("status")).toHaveTextContent("2 of 3 tasks will start");
  await user.click(await startButton(/Start 2 agents/));

  await waitFor(() => expect(onDone).toHaveBeenCalledWith([one.id, two.id]));
  expect(bodies.map((item) => item.id)).toEqual([one.display_id, two.display_id]);
  expect(info).toHaveBeenCalledWith(`Not started, no free slot: ${three.display_id}`);
});

test("withNoFreeSlotNothingCanStart", async () => {
  status.max_working = 2;
  status.working = 2;
  captureStarts();
  renderDialog();

  expect(await screen.findByRole("status")).toHaveTextContent("No free slot");
  expect(screen.getByRole("button", { name: /Start 0 agents/ })).toBeDisabled();
});

test("aFailedTaskIsNamedAndTheOthersStillStart", async () => {
  const user = userEvent.setup();
  const bodies = captureStarts({ [two.display_id]: 409 });
  const error = vi.spyOn(toast, "error");
  const { onDone } = renderDialog();

  await user.click(await startButton(/Start 3 agents/));

  await waitFor(() => expect(onDone).toHaveBeenCalledWith([one.id, three.id]));
  expect(bodies).toHaveLength(3);
  expect(error).toHaveBeenCalledWith(
    expect.stringMatching(new RegExp(`^Could not start 1 of 3 tasks: ${two.display_id} \\(`)),
  );
});

test("saysHowManyTasksAreWaiting", async () => {
  captureStarts();
  renderDialog([{ ...one, status_category: "waiting" }, two]);
  expect(await screen.findByText(/1 task is waiting on someone else/)).toBeInTheDocument();
});

test("sendsTheChosenBackendChoicesToEveryTask", async () => {
  const user = userEvent.setup();
  const bodies = captureStarts();
  renderDialog([one, two]);

  await user.click(await startButton(/Start 2 agents/));

  await waitFor(() => expect(bodies).toHaveLength(2));
  expect(bodies[0]?.body.permission_mode).toBe(bodies[1]?.body.permission_mode);
  expect(bodies[0]?.body.permission_mode).toBeTruthy();
});

test("aChosenRunnerIsSentForEveryTask", async () => {
  const user = userEvent.setup();
  serveProjectRunners([projectRunner("local"), projectRunner("studio")]);
  const bodies = captureStarts();
  renderDialog([one, two]);
  await selectOption(user, await screen.findByRole("combobox", { name: "Runner" }), "studio");
  await user.click(await startButton(/^Start 2/));
  await waitFor(() => expect(bodies.map((b) => b.body.runner)).toEqual(["studio", "studio"]));
});

test("theLimitOfTheChosenRunnerCountsToo", async () => {
  const user = userEvent.setup();
  serveProjectRunners([projectRunner("local"), projectRunner("studio")]);
  serveRunners([runner("local"), runner("studio", { max_sessions: 2, working_sessions: 1 })]);
  const bodies = captureStarts();
  renderDialog();
  await startButton(/^Start 3/);
  await selectOption(user, await screen.findByRole("combobox", { name: "Runner" }), "studio");
  expect(await screen.findByRole("status")).toHaveTextContent(
    "1 of 3 tasks will start: the limit on studio is 2 agents",
  );
  await user.click(await startButton(/^Start 1 agent/));
  await waitFor(() => expect(bodies.map((b) => b.id)).toEqual([one.display_id]));
});
