import { screen } from "@testing-library/react";
import { expect, test } from "vitest";
import type { components } from "../../api/schema";
import { tasks } from "../../test/handlers";
import { renderWithProviders } from "../../test/render";
import { Related } from "./Related";

type Schemas = components["schemas"];

const baseTask = tasks[0] as Schemas["Task"];

function detail(related: Schemas["RelatedTask"][]): Schemas["TaskDetail"] {
  return {
    ...baseTask,
    parent: { ...baseTask, id: "", display_id: "" },
    children: [],
    related,
    comments: [],
    activity: [],
    refinements: [],
    pull_requests: [],
    branches: [],
    agent_sessions: [],
    images: [],
  };
}

test("labelsEachDirectedKind", () => {
  renderWithProviders(
    <Related
      task={detail([
        { display_id: "MOD-2", title: "a", kind: "blocks" },
        { display_id: "MOD-3", title: "b", kind: "blocked_by" },
        { display_id: "MOD-4", title: "c", kind: "duplicates" },
        { display_id: "MOD-5", title: "d", kind: "duplicated_by" },
        { display_id: "MOD-6", title: "e", kind: "related" },
      ])}
    />,
  );
  for (const label of ["Blocks", "Blocked by", "Duplicates", "Duplicated by"]) {
    expect(screen.getByText(label)).toBeInTheDocument();
  }
});

test("offersToAddTheOriginalOfADuplicate", () => {
  renderWithProviders(<Related task={detail([])} />);
  expect(screen.getByRole("button", { name: "Add original" })).toBeInTheDocument();
});
