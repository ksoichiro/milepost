import { render, screen } from "@testing-library/react";
import { expect, test, vi } from "vitest";
import type { FinishCandidate } from "../../api/types";
import { CandidateList } from "./CandidateList";

function pr(n: number, over: Partial<FinishCandidate> = {}): FinishCandidate {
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

function renderList(candidates: FinishCandidate[]) {
  render(
    <CandidateList
      candidates={candidates}
      cleared={new Set()}
      disabled={false}
      onToggle={vi.fn()}
    />,
  );
}

test("showsTheAutoMergeEvaluationBelowTheExistingReason", () => {
  renderList([
    pr(1, { auto_merge: { gate: 0, reason: "Gates 1-6 pass (checks not run yet)" } }),
    pr(2, {
      mergeable: false,
      reason: "Checks are failing",
      auto_merge: { gate: 5, reason: "Mergeable: Checks are failing" },
    }),
  ]);
  expect(screen.getByText("Auto-merge: Gates 1-6 pass (checks not run yet)")).toBeInTheDocument();
  expect(screen.getByText("Checks are failing")).toBeInTheDocument();
  expect(screen.getByText("Auto-merge: Mergeable: Checks are failing")).toBeInTheDocument();
  // The evaluation leaves the checkboxes to mergeable.
  expect(screen.getByRole("checkbox", { name: /#1/ })).toBeEnabled();
  expect(screen.getByRole("checkbox", { name: /#2/ })).toBeDisabled();
});

test("showsNoAutoMergeLineWhenTheProjectHasItOff", () => {
  renderList([pr(1)]);
  expect(screen.queryByText(/Auto-merge:/)).not.toBeInTheDocument();
});
