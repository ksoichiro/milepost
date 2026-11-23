import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import { expect, test, vi } from "vitest";
import type { components } from "../../api/schema";
import { renderWithProviders } from "../../test/render";
import { server } from "../../test/server";
import { MergeDialog } from "./MergeDialog";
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

function mergeWith(merged: string[]) {
  const bodies: unknown[] = [];
  server.use(
    http.post("*/api/v1/tasks/MOD-1/merge", async ({ request }) => {
      bodies.push(await request.json());
      return HttpResponse.json({ task: {}, merged });
    }),
  );
  return bodies;
}

function renderDialog() {
  renderWithProviders(<MergeDialog taskId="MOD-1" onClose={vi.fn()} />);
}

test("mergeSelectsMergeableAndDisablesFailingChecks", async () => {
  candidates([pr(1), pr(2, { mergeable: false, reason: "Checks failed" })]);
  renderDialog();
  expect(await screen.findByRole("checkbox", { name: /#1/ })).toBeChecked();
  const failing = screen.getByRole("checkbox", { name: /#2/ });
  expect(failing).toBeDisabled();
  expect(failing).not.toBeChecked();
  expect(screen.getByText("Checks failed")).toBeInTheDocument();
});

test("mergeSendsOnlyTheCheckedPullRequestsAndSaysTheSessionsStay", async () => {
  const user = userEvent.setup();
  candidates([pr(1), pr(2)]);
  const bodies = mergeWith(["https://github.com/o/r/pull/1"]);
  renderDialog();
  await user.click(await screen.findByRole("checkbox", { name: /#2/ }));
  await user.click(screen.getByRole("button", { name: "Merge" }));
  await waitFor(() => expect(bodies).toEqual([{ merge: ["https://github.com/o/r/pull/1"] }]));
  expect(await screen.findByRole("status")).toHaveTextContent(
    "Merged 1 pull request. The agent sessions are kept.",
  );
});

test("mergeSendsTheMergeMethodOnlyWhenChosen", async () => {
  const user = userEvent.setup();
  candidates([pr(1)]);
  const bodies = mergeWith(["https://github.com/o/r/pull/1"]);
  renderDialog();
  const select = await screen.findByRole("combobox", { name: "Merge method" });
  expect(select).toHaveAttribute("data-value", "");
  await user.click(select);
  expect(
    screen.getByRole("option", { name: /^Default\s*Currently: Merge commit$/ }),
  ).toBeInTheDocument();
  await user.keyboard("{Escape}");
  await selectOption(user, select, "squash");
  await user.click(screen.getByRole("button", { name: "Merge" }));
  await waitFor(() =>
    expect(bodies).toEqual([{ merge: ["https://github.com/o/r/pull/1"], merge_method: "squash" }]),
  );
});

test("mergeIsDisabledWithNothingSelected", async () => {
  const user = userEvent.setup();
  candidates([pr(1)]);
  renderDialog();
  await user.click(await screen.findByRole("checkbox", { name: /#1/ }));
  expect(screen.getByRole("button", { name: "Merge" })).toBeDisabled();
});

test("mergeWithNoOpenPullRequestSaysSo", async () => {
  candidates([]);
  renderDialog();
  expect(await screen.findByText(/No open pull request/)).toBeInTheDocument();
  expect(screen.getByRole("button", { name: "Merge" })).toBeDisabled();
});

test("mergeFailureListsMergedPullRequests", async () => {
  const user = userEvent.setup();
  candidates([pr(1)]);
  server.use(
    http.post("*/api/v1/tasks/MOD-1/merge", () =>
      HttpResponse.json(
        {
          title: "Bad Gateway",
          status: 502,
          detail: "merge #2 failed",
          merged: ["https://github.com/o/r/pull/1"],
        },
        { status: 502, headers: { "Content-Type": "application/problem+json" } },
      ),
    ),
  );
  renderDialog();
  await user.click(await screen.findByRole("button", { name: "Merge" }));
  const alert = await screen.findByRole("alert");
  expect(alert).toHaveTextContent("merge #2 failed");
  expect(alert).toHaveTextContent("Already merged: https://github.com/o/r/pull/1");
});

test("mergeShowsBranchCandidatesAsBranches", async () => {
  const user = userEvent.setup();
  candidates([
    pr(0, { url: "branch:feat/x", number: 0, title: "feat/x" }),
    pr(0, {
      url: "branch:feat/y",
      number: 0,
      title: "feat/y",
      mergeable: false,
      reason: "Main checkout is not on master",
    }),
  ]);
  const bodies = mergeWith(["branch:feat/x"]);
  renderDialog();
  const box = await screen.findByRole("checkbox", { name: "Branch feat/x" });
  expect(box).toBeChecked();
  expect(screen.queryByText(/#0/)).not.toBeInTheDocument();
  expect(screen.queryByRole("link")).not.toBeInTheDocument();
  expect(screen.getByText("Main checkout is not on master")).toBeInTheDocument();
  await user.click(screen.getByRole("button", { name: "Merge" }));
  await waitFor(() => expect(bodies).toEqual([{ merge: ["branch:feat/x"] }]));
  expect(await screen.findByRole("status")).toHaveTextContent("Merged 1 branch.");
});

test("partial merge failure refreshes candidates before allowing retry", async () => {
  const user = userEvent.setup();
  let release!: () => void;
  const gate = new Promise<void>((resolve) => {
    release = resolve;
  });
  let calls = 0;
  server.use(
    http.get("*/api/v1/tasks/MOD-1/finish-candidates", async () => {
      if (++calls > 1) {
        await gate;
        return HttpResponse.json({ candidates: [pr(2)] });
      }
      return HttpResponse.json({ candidates: [pr(1), pr(2)] });
    }),
  );
  const bodies: unknown[] = [];
  server.use(
    http.post("*/api/v1/tasks/MOD-1/merge", async ({ request }) => {
      bodies.push(await request.json());
      if (bodies.length === 1)
        return HttpResponse.json(
          { title: "Bad Gateway", status: 502, detail: "merge #2 failed", merged: [pr(1).url] },
          { status: 502, headers: { "Content-Type": "application/problem+json" } },
        );
      return HttpResponse.json({ task: {}, merged: [pr(2).url] });
    }),
  );
  renderDialog();
  await screen.findByRole("checkbox", { name: /#1/ });
  await user.click(screen.getByRole("button", { name: "Merge" }));
  await screen.findByText("Checking pull requests...");
  expect(screen.queryByRole("checkbox", { name: /#1/ })).not.toBeInTheDocument();
  expect(screen.getByRole("button", { name: "Merge" })).toBeDisabled();
  release();
  expect(await screen.findByRole("checkbox", { name: /#2/ })).toBeChecked();
  expect(screen.queryByRole("checkbox", { name: /#1/ })).not.toBeInTheDocument();
  await user.click(screen.getByRole("button", { name: "Merge" }));
  await waitFor(() => expect(bodies[1]).toEqual({ merge: ["https://github.com/o/r/pull/2"] }));
});

test("mergeWaitsForConfirmationOfInstructionChangesAndSendsIt", async () => {
  const user = userEvent.setup();
  candidates([pr(1, { instruction_files: ["CLAUDE.md", "plugins/x/hooks/hooks.json"] }), pr(2)]);
  const bodies = mergeWith(["https://github.com/o/r/pull/1"]);
  renderDialog();
  expect(await screen.findByRole("alert")).toHaveTextContent(
    "CLAUDE.md, plugins/x/hooks/hooks.json",
  );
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
  const merge = screen.getByRole("button", { name: "Merge" });
  expect(merge).toBeDisabled();
  await user.click(screen.getByRole("checkbox", { name: /I reviewed these changes/ }));
  expect(merge).toBeEnabled();
  await user.click(merge);
  await waitFor(() =>
    expect(bodies).toEqual([
      {
        merge: ["https://github.com/o/r/pull/1", "https://github.com/o/r/pull/2"],
        confirm_instruction_changes: true,
      },
    ]),
  );
});

test("mergeAsksNoConfirmationOnceThePullRequestWithInstructionChangesIsCleared", async () => {
  const user = userEvent.setup();
  candidates([pr(1, { instruction_files: ["AGENTS.md"] }), pr(2)]);
  renderDialog();
  await user.click(await screen.findByRole("checkbox", { name: /#1/ }));
  expect(screen.queryByRole("checkbox", { name: /I reviewed these changes/ })).toBeNull();
  expect(screen.getByRole("button", { name: "Merge" })).toBeEnabled();
});

test("mergeShowsASpinnerWhileCheckingPullRequests", async () => {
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
