import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { expect, test } from "vitest";
import type { components } from "../../api/schema";
import { renderApp } from "../../test/render";
import { server } from "../../test/server";

type BranchGraph = components["schemas"]["BranchGraph"];
type ProjectBranch = components["schemas"]["ProjectBranch"];

const sha = (c: string) => c.repeat(40);
const at = "2026-11-08T10:00:00Z";

function label(over: Partial<ProjectBranch>): ProjectBranch {
  return {
    name: "x",
    exists: true,
    tip: sha("0"),
    subject: "",
    committed_at: at,
    merge: { known: true, stage: "branch", merge_commit: "", tip: "" },
    worktree: "",
    tasks: [],
    ...over,
  };
}

// main merged feat; open is still a branch; gone was merged and deleted.
const graph: BranchGraph = {
  repo_path: "/repo",
  commits: [
    { sha: sha("e"), parents: [sha("c")], subject: "open work", committed_at: at },
    { sha: sha("d"), parents: [sha("c"), sha("b")], subject: "merge feat", committed_at: at },
    { sha: sha("b"), parents: [sha("a")], subject: "feat work", committed_at: at },
    { sha: sha("c"), parents: [sha("a")], subject: "main work", committed_at: at },
    { sha: sha("a"), parents: [sha("9")], subject: "base", committed_at: at },
  ],
  truncated: true,
  branches: [
    label({
      name: "main",
      tip: sha("d"),
      merge: { known: false, stage: "branch", merge_commit: "", tip: "" },
    }),
    label({
      name: "feat",
      tip: sha("b"),
      merge: { known: true, stage: "merged", merge_commit: sha("d"), tip: sha("b") },
      tasks: [{ display_id: "MOD-1", title: "Feature", record_id: "r1" }],
    }),
    label({
      name: "open",
      tip: sha("e"),
      tasks: [{ display_id: "MOD-2", title: "Open one", record_id: "r2" }],
    }),
    label({
      name: "gone",
      exists: false,
      tip: sha("a"),
      merge: { known: true, stage: "merged", merge_commit: "", tip: sha("a") },
    }),
  ],
  unplaced: [
    label({
      name: "ancient",
      exists: false,
      tip: "",
      tasks: [{ display_id: "MOD-3", title: "Old", record_id: "r3" }],
    }),
  ],
};

function serve(body: Partial<BranchGraph> = {}) {
  server.use(
    http.get("*/api/v1/projects/:prefix/branches/graph", () =>
      HttpResponse.json({ ...graph, ...body }),
    ),
  );
}

test("drawsCommitsWithBranchLabels", async () => {
  serve();
  renderApp("/p/MOD/branches?view=graph");

  const list = await screen.findByRole("list", { name: "Commit graph" });
  const rows = within(list).getAllByRole("listitem");
  // Five commits and the truncation note.
  expect(rows).toHaveLength(6);
  expect(rows[5]).toHaveTextContent("Older history hidden, 5 commits shown.");

  const feat = screen.getByLabelText("Branch feat");
  expect(within(feat).getByText("Merged")).toBeInTheDocument();
  expect(within(feat).getByRole("link", { name: "MOD-1" })).toHaveAttribute(
    "href",
    "/p/MOD/tasks/MOD-1",
  );
  expect(feat).toHaveTextContent("Feature");
  expect(within(screen.getByLabelText("Branch open")).getByText("Branch")).toBeInTheDocument();
  expect(screen.getByLabelText("Branch main")).toHaveTextContent(/^main$/);
  expect(screen.getByLabelText("Branch gone")).toHaveTextContent("Deleted, merged");
  // The label sits on its tip commit.
  expect(
    within(screen.getByRole("listitem", { name: "Commit bbbbbbb" })).getByLabelText("Branch feat"),
  ).toBeInTheDocument();

  expect(screen.getByText("1 deleted branch is not on the graph")).toBeInTheDocument();
  expect(screen.getByRole("link", { name: "MOD-3" })).toHaveAttribute("href", "/p/MOD/tasks/MOD-3");
  expect(screen.getByRole("link", { name: "Graph" })).toHaveAttribute("aria-current", "page");
  expect(screen.getByRole("link", { name: "List" })).not.toHaveAttribute("aria-current");
});

test("clickingARowWithATaskOpensTheTask", async () => {
  serve();
  const { router } = renderApp("/p/MOD/branches?view=graph");

  const row = await screen.findByRole("listitem", { name: "Commit eeeeeee" });
  await userEvent.click(within(row).getByText("open work"));
  await waitFor(() => expect(router.state.location.pathname).toBe("/p/MOD/tasks/MOD-2"));
});

test("highlightsTheTipOfTheBranchInTheSearch", async () => {
  serve();
  renderApp("/p/MOD/branches?view=graph&branch=feat");

  const row = await screen.findByRole("listitem", { name: "Commit bbbbbbb" });
  expect(row).toHaveAttribute("aria-current", "true");
  expect(screen.getByRole("listitem", { name: "Commit ddddddd" })).not.toHaveAttribute(
    "aria-current",
  );
});

test("saysWhenTheHighlightedBranchIsNotInTheGraph", async () => {
  serve();
  renderApp("/p/MOD/branches?view=graph&branch=ancient");

  expect(await screen.findByText(/is not in the graph/)).toHaveTextContent(
    "Branch ancient is not in the graph.",
  );
});

test("showsGitNotesAndAnEmptyGraph", async () => {
  serve({
    commits: [],
    branches: [],
    unplaced: [],
    truncated: false,
    error: "git log failed (exit 128)",
  });
  renderApp("/p/MOD/branches?view=graph");

  expect(await screen.findByText("git log failed (exit 128)")).toBeInTheDocument();
  expect(screen.getByText("No commits.")).toBeInTheDocument();
});

test("switchesBetweenListAndGraph", async () => {
  serve();
  server.use(
    http.get("*/api/v1/projects/:prefix/branches", () =>
      HttpResponse.json({ repo_path: "/repo", branches: [], next_cursor: "" }),
    ),
  );
  const { router } = renderApp("/p/MOD/branches?branch=feat");

  await userEvent.click(await screen.findByRole("link", { name: "Graph" }));
  await waitFor(() =>
    expect(router.state.location.search).toEqual({ branch: "feat", view: "graph" }),
  );
  expect(await screen.findByRole("list", { name: "Commit graph" })).toBeInTheDocument();
  await userEvent.click(screen.getByRole("link", { name: "List" }));
  await waitFor(() => expect(router.state.location.search).toEqual({ branch: "feat" }));
  expect(await screen.findByText("No branches.")).toBeInTheDocument();
});
