import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { expect, test } from "vitest";
import type { components } from "../../api/schema";
import { renderApp } from "../../test/render";
import { server } from "../../test/server";

type BranchGraph = components["schemas"]["BranchGraph"];
type ProjectBranch = components["schemas"]["ProjectBranch"];
type GraphCommit = components["schemas"]["GraphCommit"];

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

function commit(
  c: string,
  parents: string[],
  subject: string,
  over: Partial<GraphCommit> = {},
): GraphCommit {
  return {
    sha: sha(c),
    parents: parents.map(sha),
    subject,
    committed_at: at,
    tasks: [],
    pull_requests: [],
    ...over,
  };
}

// main merged feat; open is still a branch; gone was merged and deleted.
const graph: BranchGraph = {
  repo_path: "/repo",
  web_url: "https://github.com/o/r",
  commits: [
    commit("e", ["c"], "open work"),
    commit("d", ["c", "b"], "Merge pull request #12 from o/feat", {
      tasks: [{ display_id: "MOD-4", title: "Merged by PR", record_id: "p4" }],
      pull_requests: [{ number: 12, url: "https://github.com/o/r/pull/12" }],
    }),
    commit("b", ["a"], "feat work"),
    commit("c", ["a"], "fix: unrecorded (#7)", {
      tasks: [{ display_id: "MOD-5", title: "Merged in place", record_id: "p5" }],
    }),
    commit("a", ["9"], "base"),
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
  tags: [
    { name: "v1.0", sha: sha("b") },
    { name: "v1.0-rc", sha: sha("b") },
    { name: "old", sha: sha("zz") },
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

test("showsGitErrorsWithoutClaimingTheGraphIsEmpty", async () => {
  serve({
    commits: [],
    branches: [],
    unplaced: [],
    truncated: false,
    error: "git log failed (exit 128)",
  });
  renderApp("/p/MOD/branches?view=graph");

  expect(await screen.findByText("git log failed (exit 128)")).toBeInTheDocument();
  expect(screen.queryByText("No commits.")).not.toBeInTheDocument();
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

test("linksPullRequestNumbersAndListsCommitTasks", async () => {
  serve();
  const { router } = renderApp("/p/MOD/branches?view=graph");

  const merge = await screen.findByRole("listitem", { name: "Commit ddddddd" });
  expect(within(merge).getByRole("link", { name: "#12" })).toHaveAttribute(
    "href",
    "https://github.com/o/r/pull/12",
  );
  expect(within(merge).getByLabelText("Tasks of this commit")).toHaveTextContent(
    "MOD-4 Merged by PR",
  );
  // Not recorded in milepost: the origin's pull request page.
  const fix = screen.getByRole("listitem", { name: "Commit ccccccc" });
  expect(within(fix).getByRole("link", { name: "#7" })).toHaveAttribute(
    "href",
    "https://github.com/o/r/pull/7",
  );
  // A commit task counts for the row click.
  await userEvent.click(within(fix).getByText("Merged in place"));
  await waitFor(() => expect(router.state.location.pathname).toBe("/p/MOD/tasks/MOD-5"));
});

test("leavesPullRequestNumbersAsTextWithoutAWebUrl", async () => {
  serve({ web_url: "", commits: [commit("c", ["a"], "fix: unrecorded (#7)")] });
  renderApp("/p/MOD/branches?view=graph");

  const row = await screen.findByRole("listitem", { name: "Commit ccccccc" });
  expect(row).toHaveTextContent("fix: unrecorded (#7)");
  expect(within(row).queryByRole("link", { name: "#7" })).not.toBeInTheDocument();
});

test("loadsOlderCommitsKeepingTheShownRows", async () => {
  const limits: string[] = [];
  let release: () => void = () => {};
  const held = new Promise<void>((resolve) => {
    release = resolve;
  });
  server.use(
    http.get("*/api/v1/projects/:prefix/branches/graph", async ({ request }) => {
      const limit = new URL(request.url).searchParams.get("limit") ?? "";
      limits.push(limit);
      if (limit === "300") return HttpResponse.json(graph);
      await held;
      return HttpResponse.json({
        ...graph,
        truncated: false,
        commits: [...(graph.commits ?? []), commit("9", [], "older root")],
      });
    }),
  );
  renderApp("/p/MOD/branches?view=graph");

  await userEvent.click(await screen.findByRole("button", { name: "Load older" }));
  // The rows stay while the larger page loads.
  expect(await screen.findByRole("button", { name: "Loading…" })).toBeDisabled();
  expect(screen.getByRole("listitem", { name: "Commit eeeeeee" })).toBeInTheDocument();
  release();
  expect(await screen.findByText("older root")).toBeInTheDocument();
  expect(screen.queryByText(/Older history hidden/)).not.toBeInTheDocument();
  expect(limits).toEqual(["300", "600"]);
});

test("saysWhenTheHighlightedTipIsOlderThanTheLoadedHistory", async () => {
  serve({ branches: [...(graph.branches ?? []), label({ name: "old-tip", tip: sha("1") })] });
  renderApp("/p/MOD/branches?view=graph&branch=old-tip");

  expect(await screen.findByText(/older than the loaded history/)).toHaveTextContent(
    "Branch old-tip is older than the loaded history.",
  );
});

test("showsTagsAfterTheBranchLabelsOfTheirCommit", async () => {
  serve();
  renderApp("/p/MOD/branches?view=graph");

  const row = await screen.findByRole("listitem", { name: "Commit bbbbbbb" });
  const tags = within(row).getAllByLabelText(/^Tag /);
  expect(tags.map((t) => t.textContent)).toEqual(["⌖ v1.0", "⌖ v1.0-rc"]);
  // The branch label comes first.
  const branch = within(row).getByLabelText("Branch feat");
  expect(branch.compareDocumentPosition(tags[0] as HTMLElement)).toBe(
    Node.DOCUMENT_POSITION_FOLLOWING,
  );
  // A tag on a commit outside the graph is not drawn.
  expect(screen.queryByLabelText("Tag old")).not.toBeInTheDocument();
});

test("showsAnEmptyGraphWithoutErrors", async () => {
  serve({ commits: [], branches: [], unplaced: [], truncated: false, error: "" });
  renderApp("/p/MOD/branches?view=graph");

  expect(await screen.findByText("No commits.")).toBeInTheDocument();
});
