import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { expect, test, vi } from "vitest";
import { toast } from "../../components/Toast";
import { markNetworkError, markNetworkOk } from "../../lib/online";
import { setPreferences } from "../../lib/preferences";
import { refinement } from "../refine/fixtures";
import { agentJob, failWith500, projects, seedLabels, tasks, writes } from "../../test/handlers";
import { renderApp } from "../../test/render";
import { server } from "../../test/server";

async function openDetail(route = "/p/MOD/tasks/MOD-1") {
  const app = renderApp(route);
  const detail = await screen.findByRole("region", { name: /^Task [A-Z]+-\d+$/ });
  // The pane shows the title once the task has loaded.
  await within(detail).findByRole("textbox", { name: "Task title" });
  return { ...app, detail };
}

// The list rows are options too, so the picker's own are looked up inside it.
function pickerOption(name: RegExp) {
  return within(screen.getByRole("listbox", { name: "Results" })).findByRole("option", { name });
}

test("copyIdWritesDisplayId", async () => {
  const user = userEvent.setup();
  const writeText = vi.spyOn(navigator.clipboard, "writeText");
  await openDetail();

  await user.keyboard("y");

  await waitFor(() => expect(writeText).toHaveBeenCalledWith("MOD-1"));
  expect(await screen.findByText("Copied")).toBeInTheDocument();
});

test("yCopiesTheOpenedTaskEvenWhenTheListHidesIt", async () => {
  const user = userEvent.setup();
  const writeText = vi.spyOn(navigator.clipboard, "writeText");
  // MOD-4 is Done and "show finished" is off, so the list does not contain it.
  await openDetail("/p/MOD/tasks/MOD-4");

  await user.keyboard("y");

  await waitFor(() => expect(writeText).toHaveBeenCalledWith("MOD-4"));
});

test("copyLaunchTextUsesTemplate", async () => {
  const user = userEvent.setup();
  const writeText = vi.spyOn(navigator.clipboard, "writeText");
  setPreferences({ launchTemplate: "Do {id}: {title} at {url}" });
  await openDetail();

  await user.keyboard("{Shift>}y{/Shift}");

  await waitFor(() =>
    expect(writeText).toHaveBeenCalledWith(
      `Do MOD-1: Add the ore generation config at ${location.origin}/p/MOD/tasks/MOD-1`,
    ),
  );
});

test("headerButtonsCopyToo", async () => {
  const user = userEvent.setup();
  const writeText = vi.spyOn(navigator.clipboard, "writeText");
  const { detail } = await openDetail();

  await user.click(within(detail).getByRole("button", { name: "Copy ID" }));
  await user.click(within(detail).getByRole("button", { name: "Copy launch text" }));

  await waitFor(() => expect(writeText).toHaveBeenCalledTimes(2));
  expect(writeText).toHaveBeenNthCalledWith(1, "MOD-1");
  expect(writeText).toHaveBeenNthCalledWith(2, "MOD-1 をやって");
});

test("escapeClosesToListKeepingSearch", async () => {
  const user = userEvent.setup();
  const { router } = await openDetail("/p/MOD/tasks/MOD-1?group=status");

  await user.keyboard("{Escape}");

  await waitFor(() => expect(router.state.location.pathname).toBe("/p/MOD"));
  expect(router.state.location.search).toMatchObject({ group: "status" });
  // The router state changes before React commits the outlet removal, so the
  // pane can still be in the DOM for a tick on a slow machine (seen on CI).
  await waitFor(() =>
    expect(screen.queryByRole("region", { name: /^Task [A-Z]+-\d+$/ })).toBeNull(),
  );
});

test("closeButtonClosesToListKeepingSearch", async () => {
  const user = userEvent.setup();
  const { router, detail } = await openDetail("/p/MOD/tasks/MOD-1?group=status");

  await user.click(within(detail).getByRole("button", { name: "Close" }));

  await waitFor(() => expect(router.state.location.pathname).toBe("/p/MOD"));
  expect(router.state.location.search).toMatchObject({ group: "status" });
});

test("jMovesTheDetailToTheNextTask", async () => {
  const user = userEvent.setup();
  const { router } = await openDetail();

  await user.keyboard("j");

  await waitFor(() => expect(router.state.location.pathname).toBe("/p/MOD/tasks/MOD-2"));
});

test("cmdEnterPostsComment", async () => {
  const user = userEvent.setup();
  const { detail } = await openDetail();
  const box = within(detail).getByRole("textbox", { name: "Comment" });

  await user.type(box, "Looks good");
  await user.keyboard("{Control>}{Enter}{/Control}");

  await waitFor(() =>
    expect(writes).toContainEqual({
      method: "POST",
      id: "MOD-1/comments",
      body: { body: "Looks good" },
    }),
  );
  await waitFor(() => expect(box).toHaveValue(""));
  expect(await within(detail).findByText("Looks good")).toBeInTheDocument();
});

test("childClickNavigates", async () => {
  const user = userEvent.setup();
  const second = tasks[1];
  const first = tasks[0];
  if (!first || !second) throw new Error("no fixtures");
  second.parent_id = first.id;
  second.parent_display_id = first.display_id;
  const { router, detail } = await openDetail();

  const children = within(within(detail).getByRole("region", { name: "Children" }));
  await user.click(await children.findByRole("button", { name: /Fix the crafting recipe/ }));

  await waitFor(() => expect(router.state.location.pathname).toBe("/p/MOD/tasks/MOD-2"));
});

test("addChildCreatesUnderThisTaskAndOpensIt", async () => {
  const user = userEvent.setup();
  const { router, detail } = await openDetail();

  await user.click(within(detail).getByRole("button", { name: "Add child" }));
  await user.type(screen.getByRole("textbox", { name: "New task in Children" }), "Sub task{Enter}");

  await waitFor(() =>
    expect(writes).toContainEqual({
      method: "POST",
      id: "MOD",
      body: { title: "Sub task", parent: "MOD-1" },
    }),
  );
  await waitFor(() => expect(router.state.location.pathname).toBe("/p/MOD/tasks/MOD-5"));
});

test("bodyEditIsSavedAfterTheDebounce", async () => {
  const user = userEvent.setup();
  const { detail } = await openDetail();

  const body = within(detail).getByRole("textbox", { name: "Body" });
  await user.clear(body);
  await user.type(body, "Rewritten");
  expect(writes).toEqual([]);

  await waitFor(
    () => expect(writes).toEqual([{ method: "PATCH", id: "MOD-1", body: { body: "Rewritten" } }]),
    {
      timeout: 3000,
    },
  );
  expect(await within(detail).findByText("Saved")).toBeInTheDocument();
});

test("emptyingTheBodySendsClearBody", async () => {
  const user = userEvent.setup();
  const { detail } = await openDetail();

  await user.clear(within(detail).getByRole("textbox", { name: "Body" }));

  await waitFor(
    () => expect(writes).toEqual([{ method: "PATCH", id: "MOD-1", body: { clear_body: true } }]),
    {
      timeout: 3000,
    },
  );
});

test("closingFlushesAPendingBodyEdit", async () => {
  const user = userEvent.setup();
  const { detail } = await openDetail();
  await user.type(within(detail).getByRole("textbox", { name: "Body" }), " more");

  await user.click(within(detail).getByRole("button", { name: "Close" }));

  // Well inside the 800 ms debounce: the unmount sent it.
  await waitFor(() => expect(writes).toHaveLength(1), { timeout: 500 });
  expect(writes[0]).toMatchObject({ method: "PATCH", id: "MOD-1" });
});

test("titleEditIsSavedAndEmptyTitleIsNot", async () => {
  const user = userEvent.setup();
  const { detail } = await openDetail();
  const title = within(detail).getByRole("textbox", { name: "Task title" });

  await user.clear(title);
  await user.tab();
  expect(title).toHaveValue("Add the ore generation config");
  expect(writes).toEqual([]);

  await user.clear(title);
  await user.type(title, "Better title");
  await user.tab();

  await waitFor(() =>
    expect(writes).toEqual([{ method: "PATCH", id: "MOD-1", body: { title: "Better title" } }]),
  );
});

test("enterThatConfirmsAnImeConversionKeepsTheTitleFocused", async () => {
  const user = userEvent.setup();
  const { detail } = await openDetail();
  const title = within(detail).getByRole("textbox", { name: "Task title" });

  await user.type(title, "日本語");
  fireEvent.keyDown(title, { key: "Enter", isComposing: true });

  expect(title).toHaveFocus();

  await user.keyboard("{Enter}");
  expect(title).not.toHaveFocus();
  await waitFor(() =>
    expect(writes).toEqual([
      { method: "PATCH", id: "MOD-1", body: { title: "Add the ore generation config日本語" } },
    ]),
  );
});

test("statusSelectorPatchesStatus", async () => {
  const user = userEvent.setup();
  const { detail } = await openDetail();

  await user.click(within(detail).getByRole("button", { name: "Status: In Progress" }));
  await user.click(await screen.findByRole("option", { name: "Done" }));

  await waitFor(() =>
    expect(writes).toEqual([{ method: "PATCH", id: "MOD-1", body: { status: "Done" } }]),
  );
});

// The chip carries the list's status dot, so the category reads by color.
test("statusSelectorShowsTheCategoryDot", async () => {
  const user = userEvent.setup();
  const { detail } = await openDetail();
  const chip = () => within(detail).getByRole("button", { name: /^Status:/ });

  expect(within(chip()).getByTitle("In Progress")).toHaveAttribute("data-category", "in_progress");

  await user.click(chip());
  await user.click(await screen.findByRole("option", { name: "Done" }));

  await waitFor(() =>
    expect(within(chip()).getByTitle("Done")).toHaveAttribute("data-category", "done"),
  );
});

// With finished hidden, Done drops MOD-1 from the list while its detail is
// open: the detail must keep showing it, and the list selection moves on.
test("markingTheOpenTaskDoneKeepsTheDetailAndMovesTheSelection", async () => {
  const user = userEvent.setup();
  const { router, detail } = await openDetail();
  const list = screen.getByRole("listbox", { name: "Tasks" });
  const selected = () =>
    within(list)
      .getAllByRole("option")
      .filter((candidate) => candidate.getAttribute("aria-selected") === "true")
      .map((candidate) => candidate.firstElementChild?.textContent);
  await waitFor(() => expect(selected()).toEqual(["MOD-1"]));

  await user.click(within(detail).getByRole("button", { name: "Status: In Progress" }));
  await user.click(await screen.findByRole("option", { name: "Done" }));

  await waitFor(() => expect(within(list).queryByText("MOD-1")).toBeNull());
  expect(selected()).toEqual(["MOD-2"]);
  expect(router.state.location.pathname).toBe("/p/MOD/tasks/MOD-1");
  const shown = screen.getByRole("region", { name: "Task MOD-1" });
  expect(within(shown).getByRole("textbox", { name: "Task title" })).toHaveValue(
    "Add the ore generation config",
  );
  expect(within(shown).getByRole("button", { name: "Status: Done" })).toBeInTheDocument();
  expect(within(shown).queryByText(/Could not load/)).toBeNull();
});

test("parentPickerSetsAndClearsParent", async () => {
  const user = userEvent.setup();
  const { detail } = await openDetail("/p/MOD/tasks/MOD-2");

  await user.click(within(detail).getByRole("button", { name: "Parent: none" }));
  await user.type(screen.getByRole("combobox", { name: "Search tasks" }), "ore");
  await user.click(await pickerOption(/MOD-1.*ore generation/));

  await waitFor(() =>
    expect(writes).toEqual([{ method: "PATCH", id: "MOD-2", body: { parent: "MOD-1" } }]),
  );

  await user.click(await within(detail).findByRole("button", { name: "Parent: MOD-1" }));
  await user.click(screen.getByRole("button", { name: "None" }));

  await waitFor(() =>
    expect(writes[1]).toEqual({ method: "PATCH", id: "MOD-2", body: { clear_parent: true } }),
  );
});

test("relatedCanBeLinkedAndUnlinked", async () => {
  const user = userEvent.setup();
  const { detail } = await openDetail();
  const related = within(within(detail).getByRole("region", { name: "Related" }));

  await user.click(related.getByRole("button", { name: "Add related" }));
  await user.type(screen.getByRole("combobox", { name: "Search tasks" }), "hammer");
  await user.click(await pickerOption(/MOD-2.*hammer/));

  await waitFor(() =>
    expect(writes).toContainEqual({
      method: "POST",
      id: "MOD-1/relations",
      body: { other: "MOD-2" },
    }),
  );
  expect(await related.findByText("MOD-2")).toBeInTheDocument();
  expect(related.getByText("Fix the crafting recipe for the hammer")).toBeInTheDocument();

  expect(related.getByRole("button", { name: "Unlink MOD-2" })).toHaveAttribute(
    "title",
    "Unlink MOD-2",
  );
  await user.click(related.getByRole("button", { name: "Unlink MOD-2" }));

  await waitFor(() =>
    expect(writes).toContainEqual({ method: "DELETE", id: "MOD-1/relations/MOD-2", body: null }),
  );
  await waitFor(() => expect(related.queryByText("MOD-2")).toBeNull());
});

test("selectorsAreDisabledWhenOffline", async () => {
  const { detail } = await openDetail();
  const chip = within(detail).getByRole("button", { name: /^Status:/ });
  expect(chip).toBeEnabled();

  markNetworkError();
  try {
    await waitFor(() => expect(chip).toBeDisabled());
    expect(chip).toHaveAttribute("title", "offline");
    for (const name of [/^Priority:/, /^Type:/, /^Milestone:/, /^Parent:/]) {
      expect(within(detail).getByRole("button", { name })).toBeDisabled();
    }
  } finally {
    markNetworkOk();
  }
});

test("escapeInTheCommentBoxKeepsTheDraftAndTheDetail", async () => {
  const user = userEvent.setup();
  const { router, detail } = await openDetail();
  const box = within(detail).getByRole("textbox", { name: "Comment" });

  await user.type(box, "Half a thought");
  await user.keyboard("{Escape}");

  expect(router.state.location.pathname).toBe("/p/MOD/tasks/MOD-1");
  expect(box).toHaveValue("Half a thought");
  expect(box).not.toHaveFocus();
});

test("escapeInTheDescriptionLeavesTheFieldWithoutClosing", async () => {
  const user = userEvent.setup();
  const { router, detail } = await openDetail();
  const body = within(detail).getByRole("textbox", { name: "Body" });

  await user.type(body, " more");
  await user.keyboard("{Escape}");

  expect(router.state.location.pathname).toBe("/p/MOD/tasks/MOD-1");
  expect(body).not.toHaveFocus();
  expect((body as HTMLTextAreaElement).value).toMatch(/ more$/);

  // A second Escape, now outside the field, closes the detail.
  await user.keyboard("{Escape}");
  await waitFor(() => expect(router.state.location.pathname).toBe("/p/MOD"));
});

test("escapeInTheTitleRevertsTheDraftWithoutClosing", async () => {
  const user = userEvent.setup();
  const { router, detail } = await openDetail();
  const title = within(detail).getByRole("textbox", { name: "Task title" });

  await user.type(title, " (draft)");
  await user.keyboard("{Escape}");

  expect(router.state.location.pathname).toBe("/p/MOD/tasks/MOD-1");
  expect(title).toHaveValue("Add the ore generation config");
  expect(title).not.toHaveFocus();
  // Past the debounce: the reverted draft is never sent.
  await new Promise((resolve) => setTimeout(resolve, 1000));
  expect(writes).toEqual([]);
});

// A toast's Retry replays the text it failed with; clicked after newer text
// was saved, it would overwrite that. The mounted editor shows its own
// failure and retries the current text instead.
test("bodySaveFailureShowsNoToastWhileMounted", async () => {
  const toastError = vi.spyOn(toast, "error");
  try {
    server.use(failWith500("patch", "*/api/v1/tasks/:id"));
    const user = userEvent.setup();
    const { detail, unmount } = await openDetail();

    await user.type(within(detail).getByRole("textbox", { name: "Body" }), " more");

    expect(await within(detail).findByText("Save failed", {}, { timeout: 3000 })).toBeVisible();
    expect(toastError).not.toHaveBeenCalled();

    // Unmounting flushes the unsaved text, which fails and is toasted; wait
    // for it here so it does not land in the next test.
    unmount();
    await waitFor(() => expect(toastError).toHaveBeenCalledTimes(1));
  } finally {
    toastError.mockRestore();
  }
});

test("titleSaveFailureToastsWithoutRetryWhileMounted", async () => {
  const toastError = vi.spyOn(toast, "error");
  try {
    server.use(failWith500("patch", "*/api/v1/tasks/:id"));
    const user = userEvent.setup();
    const { detail } = await openDetail();
    const title = within(detail).getByRole("textbox", { name: "Task title" });

    await user.type(title, "!");
    await user.tab();

    await waitFor(() => expect(toastError).toHaveBeenCalledTimes(1));
    expect(toastError).toHaveBeenCalledWith("database is locked");
  } finally {
    toastError.mockRestore();
  }
});

test("aFailedFlushOnCloseToastsWithRetry", async () => {
  const toastError = vi.spyOn(toast, "error");
  try {
    server.use(failWith500("patch", "*/api/v1/tasks/:id", { once: true }));
    const user = userEvent.setup();
    const { detail } = await openDetail();
    await user.type(within(detail).getByRole("textbox", { name: "Body" }), " more");

    await user.click(within(detail).getByRole("button", { name: "Close" }));

    // The editor is gone, so the toast holds the only copy of the text.
    await waitFor(() => expect(toastError).toHaveBeenCalledTimes(1));
    expect(toastError).toHaveBeenCalledWith("database is locked", {
      retry: expect.any(Function),
    });
    const retry = (toastError.mock.calls[0]?.[1] as { retry: () => void }).retry;
    retry();
    await waitFor(() =>
      expect(writes).toContainEqual({
        method: "PATCH",
        id: "MOD-1",
        body: { body: expect.stringMatching(/ more$/) },
      }),
    );
  } finally {
    toastError.mockRestore();
  }
});

function startable() {
  (projects[0] as { repo_path: string | null }).repo_path = "/src/mod";
  server.use(http.get("*/api/v1/paseo/providers", () => HttpResponse.json([])));
}

test("startButtonOpensDialog", async () => {
  const user = userEvent.setup();
  startable();
  const { detail } = await openDetail();

  await user.click(await within(detail).findByRole("button", { name: "Start in Paseo" }));

  expect(await screen.findByRole("dialog", { name: "Start MOD-1 in Paseo" })).toBeInTheDocument();
});

test("jDoesNotNavigateWhileAStartIsPending", async () => {
  const user = userEvent.setup();
  startable();
  server.use(
    http.get("*/api/v1/paseo/providers", () =>
      HttpResponse.json([
        {
          id: "claude",
          label: "Claude",
          default_mode: "auto",
          models: [{ id: "opus", label: "Opus", thinking: null, default_thinking: "" }],
        },
      ]),
    ),
  );
  let release: () => void = () => {};
  const gate = new Promise<void>((resolve) => {
    release = resolve;
  });
  let requests = 0;
  server.use(
    http.post("*/api/v1/tasks/MOD-1/paseo-start", async () => {
      requests += 1;
      await gate;
      return HttpResponse.json({ agent_id: "abc", task: tasks[0] });
    }),
  );
  const { router, detail } = await openDetail();
  await user.click(await within(detail).findByRole("button", { name: "Start in Paseo" }));
  const start = await screen.findByRole("button", { name: "Start" });
  await waitFor(() => expect(start).toBeEnabled());
  await user.click(start);
  await waitFor(() => expect(requests).toBe(1));

  // The focused button is disabled while pending; keys must not reach the list.
  await user.keyboard("j");
  expect(router.state.location.pathname).toBe("/p/MOD/tasks/MOD-1");

  release();
  expect(await screen.findByText("abc")).toBeInTheDocument();
  expect(router.state.location.pathname).toBe("/p/MOD/tasks/MOD-1");
});

test("startButtonHiddenWithoutRepoPath", async () => {
  server.use(http.get("*/api/v1/paseo/providers", () => HttpResponse.json([])));
  const { detail } = await openDetail();

  // Refine shows up in the same header, so the header has rendered.
  await within(detail).findByRole("button", { name: "Refine" });
  expect(within(detail).queryByRole("button", { name: "Start in Paseo" })).not.toBeInTheDocument();
});

test("startButtonHiddenForDoneTask", async () => {
  startable();
  const { detail } = await openDetail("/p/MOD/tasks/MOD-4");

  await within(detail).findByRole("button", { name: "Refine" });
  expect(within(detail).queryByRole("button", { name: "Start in Paseo" })).not.toBeInTheDocument();
});

test("shiftSOpensDialog", async () => {
  const user = userEvent.setup();
  startable();
  await openDetail();
  await screen.findByRole("button", { name: "Start in Paseo" });

  await user.keyboard("{Shift>}S{/Shift}");

  expect(await screen.findByRole("dialog", { name: "Start MOD-1 in Paseo" })).toBeInTheDocument();
});

test("shiftSToastsTheReasonWhenBlocked", async () => {
  const user = userEvent.setup();
  const info = vi.spyOn(toast, "info");
  await openDetail();

  await user.keyboard("{Shift>}S{/Shift}");

  expect(info).toHaveBeenCalledWith("Set the repository path in project settings");
});

function withSessions(count: number, agentState: string | null = "working") {
  server.use(
    http.get("*/api/v1/tasks/MOD-1", () => {
      const base = tasks[0] as (typeof tasks)[number];
      return HttpResponse.json({
        ...base,
        parent: { ...base, id: "", display_id: "" },
        children: [],
        related: [],
        comments: [],
        activity: [],
        refinements: [],
        pull_requests: [],
        agent_state: count > 0 ? agentState : null,
        agent_sessions: Array.from({ length: count }, (_, i) => ({
          id: `01SESSION${i}`,
          task_id: base.id,
          state: "running",
          state_detail: "",
          actor: "claude-code",
          base_commit: "",
          branch: "",
          claude_session_id: "",
          created_at: "2026-10-24T10:00:00.000000000Z",
          updated_at: "2026-10-24T10:00:00.000000000Z",
          effort: "",
          finished_at: null,
          host_pid: 0,
          host_seen_at: null,
          model: "",
          permission_mode: "",
          preview_url: null,
          worktree_path: "",
        })),
      });
    }),
  );
}

test("agentTabHiddenWithoutSessions", async () => {
  const user = userEvent.setup();
  const { detail } = await openDetail();

  expect(within(detail).getByRole("tab", { name: "Detail" })).toBeInTheDocument();
  expect(within(detail).getByRole("tab", { name: "Ask" })).toBeInTheDocument();
  expect(within(detail).queryByRole("tab", { name: "Agent" })).not.toBeInTheDocument();
  await user.keyboard("a");
  expect(within(detail).queryByRole("region", { name: "Agent" })).not.toBeInTheDocument();
});

test("qSwitchesToAskAndBack", async () => {
  const user = userEvent.setup();
  const { detail, router } = await openDetail();

  await user.keyboard("q");
  await waitFor(() =>
    expect(within(detail).getByRole("tab", { name: "Ask" })).toHaveAttribute(
      "aria-selected",
      "true",
    ),
  );
  expect(await within(detail).findByRole("region", { name: "Ask" })).toBeInTheDocument();
  expect(router.state.location.search).toMatchObject({ tab: "ask" });

  await user.keyboard("q");
  await waitFor(() =>
    expect(within(detail).getByRole("tab", { name: "Detail" })).toHaveAttribute(
      "aria-selected",
      "true",
    ),
  );
});

test("qIsIgnoredInInputs", async () => {
  const user = userEvent.setup();
  const { detail, router } = await openDetail();

  await user.type(within(detail).getByRole("textbox", { name: "Comment" }), "q");

  expect(router.state.location.search).not.toHaveProperty("tab");
  expect(within(detail).queryByRole("region", { name: "Ask" })).not.toBeInTheDocument();
});

test("askTabSurvivesReload", async () => {
  const { detail, router } = await openDetail("/p/MOD/tasks/MOD-1?tab=ask");

  expect(await within(detail).findByRole("region", { name: "Ask" })).toBeInTheDocument();
  expect(router.state.location.search).toMatchObject({ tab: "ask" });
});

test("aSwitchesTabs", async () => {
  const user = userEvent.setup();
  withSessions(1, null);
  const { detail, router } = await openDetail();
  const detailTab = await within(detail).findByRole("tab", { name: "Detail" });
  expect(detailTab).toHaveAttribute("aria-selected", "true");

  await user.keyboard("a");
  await waitFor(() =>
    expect(within(detail).getByRole("tab", { name: "Agent" })).toHaveAttribute(
      "aria-selected",
      "true",
    ),
  );
  expect(within(detail).getByRole("region", { name: "Agent" })).toBeInTheDocument();
  expect(router.state.location.search).toMatchObject({ tab: "agent" });

  await user.keyboard("a");
  await waitFor(() => expect(detailTab).toHaveAttribute("aria-selected", "true"));
  expect(router.state.location.search).toMatchObject({ tab: "detail" });
});

test("opensOnAgentWhileAnAgentWorks", async () => {
  withSessions(1, "your_turn");
  const { detail, router } = await openDetail();

  expect(await within(detail).findByRole("region", { name: "Agent" })).toBeInTheDocument();
  expect(within(detail).getByRole("tab", { name: "Agent" })).toHaveAttribute(
    "aria-selected",
    "true",
  );
  expect(router.state.location.search).not.toHaveProperty("tab");
});

test("explicitDetailTabWinsWhileAnAgentWorks", async () => {
  withSessions(1);
  const { detail } = await openDetail("/p/MOD/tasks/MOD-1?tab=detail");

  expect(await within(detail).findByRole("tab", { name: "Detail" })).toHaveAttribute(
    "aria-selected",
    "true",
  );
  expect(within(detail).queryByRole("region", { name: "Agent" })).not.toBeInTheDocument();
});

test("tabIsInUrl", async () => {
  withSessions(2);
  const { detail } = await openDetail("/p/MOD/tasks/MOD-1?tab=agent");

  expect(await within(detail).findByRole("region", { name: "Agent" })).toBeInTheDocument();
  expect(within(detail).getByRole("tab", { name: "Agent" })).toHaveAttribute(
    "aria-selected",
    "true",
  );
});

test("aIgnoredInInputs", async () => {
  const user = userEvent.setup();
  withSessions(1, null);
  const { detail } = await openDetail();
  await within(detail).findByRole("tab", { name: "Detail" });

  await user.click(within(detail).getByRole("textbox", { name: "Task title" }));
  await user.keyboard("a");

  expect(within(detail).getByRole("tab", { name: "Detail" })).toHaveAttribute(
    "aria-selected",
    "true",
  );
});

test("agentTabWithoutSessionsFallsBackToDetail", async () => {
  const { detail, router } = await openDetail("/p/MOD/tasks/MOD-1?tab=agent");

  await waitFor(() => expect(router.state.location.search).not.toHaveProperty("tab"));
  expect(within(detail).queryByRole("region", { name: "Agent" })).not.toBeInTheDocument();
  expect(within(detail).getByRole("tab", { name: "Detail" })).toHaveAttribute(
    "aria-selected",
    "true",
  );
});

test("startAgentButtonIsDisabledWhileAnAgentWorks", async () => {
  const user = userEvent.setup();
  const info = vi.spyOn(toast, "info");
  startable();
  withSessions(1);
  const { detail } = await openDetail();

  const button = await within(detail).findByRole("button", { name: "Start agent" });
  await waitFor(() => expect(button).toBeDisabled());
  expect(button).toHaveAttribute("title", "An agent is already working on this task");

  await user.keyboard("{Shift>}A{/Shift}");
  expect(info).toHaveBeenCalledWith("An agent is already working on this task");
});

test("startAgentIsDisabledWithTheFinishTitleWhileAJobRuns", async () => {
  const user = userEvent.setup();
  const info = vi.spyOn(toast, "info");
  startable();
  server.use(http.get("*/api/v1/agent-jobs", () => HttpResponse.json({ items: [agentJob()] })));
  const { detail } = await openDetail();

  const button = await within(detail).findByRole("button", { name: "Start agent" });
  await waitFor(() => expect(button).toBeDisabled());
  expect(button).toHaveAttribute("title", "A finish is running on this task");

  await user.keyboard("{Shift>}A{/Shift}");
  expect(info).toHaveBeenCalledWith("A finish is running on this task");
});

// The pane keeps one width whatever the task, so moving through the list or
// switching tabs does not move the layout: sessions add no page attribute.
test.each(["/p/MOD/tasks/MOD-1", "/p/MOD/tasks/MOD-1?tab=agent"])(
  "pageLayoutIgnoresSessions %s",
  async (url) => {
    withSessions(1);
    const { detail } = await openDetail(url);
    await within(detail).findByRole("tab", { name: "Detail" });
    const page = document.querySelector("[data-detail]");
    expect(page).not.toBeNull();
    expect(page?.getAttributeNames().filter((name) => name.startsWith("data-"))).toEqual([
      "data-detail",
    ]);
  },
);

test("finishWatcherUsesTheDisplayIdWhateverTheRouteCase", async () => {
  // The job cache is keyed by the display ID, shared with the Agent tab and
  // the finish dialog, so a hand-typed lowercase URL must not fork it.
  const { queryClient } = renderApp("/p/MOD/tasks/mod-1");

  await waitFor(() => expect(queryClient.getQueryData(["agent-jobs", "MOD-1"])).toBeDefined());
  expect(queryClient.getQueryData(["agent-jobs", "mod-1"])).toBeUndefined();
});

test("headerAskButtonOpensTheAskTabWithAPrompt", async () => {
  const user = userEvent.setup();
  const { router, detail } = await openDetail();

  await user.click(within(detail).getByRole("button", { name: "Ask about this" }));

  await waitFor(() => expect(router.state.location.search).toMatchObject({ tab: "ask" }));
  expect(
    await within(detail).findByDisplayValue(
      "Please check MOD-1 (Add the ore generation config) against the repository.",
    ),
  ).toBeInTheDocument();
});

test("refineObjectionAskButtonOpensTheAskTabWithTheObjection", async () => {
  const user = userEvent.setup();
  const run = refinement({
    objection_kind: "gone",
    objection_reason: "Removed in web/src/x.tsx.",
  });
  server.use(
    http.get("*/api/v1/tasks/MOD-1", () => {
      const base = tasks[0] as (typeof tasks)[number];
      return HttpResponse.json({
        ...base,
        parent: { ...base, id: "", display_id: "" },
        children: [],
        related: [],
        comments: [
          {
            id: run.comment_id,
            task_id: base.id,
            body: "Refine proposal\n\n**Title:** x\n\ny",
            actor: "claude-code",
            created_at: "2026-10-24T11:01:00.000000000Z",
            updated_at: "2026-10-24T11:01:00.000000000Z",
          },
        ],
        activity: [],
        refinements: [run],
        pull_requests: [],
        agent_sessions: [],
      });
    }),
  );
  const { router, detail } = await openDetail();

  await user.click(await within(detail).findByRole("button", { name: "Ask about this objection" }));

  await waitFor(() => expect(router.state.location.search).toMatchObject({ tab: "ask" }));
  const box = await within(detail).findByRole("textbox", { name: "Question" });
  expect((box as HTMLTextAreaElement).value).toContain("Removed in web/src/x.tsx.");
});

test("openQuestionAskButtonOpensTheAskTabWithTheQuestion", async () => {
  const user = userEvent.setup();
  const base = tasks[0] as (typeof tasks)[number];
  server.use(
    http.get("*/api/v1/tasks/MOD-1", () =>
      HttpResponse.json({
        ...base,
        body: "Intro.\n\n**[TBD: which version?]**",
        parent: { ...base, id: "", display_id: "" },
        children: [],
        related: [],
        comments: [],
        activity: [],
        refinements: [],
        pull_requests: [],
        agent_sessions: [],
      }),
    ),
  );
  const { router, detail } = await openDetail();

  await user.click(await within(detail).findByRole("button", { name: "Ask about which version?" }));

  await waitFor(() => expect(router.state.location.search).toMatchObject({ tab: "ask" }));
  const box = await within(detail).findByRole("textbox", { name: "Question" });
  expect((box as HTMLTextAreaElement).value).toContain("Open question: which version?");
});

test("labelChipsInTheDetailOpenTheFilteredList", async () => {
  const user = userEvent.setup();
  const first = tasks[0];
  if (!first) throw new Error("no fixture task");
  first.labels = [{ id: "01LABEL0", name: "bug", color: "#d73a4a" }];
  const { router, detail } = await openDetail();

  await user.click(within(detail).getByRole("link", { name: "bug" }));

  await waitFor(() => expect(router.state.location.pathname).toBe("/p/MOD"));
  expect(router.state.location.search).toMatchObject({ q: "label:bug" });
});

// The selector row sits next to 24px chips, so its label chips use the large
// size. Layout is not computed in jsdom, so the test checks the size class.
test("labelChipsInTheDetailUseTheLargeSize", async () => {
  const first = tasks[0];
  if (!first) throw new Error("no fixture task");
  first.labels = [{ id: "01LABEL0", name: "bug", color: "#d73a4a" }];
  const { detail } = await openDetail();

  expect(within(detail).getByRole("link", { name: "bug" }).className).toMatch(/large/);
});

test("labelPickerTogglesExistingLabels", async () => {
  const user = userEvent.setup();
  seedLabels();
  const { detail } = await openDetail();

  await user.click(within(detail).getByRole("button", { name: "Labels: none" }));
  const picker = await screen.findByRole("listbox", { name: "Labels" });
  await user.click(within(picker).getByRole("option", { name: /bug/ }));

  await waitFor(() =>
    expect(writes).toContainEqual({ method: "PATCH", id: "MOD-1", body: { labels: ["bug"] } }),
  );
  expect(await within(detail).findByRole("link", { name: "bug" })).toBeInTheDocument();
  await waitFor(() =>
    expect(within(picker).getByRole("option", { name: /bug/ })).toHaveAttribute(
      "aria-selected",
      "true",
    ),
  );

  await user.click(within(picker).getByRole("option", { name: /bug/ }));
  await waitFor(() =>
    expect(writes).toContainEqual({ method: "PATCH", id: "MOD-1", body: { labels: [] } }),
  );
});

test("labelPickerFiltersAndCreatesOnEnterWithoutExactMatch", async () => {
  const user = userEvent.setup();
  seedLabels();
  const { detail } = await openDetail();

  await user.keyboard("l");
  const input = await screen.findByRole("combobox", { name: "Filter or create a label" });
  await user.type(input, "needs");
  const picker = screen.getByRole("listbox", { name: "Labels" });
  expect(within(picker).getAllByRole("option")).toHaveLength(2);
  expect(within(picker).queryByRole("option", { name: /^bug/ })).not.toBeInTheDocument();

  await user.clear(input);
  await user.type(input, "fresh{Enter}");

  await waitFor(() =>
    expect(writes).toContainEqual({ method: "POST", id: "MOD/labels", body: { name: "fresh" } }),
  );
  await waitFor(() =>
    expect(writes).toContainEqual({ method: "PATCH", id: "MOD-1", body: { labels: ["fresh"] } }),
  );
  expect(await within(detail).findByRole("link", { name: "fresh" })).toBeInTheDocument();
});

test("labelPickerEnterOnAnExactMatchTogglesInsteadOfCreating", async () => {
  const user = userEvent.setup();
  seedLabels();
  await openDetail();

  await user.keyboard("l");
  const input = await screen.findByRole("combobox", { name: "Filter or create a label" });
  await user.type(input, "BUG{Enter}");

  await waitFor(() =>
    expect(writes).toContainEqual({ method: "PATCH", id: "MOD-1", body: { labels: ["bug"] } }),
  );
  expect(writes.some((write) => write.method === "POST")).toBe(false);
});
