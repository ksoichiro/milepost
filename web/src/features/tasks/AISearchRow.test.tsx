import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { expect, test } from "vitest";
import { aiSearchOutcome, aiSearches, savedFilters, writes } from "../../test/handlers";
import { renderApp } from "../../test/render";

const hammer = "Fix the crafting recipe for the hammer";
const ore = "Add the ore generation config";

async function search(user: ReturnType<typeof userEvent.setup>, text: string) {
  await user.click(await screen.findByRole("button", { name: "AI search" }));
  const row = screen.getByRole("region", { name: "AI search" });
  await user.type(within(row).getByLabelText("Describe the tasks to find"), text);
  await user.click(within(row).getByRole("button", { name: "Search" }));
}

test("aWholeFilterGoesToTheFilterBoxAndKeepsTheList", async () => {
  aiSearchOutcome.value = { query: "priority:P0" };
  const user = userEvent.setup();
  const { router } = renderApp("/p/MOD");

  await search(user, "urgent tasks");

  await waitFor(() =>
    expect(writes).toContainEqual({
      method: "POST",
      id: "MOD/ai-searches",
      body: { text: "urgent tasks" },
    }),
  );
  await waitFor(() =>
    expect(router.state.location.search).toMatchObject({ q: "priority:P0", ai: aiSearches[0]?.id }),
  );
  expect(await screen.findByText(/The whole condition became the filter/)).toBeInTheDocument();
});

test("aJudgedSearchListsOnlyThePicksWithTheirReasons", async () => {
  aiSearchOutcome.value = {
    judged: true,
    remainder: "about tools",
    compared: 3,
    matches: [
      {
        task_id: "01TASKMOD2",
        display_id: "MOD-2",
        title: hammer,
        reason: "The hammer is a tool.",
      },
    ],
  };
  const user = userEvent.setup();
  renderApp("/p/MOD");
  expect(await screen.findByText(ore)).toBeInTheDocument();

  await search(user, "tasks about tools");

  expect(await screen.findByText("The hammer is a tool.")).toBeInTheDocument();
  expect(screen.getByText(hammer)).toBeInTheDocument();
  expect(screen.queryByText(ore)).not.toBeInTheDocument();
  expect(screen.getByText(/1 of 3 tasks\./)).toBeInTheDocument();
  expect(screen.getByText("Judged by reading the tasks: about tools")).toBeInTheDocument();
});

test("closingTheRowShowsTheWholeListAgain", async () => {
  aiSearchOutcome.value = {
    judged: true,
    compared: 3,
    matches: [{ task_id: "01TASKMOD2", display_id: "MOD-2", title: hammer, reason: "Tool." }],
  };
  const user = userEvent.setup();
  const { router } = renderApp("/p/MOD");
  await search(user, "tools");
  await screen.findByText("Tool.");

  await user.click(screen.getByRole("button", { name: "Close AI search" }));

  await waitFor(() => expect(router.state.location.search).not.toHaveProperty("ai"));
  expect(await screen.findByText(ore)).toBeInTheDocument();
  expect(screen.queryByRole("region", { name: "AI search" })).not.toBeInTheDocument();
});

test("aFailedSearchShowsTheErrorAndCanRunAgain", async () => {
  aiSearchOutcome.value = { state: "failed", error: "refine is not configured" };
  const user = userEvent.setup();
  renderApp("/p/MOD");

  await search(user, "anything");

  expect(await screen.findByRole("alert")).toHaveTextContent("refine is not configured");
  await user.click(screen.getByRole("button", { name: "Search again" }));
  await waitFor(() => expect(aiSearches).toHaveLength(2));
});

test("savingAJudgedSearchMakesAChipThatRunsItAgain", async () => {
  aiSearchOutcome.value = {
    query: "open:true",
    judged: true,
    compared: 3,
    matches: [{ task_id: "01TASKMOD2", display_id: "MOD-2", title: hammer, reason: "Tool." }],
  };
  const user = userEvent.setup();
  const { router } = renderApp("/p/MOD");
  await search(user, "open tasks about tools");
  await screen.findByText("Tool.");

  const row = screen.getByRole("region", { name: "AI search" });
  await user.click(within(row).getByRole("button", { name: "Save" }));
  await user.type(within(row).getByLabelText("Search name"), "Tools");
  await user.click(within(row).getByRole("button", { name: "Save" }));

  await waitFor(() =>
    expect(writes).toContainEqual({
      method: "POST",
      id: "saved-filters",
      body: {
        name: "Tools",
        query: "open:true",
        text: "open tasks about tools",
        judge: true,
        search_id: aiSearches[0]?.id,
      },
    }),
  );
  expect(await within(row).findByText("Saved.")).toBeInTheDocument();
  // Pressed only for a run started from the chip.
  expect(await screen.findByRole("button", { name: "Tools" })).toHaveAttribute(
    "aria-pressed",
    "false",
  );

  await user.click(screen.getByRole("button", { name: "Close AI search" }));
  await waitFor(() => expect(router.state.location.search).not.toHaveProperty("ai"));
  await user.click(screen.getByRole("button", { name: "Tools" }));

  await waitFor(() =>
    expect(writes).toContainEqual({
      method: "POST",
      id: "MOD/ai-searches",
      body: { text: "open tasks about tools", saved_filter_id: savedFilters[0]?.id },
    }),
  );
  await waitFor(() =>
    expect(router.state.location.search).toMatchObject({ ai: aiSearches[1]?.id }),
  );
  expect(await screen.findByText("Tool.")).toBeInTheDocument();
  expect(screen.getByRole("button", { name: "Tools" })).toHaveAttribute("aria-pressed", "true");
});

test("aSavedFilterOnlySearchAppliesItsQueryLikeAnyChip", async () => {
  savedFilters.push({
    id: "01FILTER0",
    name: "Urgent",
    query: "priority:P0",
    text: "urgent tasks",
    judge: false,
    created_at: "2026-11-28T00:00:00Z",
    updated_at: "2026-11-28T00:00:00Z",
  });
  const user = userEvent.setup();
  const { router } = renderApp("/p/MOD");

  await user.click(await screen.findByRole("button", { name: "Urgent" }));

  await waitFor(() => expect(router.state.location.search).toMatchObject({ q: "priority:P0" }));
  expect(writes.some((write) => write.id === "MOD/ai-searches")).toBe(false);
});

test("aRunningSearchShowsAMovingMark", async () => {
  aiSearchOutcome.value = { state: "running", finished_at: null };
  const user = userEvent.setup();
  renderApp("/p/MOD");

  await search(user, "anything");

  const row = screen.getByRole("region", { name: "AI search" });
  const status = await within(row).findByRole("status");
  expect(status).toHaveTextContent("Searching…");
  expect(within(status).getByRole("img", { name: "Searching" })).toBeInTheDocument();
});

test("leavingTheListAndComingBackShowsTheSearchAgain", async () => {
  aiSearchOutcome.value = {
    query: "priority:P2",
    judged: true,
    compared: 3,
    matches: [{ task_id: "01TASKMOD2", display_id: "MOD-2", title: hammer, reason: "Tool." }],
  };
  const user = userEvent.setup();
  const { router } = renderApp("/p/MOD");
  await search(user, "tools");
  await screen.findByText("Tool.");
  const id = aiSearches[0]?.id;

  await router.navigate({ to: "/p/$prefix/labels", params: { prefix: "MOD" } });
  await waitFor(() => expect(screen.queryByText("Tool.")).not.toBeInTheDocument());
  await router.navigate({ to: "/p/$prefix", params: { prefix: "MOD" } });

  expect(await screen.findByText("Tool.")).toBeInTheDocument();
  expect(router.state.location.search).toMatchObject({ ai: id, q: "priority:P2" });
});

test("closingForgetsTheSearchForTheNextVisit", async () => {
  aiSearchOutcome.value = { query: "priority:P0" };
  const user = userEvent.setup();
  const { router } = renderApp("/p/MOD");
  await search(user, "urgent tasks");
  await waitFor(() => expect(router.state.location.search).toHaveProperty("ai"));

  await user.click(screen.getByRole("button", { name: "Close AI search" }));
  await waitFor(() => expect(router.state.location.search).not.toHaveProperty("ai"));
  await router.navigate({ to: "/p/$prefix/labels", params: { prefix: "MOD" } });
  await router.navigate({ to: "/p/$prefix", params: { prefix: "MOD" } });

  await screen.findByText(ore);
  expect(router.state.location.search).not.toHaveProperty("ai");
  expect(screen.queryByRole("region", { name: "AI search" })).not.toBeInTheDocument();
});

// The list stays mounted across projects, so the router sees this as staying
// on the route rather than entering it.
test("aRunningSearchComesBackAfterVisitingAnotherProject", async () => {
  aiSearchOutcome.value = { state: "running", finished_at: null };
  const user = userEvent.setup();
  const { router } = renderApp("/p/MOD");
  await search(user, "anything");
  await waitFor(() => expect(router.state.location.search).toHaveProperty("ai"));
  const id = aiSearches[0]?.id;

  await router.navigate({ to: "/p/$prefix", params: { prefix: "FUDA" } });
  await waitFor(() => expect(router.state.location.pathname).toBe("/p/FUDA"));
  expect(screen.queryByRole("region", { name: "AI search" })).not.toBeInTheDocument();
  await router.navigate({ to: "/p/$prefix", params: { prefix: "MOD" } });

  const row = await screen.findByRole("region", { name: "AI search" });
  expect(await within(row).findByRole("status")).toHaveTextContent("Searching…");
  expect(router.state.location.search).toMatchObject({ ai: id });
});

test("movingToAnotherProjectClosesAnOpenRow", async () => {
  const user = userEvent.setup();
  const { router } = renderApp("/p/MOD");
  await user.click(await screen.findByRole("button", { name: "AI search" }));
  expect(screen.getByRole("region", { name: "AI search" })).toBeInTheDocument();

  await router.navigate({ to: "/p/$prefix", params: { prefix: "FUDA" } });

  await waitFor(() => expect(router.state.location.pathname).toBe("/p/FUDA"));
  await screen.findByRole("button", { name: "AI search" });
  expect(screen.queryByRole("region", { name: "AI search" })).not.toBeInTheDocument();

  await router.navigate({ to: "/p/$prefix", params: { prefix: "MOD" } });
  await waitFor(() => expect(router.state.location.pathname).toBe("/p/MOD"));
  await screen.findByRole("button", { name: "AI search" });
  expect(screen.queryByRole("region", { name: "AI search" })).not.toBeInTheDocument();
});
