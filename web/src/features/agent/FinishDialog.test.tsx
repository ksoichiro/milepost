import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import { expect, test, vi } from "vitest";
import type { components } from "../../api/schema";
import { toast } from "../../components/Toast";
import { agentJob } from "../../test/handlers";
import { renderWithProviders } from "../../test/render";
import { runner } from "../../test/runners";
import { server } from "../../test/server";
import { FinishDialog } from "./FinishDialog";
import { selectOption } from "../../test/select";

type Schemas = components["schemas"];

function pr(n: number, over: Partial<Schemas["PRStatus"]> = {}): Schemas["PRStatus"] {
  return {
    url: `https://github.com/o/r/pull/${n}`,
    number: n,
    title: `Change ${n}`,
    state: "OPEN",
    mergeable: true,
    reason: "",
    instruction_files: [],
    ...over,
  };
}

function candidates(list: Schemas["PRStatus"][]) {
  server.use(
    http.get("*/api/v1/tasks/MOD-1/finish-candidates", () =>
      HttpResponse.json({ candidates: list }),
    ),
  );
}

// The server accepts the finish and answers 202 with the job.
function finishWith() {
  const bodies: unknown[] = [];
  server.use(
    http.post("*/api/v1/tasks/MOD-1/finish", async ({ request }) => {
      bodies.push(await request.json());
      return HttpResponse.json(agentJob(), { status: 202 });
    }),
  );
  return bodies;
}

function renderDialog(onClose = vi.fn()) {
  renderWithProviders(<FinishDialog taskId="MOD-1" onClose={onClose} />);
}

test("finishPreselectsSinglePR", async () => {
  const user = userEvent.setup();
  candidates([pr(1)]);
  const bodies = finishWith();
  renderDialog();
  const box = await screen.findByRole("checkbox", { name: /#1/ });
  expect(box).toBeChecked();
  await user.click(screen.getByRole("button", { name: "Merge and finish" }));
  await waitFor(() =>
    expect(bodies).toEqual([{ merge: ["https://github.com/o/r/pull/1"], status: "Done" }]),
  );
});

test("finishSendsTheMergeMethodOnlyWhenChosen", async () => {
  const user = userEvent.setup();
  candidates([pr(1)]);
  const bodies = finishWith();
  renderDialog();
  const select = await screen.findByRole("combobox", { name: "Merge method" });
  expect(select).toHaveAttribute("data-value", "");
  await selectOption(user, select, "rebase");
  await user.click(screen.getByRole("button", { name: "Merge and finish" }));
  await waitFor(() =>
    expect(bodies).toEqual([
      { merge: ["https://github.com/o/r/pull/1"], status: "Done", merge_method: "rebase" },
    ]),
  );
});

test("finishWithoutMergingHidesTheMergeMethod", async () => {
  candidates([]);
  finishWith();
  renderDialog();
  await screen.findByRole("button", { name: "Finish without merging" });
  expect(screen.queryByRole("combobox", { name: "Merge method" })).not.toBeInTheDocument();
});

test("finishSelectsAllMergeableAndDisablesFailingChecks", async () => {
  candidates([pr(1), pr(2), pr(3, { mergeable: false, reason: "Checks failed" })]);
  renderDialog();
  expect(await screen.findByRole("checkbox", { name: /#1/ })).toBeChecked();
  expect(screen.getByRole("checkbox", { name: /#2/ })).toBeChecked();
  const failing = screen.getByRole("checkbox", { name: /#3/ });
  expect(failing).toBeDisabled();
  expect(failing).not.toBeChecked();
  expect(screen.getByText("Checks failed")).toBeInTheDocument();
});

test("finishWithoutMergingWhenNone", async () => {
  const user = userEvent.setup();
  candidates([]);
  const bodies = finishWith();
  renderDialog();
  expect(await screen.findByText(/No open pull request/)).toBeInTheDocument();
  expect(screen.queryByRole("button", { name: "Merge and finish" })).not.toBeInTheDocument();
  await user.click(screen.getByRole("button", { name: "Finish without merging" }));
  await waitFor(() => expect(bodies).toEqual([{ merge: [], status: "Done" }]));
});

test("finishIsBlockedWhileAnUnmergeablePRStaysOpen", async () => {
  candidates([pr(1, { mergeable: false, reason: "Checks failed" })]);
  renderDialog();
  expect(await screen.findByText(/Merge or close every open pull request/)).toBeInTheDocument();
  expect(screen.getByRole("button", { name: "Finish without merging" })).toBeDisabled();
});

test("finishIsBlockedWhenAMergeablePRIsDeselected", async () => {
  const user = userEvent.setup();
  candidates([pr(1), pr(2)]);
  renderDialog();
  await user.click(await screen.findByRole("checkbox", { name: /#2/ }));
  expect(screen.getByText(/Merge or close every open pull request/)).toBeInTheDocument();
  expect(screen.getByRole("button", { name: "Merge and finish" })).toBeDisabled();
});

test("finishIsNotBlockedByAPRGhCouldNotCheck", async () => {
  candidates([pr(1, { state: "", mergeable: false, reason: "Could not check: boom" })]);
  renderDialog();
  const button = await screen.findByRole("button", { name: "Finish without merging" });
  await waitFor(() => expect(button).toBeEnabled());
  expect(screen.queryByText(/Merge or close every open pull request/)).not.toBeInTheDocument();
});

test("finishClosesOn202AndShowsTheToast", async () => {
  const user = userEvent.setup();
  const info = vi.spyOn(toast, "info");
  const onClose = vi.fn();
  candidates([]);
  finishWith();
  renderDialog(onClose);
  await user.click(await screen.findByRole("button", { name: "Finish without merging" }));
  await waitFor(() => expect(onClose).toHaveBeenCalled());
  expect(info).toHaveBeenCalledWith("Finishing MOD-1 in the background");
});

test("finishKeepsOpenAndShowsTheErrorOn422", async () => {
  const user = userEvent.setup();
  const onClose = vi.fn();
  candidates([pr(1)]);
  server.use(
    http.post("*/api/v1/tasks/MOD-1/finish", () =>
      HttpResponse.json(
        { title: "Unprocessable Entity", status: 422, detail: "PR #1 is not mergeable" },
        { status: 422, headers: { "Content-Type": "application/problem+json" } },
      ),
    ),
  );
  renderDialog(onClose);
  await user.click(await screen.findByRole("button", { name: "Merge and finish" }));
  expect(await screen.findByRole("alert")).toHaveTextContent("PR #1 is not mergeable");
  expect(onClose).not.toHaveBeenCalled();
});

test("finishStillOffersActionsWhenAPRCouldNotBeChecked", async () => {
  const user = userEvent.setup();
  candidates([
    pr(1, { title: "", state: "", mergeable: false, reason: "Could not check: gh: HTTP 502" }),
  ]);
  const bodies = finishWith();
  renderDialog();
  expect(await screen.findByText("Could not check: gh: HTTP 502")).toBeInTheDocument();
  expect(screen.getByRole("checkbox", { name: /#1/ })).toBeDisabled();
  await user.click(screen.getByRole("button", { name: "Finish without merging" }));
  await waitFor(() => expect(bodies).toEqual([{ merge: [], status: "Done" }]));
});

test("finishMoveToSelectDefaultsToFirstDoneStatus", async () => {
  const user = userEvent.setup();
  candidates([]);
  finishWith();
  renderDialog();
  const select = await screen.findByRole("combobox", { name: "Move task to" });
  await waitFor(() => expect(select).toHaveAttribute("data-value", "Done"));
  await user.click(select);
  expect(
    within(await screen.findByRole("listbox"))
      .getAllByRole("option")
      .map((o) => o.textContent),
  ).toEqual(["Backlog", "Todo", "In Progress", "Done", "Canceled"]);
});

test("finishSendsTheChosenStatus", async () => {
  const user = userEvent.setup();
  candidates([]);
  const bodies = finishWith();
  renderDialog();
  const select = await screen.findByRole("combobox", { name: "Move task to" });
  await waitFor(() => expect(select).toHaveAttribute("data-value", "Done"));
  await selectOption(user, select, "In Progress");
  await user.click(screen.getByRole("button", { name: "Finish without merging" }));
  await waitFor(() => expect(bodies).toEqual([{ merge: [], status: "In Progress" }]));
});

test("finishWaitsForConfirmationOfInstructionChangesAndSendsIt", async () => {
  const user = userEvent.setup();
  candidates([pr(1, { instruction_files: ["CLAUDE.md"] })]);
  const bodies = finishWith();
  renderWithProviders(<FinishDialog taskId="MOD-1" onClose={vi.fn()} />);
  expect(await screen.findByRole("alert")).toHaveTextContent("CLAUDE.md");
  for (const warning of [
    screen.getByText("Changes agent instructions"),
    screen.getByRole("alert"),
  ]) {
    expect(warning.className).toMatch(/warning/);
    expect(warning.querySelector("svg.lucide-triangle-alert")).toHaveAttribute(
      "aria-hidden",
      "true",
    );
  }
  const finish = screen.getByRole("button", { name: "Merge and finish" });
  expect(finish).toBeDisabled();
  await user.click(screen.getByRole("checkbox", { name: /I reviewed these changes/ }));
  await waitFor(() => expect(finish).toBeEnabled());
  await user.click(finish);
  await waitFor(() =>
    expect(bodies).toContainEqual(
      expect.objectContaining({
        merge: ["https://github.com/o/r/pull/1"],
        confirm_instruction_changes: true,
      }),
    ),
  );
});

test("finishShowsASpinnerWhileCheckingPullRequests", async () => {
  let release!: () => void;
  const gate = new Promise<void>((resolve) => {
    release = resolve;
  });
  server.use(
    http.get("*/api/v1/tasks/MOD-1/finish-candidates", async () => {
      await gate;
      return HttpResponse.json({ candidates: [pr(1)] });
    }),
  );
  renderDialog();
  expect(await screen.findByText("Checking pull requests...")).toBeInTheDocument();
  expect(screen.getByTestId("candidates-spinner")).toBeInTheDocument();
  release();
  await screen.findByRole("checkbox", { name: /#1/ });
  expect(screen.queryByTestId("candidates-spinner")).not.toBeInTheDocument();
});

test("finishOnAnOfflineRunnerWarnsThatUnpushedCommitsStayThere", async () => {
  candidates([]);
  server.use(
    http.get("*/api/v1/runners", () =>
      HttpResponse.json([
        runner("studio", { online: false, status: "offline" }),
        runner("laptop", { online: false, status: "offline" }),
      ]),
    ),
  );
  renderWithProviders(
    <FinishDialog
      taskId="MOD-1"
      sessions={[
        { runner_id: "id-studio", state: "idle" },
        { runner_id: "id-laptop", state: "finished" },
      ]}
      onClose={vi.fn()}
    />,
  );
  expect(
    await screen.findByText(/^studio is offline\. Commits that were not pushed stay/),
  ).toBeInTheDocument();
});

test("finishOnThisServerSaysNothingAboutRunners", async () => {
  candidates([pr(1)]);
  renderWithProviders(
    <FinishDialog
      taskId="MOD-1"
      sessions={[{ runner_id: "local", state: "idle" }]}
      onClose={vi.fn()}
    />,
  );
  await screen.findByRole("checkbox", { name: /#1/ });
  expect(screen.queryByText(/is offline/)).toBeNull();
});
