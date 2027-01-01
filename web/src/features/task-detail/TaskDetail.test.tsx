import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { afterEach, expect, test, vi } from "vitest";
import { toast } from "../../components/Toast";
import { markNetworkError, markNetworkOk } from "../../lib/online";
import { refinement } from "../refine/fixtures";
import {
  agentJob,
  failWith500,
  projects,
  scheduleRuns,
  schedules,
  seedLabels,
  seedSchedules,
  taskAliases,
  tasks,
  writes,
} from "../../test/handlers";
import { editorText, setEditorText, typeInEditor } from "../../test/editor";
import { renderApp } from "../../test/render";
import { server } from "../../test/server";
import { selectOption } from "../../test/select";
import { taskIdText } from "../../test/taskId";

// Undo toasts outlive the page that raised them.
afterEach(() => toast.clear());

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

function openBody(detail: HTMLElement) {
  return within(detail).findByRole("textbox", { name: "Body" });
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

test("headerCopyIdButtonCopiesAndLaunchTextButtonIsGone", async () => {
  const user = userEvent.setup();
  const writeText = vi.spyOn(navigator.clipboard, "writeText");
  const { detail } = await openDetail();

  await user.click(within(detail).getByRole("button", { name: "Copy ID" }));

  await waitFor(() => expect(writeText).toHaveBeenCalledWith("MOD-1"));
  expect(within(detail).queryByRole("button", { name: "Copy launch text" })).toBeNull();
  expect(within(detail).queryByRole("button", { name: "Ask about this" })).toBeNull();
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

  typeInEditor(box, "Looks good");
  await user.keyboard("{Control>}{Enter}{/Control}");

  await waitFor(() =>
    expect(writes).toContainEqual({
      method: "POST",
      id: "MOD-1/comments",
      body: { body: "Looks good" },
    }),
  );
  await waitFor(() => expect(editorText(box)).toBe(""));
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

// A task of another project, for the map and the parent picker.
function toysTask(number: number, title: string, parent: (typeof tasks)[number] | null) {
  const base = tasks[0];
  if (!base) throw new Error("no fixtures");
  const task = {
    ...base,
    id: `01TASKTOYS${number}`,
    project_id: "01PROJTOYS",
    prefix: "TOYS",
    number,
    display_id: `TOYS-${number}`,
    title,
    rank: "a0",
    parent_id: parent?.id ?? null,
    parent_display_id: parent?.display_id ?? null,
  };
  tasks.push(task);
  return task;
}

test("childrenShowTheWholeTreeAcrossProjectsWithCounts", async () => {
  const user = userEvent.setup();
  const [first, second] = tasks;
  if (!first || !second) throw new Error("no fixtures");
  const mod = projects[0];
  if (!mod) throw new Error("no fixtures");
  projects.push({ ...mod, id: "01PROJTOYS", prefix: "TOYS", name: "ToyBox", next_task_number: 2 });
  // MOD-1
  // └─ TOYS-1
  //    └─ MOD-2
  const impl = toysTask(1, "Implement the toy box", first);
  second.parent_id = impl.id;
  second.parent_display_id = impl.display_id;
  const { router, detail } = await openDetail();

  const region = within(detail).getByRole("region", { name: "Children" });
  const children = within(region);
  const toy = await children.findByRole("button", { name: /TOYS-1.*Implement the toy box/ });
  const grandchild = await children.findByRole("button", { name: /MOD-2.*hammer/ });
  // Depth first: the grandchild follows its parent, indented one level more.
  const items = children.getAllByRole("listitem");
  expect(items.map((item) => item.textContent)).toEqual([
    expect.stringContaining("TOYS-1"),
    expect.stringContaining("MOD-2"),
  ]);
  expect(items[1]).toHaveStyle({ paddingLeft: "16px" });
  expect(grandchild).toBeInTheDocument();
  // MOD-1 is in progress and TOYS-1 copies it; MOD-2 is todo.
  expect(region).toHaveTextContent("1 in progress · 1 todo");

  await user.click(toy);
  await waitFor(() => expect(router.state.location.pathname).toBe("/p/TOYS/tasks/TOYS-1"));
});

test("parentPickerOffersTasksOfOtherProjects", async () => {
  const user = userEvent.setup();
  toysTask(1, "Undertaking for toys", null);
  const { detail } = await openDetail("/p/MOD/tasks/MOD-2");

  await user.click(within(detail).getByRole("button", { name: "Parent: none" }));
  await user.type(screen.getByRole("combobox", { name: "Search tasks" }), "undertaking");
  await user.click(await pickerOption(/TOYS-1.*Undertaking/));

  await waitFor(() =>
    expect(writes).toEqual([{ method: "PATCH", id: "MOD-2", body: { parent: "TOYS-1" } }]),
  );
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
  const { detail } = await openDetail();

  const body = await openBody(detail);
  setEditorText(body, "Rewritten");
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
  const { detail } = await openDetail();

  setEditorText(await openBody(detail), "");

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
  typeInEditor(await openBody(detail), " more");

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

test("summaryEditIsSavedAndCanBeCleared", async () => {
  const user = userEvent.setup();
  const { detail } = await openDetail();
  const summary = within(detail).getByRole("textbox", { name: "Summary" });
  expect(summary).toHaveAttribute(
    "placeholder",
    "One line for the map: who was asked what, or what was decided and why",
  );

  await user.type(summary, "Asked Bob about the plan");
  await user.tab();
  await waitFor(() =>
    expect(writes).toEqual([
      { method: "PATCH", id: "MOD-1", body: { summary: "Asked Bob about the plan" } },
    ]),
  );

  writes.length = 0;
  await user.clear(summary);
  await user.tab();
  await waitFor(() =>
    expect(writes).toEqual([{ method: "PATCH", id: "MOD-1", body: { summary: "" } }]),
  );
});

test("childrenShowEachSummaryAfterTheTitle", async () => {
  const [first, second] = tasks;
  if (!first || !second) throw new Error("no fixtures");
  second.parent_id = first.id;
  second.parent_display_id = first.display_id;
  second.summary = "Asked Bob which ore to add";
  const { detail } = await openDetail();

  const children = within(within(detail).getByRole("region", { name: "Children" }));
  const row = await children.findByRole("button", { name: /Fix the crafting recipe/ });
  expect(within(row).getByText("Asked Bob which ore to add")).toBeInTheDocument();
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

  await waitFor(() => expect(within(list).queryByText(taskIdText("MOD-1"))).toBeNull());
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

test("changingTheParentInTheDetailOffersUndo", async () => {
  const user = userEvent.setup();
  const { detail } = await openDetail("/p/MOD/tasks/MOD-2");

  await user.click(within(detail).getByRole("button", { name: "Parent: none" }));
  await user.type(screen.getByRole("combobox", { name: "Search tasks" }), "ore");
  await user.click(await pickerOption(/MOD-1.*ore generation/));

  expect(await screen.findByText("MOD-2: parent none → MOD-1")).toBeInTheDocument();
  await user.click(screen.getByRole("button", { name: "Undo" }));

  await waitFor(() => expect(writes.filter((w) => w.method === "PATCH")).toHaveLength(2));
  expect(writes.filter((w) => w.method === "PATCH")[1]).toMatchObject({
    method: "PATCH",
    id: "MOD-2",
    body: { clear_parent: true, expected_updated_at: expect.any(String) },
  });
  expect(await within(detail).findByRole("button", { name: "Parent: none" })).toBeInTheDocument();
});

test("relatedCanBeLinkedAndUnlinked", async () => {
  const user = userEvent.setup();
  const { detail } = await openDetail();
  const related = within(within(detail).getByRole("region", { name: "Related" }));

  await user.click(related.getByRole("button", { name: "Add" }));
  await user.click(screen.getByRole("option", { name: /Related/ }));
  await user.type(screen.getByRole("combobox", { name: "Search tasks" }), "hammer");
  await user.click(await pickerOption(/MOD-2.*hammer/));

  await waitFor(() =>
    expect(writes).toContainEqual({
      method: "POST",
      id: "MOD-1/relations",
      body: { other: "MOD-2" },
    }),
  );
  expect(await related.findByText(taskIdText("MOD-2"))).toBeInTheDocument();
  expect(related.getByText("Fix the crafting recipe for the hammer")).toBeInTheDocument();

  expect(related.getByRole("button", { name: "Unlink MOD-2" })).toHaveAttribute(
    "title",
    "Unlink MOD-2",
  );
  await user.click(related.getByRole("button", { name: "Unlink MOD-2" }));

  await waitFor(() =>
    expect(writes).toContainEqual({ method: "DELETE", id: "MOD-1/relations/MOD-2", body: null }),
  );
  await waitFor(() => expect(related.queryByText(taskIdText("MOD-2"))).toBeNull());
});

test("selectorsStayEnabledWhenOfflineExceptTheParentPicker", async () => {
  const { detail } = await openDetail();
  const chip = within(detail).getByRole("button", { name: /^Status:/ });
  expect(chip).toBeEnabled();

  markNetworkError();
  try {
    await waitFor(() =>
      expect(within(detail).getByRole("button", { name: /^Parent:/ })).toBeDisabled(),
    );
    // Edits made now are queued, so these keep working.
    for (const name of [/^Status:/, /^Priority:/, /^Type:/, /^Milestone:/]) {
      expect(within(detail).getByRole("button", { name })).toBeEnabled();
    }
  } finally {
    markNetworkOk();
  }
});

test("escapeInTheCommentBoxKeepsTheDraftAndTheDetail", async () => {
  const user = userEvent.setup();
  const { router, detail } = await openDetail();
  const box = within(detail).getByRole("textbox", { name: "Comment" });

  typeInEditor(box, "Half a thought");
  await user.keyboard("{Escape}");

  expect(router.state.location.pathname).toBe("/p/MOD/tasks/MOD-1");
  expect(editorText(box)).toBe("Half a thought");
  expect(box).not.toHaveFocus();
});

test("escapeInTheDescriptionLeavesTheFieldWithoutClosing", async () => {
  const user = userEvent.setup();
  const { router, detail } = await openDetail();
  const body = await openBody(detail);

  typeInEditor(body, " more");
  await user.keyboard("{Escape}");

  expect(router.state.location.pathname).toBe("/p/MOD/tasks/MOD-1");
  expect(body).not.toHaveFocus();
  expect(editorText(body)).toMatch(/ more$/);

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
    const { detail, unmount } = await openDetail();

    typeInEditor(await openBody(detail), " more");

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
    typeInEditor(await openBody(detail), " more");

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
}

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
        branches: [],
        agent_state: count > 0 ? agentState : null,
        agent_sessions: Array.from({ length: count }, (_, i) => ({
          id: `01SESSION${i}`,
          task_id: base.id,
          state: "running",
          state_detail: "",
          actor: "claude-code",
          base_commit: "",
          branch: "",
          conversation_id: "",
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

test("tabsConnectPanelsAndSupportKeyboardNavigation", async () => {
  const user = userEvent.setup();
  withSessions(1, null);
  const { detail } = await openDetail();
  const tabs = within(detail).getAllByRole("tab");
  const check = (index: number) => {
    const selected = tabs[index]!;
    expect(selected).toHaveFocus();
    tabs.forEach((tab, i) => {
      expect(tab).toHaveAttribute("aria-selected", String(i === index));
      expect(tab).toHaveAttribute("tabindex", i === index ? "0" : "-1");
    });
    const panel = within(detail).getByRole("tabpanel");
    expect(selected).toHaveAttribute("aria-controls", panel.id);
    expect(panel).toHaveAttribute("aria-labelledby", selected.id);
  };
  tabs[0]!.focus();
  check(0);
  await user.keyboard("{ArrowLeft}");
  check(2);
  await user.keyboard("{ArrowRight}");
  check(0);
  await user.keyboard("{End}");
  check(2);
  await user.keyboard("{Home}");
  check(0);
  await user.keyboard("{ArrowRight}");
  check(1);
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
  const { detail, router } = await openDetail();

  typeInEditor(within(detail).getByRole("textbox", { name: "Comment" }), "q");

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

test("aSessionStartedElsewhereShowsUpInTheOpenDetail", async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true });
  try {
    const { detail } = await openDetail();
    expect(within(detail).queryByRole("tab", { name: "Agent" })).not.toBeInTheDocument();
    // Requests made while opening must not be what brings the session in.
    await act(() => vi.advanceTimersByTimeAsync(2_000));

    withSessions(1);
    await act(() => vi.advanceTimersByTimeAsync(10_000));

    expect(await within(detail).findByRole("region", { name: "Agent" })).toBeInTheDocument();
  } finally {
    vi.useRealTimers();
  }
});

test("aSessionStartedElsewhereDoesNotReplaceTheDetailInUse", async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true });
  try {
    const { detail } = await openDetail();
    const comment = within(detail).getByRole("textbox", { name: "Comment" });
    act(() => comment.focus());

    withSessions(1);
    await act(() => vi.advanceTimersByTimeAsync(10_000));

    expect(await within(detail).findByRole("tab", { name: "Agent" })).toHaveAttribute(
      "aria-selected",
      "false",
    );
    expect(comment).toBeInTheDocument();
    expect(comment).toHaveFocus();
  } finally {
    vi.useRealTimers();
  }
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

test("shiftAOpensTheStartAgentDialog", async () => {
  const user = userEvent.setup();
  startable();
  const { detail } = await openDetail();
  await within(detail).findByRole("button", { name: "Start agent" });

  await user.keyboard("{Shift>}A{/Shift}");

  expect(await screen.findByRole("dialog", { name: "Start MOD-1 agent" })).toBeInTheDocument();
});

test("offlineHidesStartAgentAndShiftAExplainsWhy", async () => {
  const user = userEvent.setup();
  const info = vi.spyOn(toast, "info");
  startable();
  const { detail } = await openDetail();
  await within(detail).findByRole("button", { name: "Start agent" });
  markNetworkError();
  try {
    await waitFor(() =>
      expect(within(detail).queryByRole("button", { name: "Start agent" })).toBeNull(),
    );
    await user.keyboard("{Shift>}A{/Shift}");
    expect(info).toHaveBeenCalledWith("You are offline");
    expect(screen.queryByRole("dialog", { name: "Start MOD-1 agent" })).toBeNull();
  } finally {
    markNetworkOk();
  }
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

// An edit still waiting for the autosave debounce is part of the task, so
// Apply must save it first and then warn that the proposal lacks it. Otherwise
// the autosave would land after the apply and overwrite the applied body.
test("applyWithAnUnsavedBodyEditSavesItAndAsksForConfirmation", async () => {
  const user = userEvent.setup();
  const base = tasks[0] as (typeof tasks)[number];
  const run = refinement({ base_title: base.title, base_body: base.body ?? "" });
  const confirm = vi.spyOn(window, "confirm").mockReturnValue(false);
  server.use(
    http.get("*/api/v1/tasks/MOD-1", () =>
      HttpResponse.json({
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
        branches: [],
        agent_sessions: [],
      }),
    ),
  );
  const { detail } = await openDetail();
  typeInEditor(await openBody(detail), " more");
  expect(writes).toEqual([]);

  await user.click(await within(detail).findByRole("button", { name: "Apply" }));

  // Well inside the 800 ms debounce: Apply flushed the edit itself.
  await waitFor(() => expect(confirm).toHaveBeenCalled(), { timeout: 500 });
  expect(writes).toHaveLength(1);
  expect(writes[0]).toMatchObject({ method: "PATCH", id: "MOD-1" });
});

test("refineObjectionAskButtonOpensTheAskTabWithTheObjection", async () => {
  const user = userEvent.setup();
  const run = refinement({
    objection_kind: "gone",
    objection_label: "target gone",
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
        branches: [],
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
        branches: [],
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

test("anOldIdOfAMovedTaskIsReplacedByItsCurrentId", async () => {
  const first = tasks[0];
  if (!first) throw new Error("no fixtures");
  taskAliases.set("MOD-77", first.id);
  const { router } = await openDetail("/p/MOD/tasks/MOD-77?group=status");

  await waitFor(() => expect(router.state.location.pathname).toBe("/p/MOD/tasks/MOD-1"));
  expect(router.state.location.search).toMatchObject({ group: "status" });
});

test("moveToProjectMovesTheTaskAndOpensItUnderItsNewId", async () => {
  const user = userEvent.setup();
  const mod = projects[0];
  if (!mod) throw new Error("no fixtures");
  projects.push({ ...mod, id: "01PROJTOYS", prefix: "TOYS", name: "ToyBox", next_task_number: 1 });
  const { router, detail } = await openDetail();

  await user.click(within(detail).getByRole("button", { name: "Move" }));
  const dialog = await screen.findByRole("dialog", { name: "Move MOD-1 to another project" });
  // The task's own project is not offered.
  const select = within(dialog).getByRole("combobox", { name: "Project" });
  await user.click(select);
  expect(
    within(await screen.findByRole("listbox"))
      .getAllByRole("option")
      .map((o) => o.textContent),
  ).toEqual(["FUDA · milepost", "TOYS · ToyBox"]);
  await user.keyboard("{Escape}");
  await selectOption(user, select, "TOYS");
  await user.click(within(dialog).getByRole("button", { name: "Move" }));

  await waitFor(() =>
    expect(writes).toContainEqual({
      method: "POST",
      id: "MOD-1/project",
      body: { project: "TOYS" },
    }),
  );
  await waitFor(() => expect(router.state.location.pathname).toBe("/p/TOYS/tasks/TOYS-1"));
  expect(await screen.findByText("Moved MOD-1 to TOYS-1")).toBeInTheDocument();
});

test("moveToProjectKeepsTheParentAndChildren", async () => {
  const user = userEvent.setup();
  const [first, second] = tasks;
  if (!first || !second) throw new Error("no fixtures");
  second.parent_id = first.id;
  second.parent_display_id = first.display_id;
  const { detail } = await openDetail();

  await user.click(within(detail).getByRole("button", { name: "Move" }));
  const dialog = await screen.findByRole("dialog", { name: "Move MOD-1 to another project" });

  expect(within(dialog).queryByRole("alert")).not.toBeInTheDocument();
  expect(within(dialog).getByRole("button", { name: "Move" })).toBeEnabled();
});

test("aTemplateTaskSaysItsEditsApplyToTheNextTasksAndLinksToSchedules", async () => {
  seedSchedules();
  const schedule = schedules[0];
  if (!schedule) throw new Error("no fixture schedule");
  schedule.template.display_id = "MOD-1";
  const { detail } = await openDetail();

  const notice = await within(detail).findByText(/This task is the template of a schedule/);
  expect(notice).toHaveTextContent("Edits apply to the tasks it creates next.");
  expect(within(detail).getByRole("link", { name: "Schedules" })).toHaveAttribute(
    "href",
    "/p/MOD/schedules",
  );
});

test("aTaskCreatedByAScheduleLinksToItsTemplate", async () => {
  scheduleRuns.set("MOD-1", {
    schedule_id: "01SCHED0",
    slot_at: new Date().toISOString(),
    template_display_id: "MOD-90",
    template_title: "Weekly review {date}",
  });
  const { detail } = await openDetail();

  expect(await within(detail).findByText(/Created by schedule/)).toBeInTheDocument();
  expect(within(detail).getByRole("link", { name: "MOD-90 Weekly review {date}" })).toHaveAttribute(
    "href",
    "/p/MOD/tasks/MOD-90",
  );
  expect(within(detail).queryByText(/template of a schedule/)).not.toBeInTheDocument();
});

test("cmdClickOnATaskIdInTheDescriptionOpensThatTask", async () => {
  const { router, detail } = await openDetail();
  const body = await openBody(detail);
  typeInEditor(body, " MOD-3");

  const link = await waitFor(() => {
    const found = body.querySelector<HTMLElement>('[data-task="MOD-3"]');
    if (!found) throw new Error("no task link");
    return found;
  });
  fireEvent.mouseDown(link);
  expect(router.state.location.pathname).toBe("/p/MOD/tasks/MOD-1");
  fireEvent.mouseDown(link, { metaKey: true });

  await waitFor(() => expect(router.state.location.pathname).toBe("/p/MOD/tasks/MOD-3"));
});

test("changingPriorityInTheDetailOffersUndo", async () => {
  const user = userEvent.setup();
  const { detail } = await openDetail();

  await user.click(within(detail).getByRole("button", { name: "Priority: P0" }));
  await user.click(await screen.findByRole("option", { name: /P1/ }));

  expect(await screen.findByText("MOD-1: priority P0 → P1")).toBeInTheDocument();
  await user.click(screen.getByRole("button", { name: "Undo" }));

  await waitFor(() => expect(writes.filter((w) => w.method === "PATCH")).toHaveLength(2));
  expect(writes.filter((w) => w.method === "PATCH")[1]).toMatchObject({
    method: "PATCH",
    id: "MOD-1",
    body: { priority: "P0", expected_updated_at: expect.any(String) },
  });
});

test("changingLabelsInTheDetailOffersUndo", async () => {
  const user = userEvent.setup();
  seedLabels();
  const { detail } = await openDetail();

  await user.click(within(detail).getByRole("button", { name: "Labels: none" }));
  const picker = await screen.findByRole("listbox", { name: "Labels" });
  await user.click(within(picker).getByRole("option", { name: /bug/ }));

  expect(await screen.findByText("MOD-1: labels none → bug")).toBeInTheDocument();
  await user.click(screen.getByRole("button", { name: "Undo" }));

  await waitFor(() => expect(writes.filter((w) => w.method === "PATCH")).toHaveLength(2));
  expect(writes.filter((w) => w.method === "PATCH")[1]).toMatchObject({
    method: "PATCH",
    id: "MOD-1",
    body: { labels: [], expected_updated_at: expect.any(String) },
  });
});

test("selectorsShowLoadingUntilTheLookupsArrive", async () => {
  let release = () => {};
  const held = new Promise<void>((resolve) => (release = resolve));
  // Returns nothing, so the default handler answers once released.
  server.use(http.get("*/api/v1/projects/:prefix/statuses", () => held));
  const { detail } = await openDetail();

  expect(within(detail).getByLabelText("Loading")).toBeInTheDocument();
  expect(within(detail).queryByRole("button", { name: /^Status:/ })).toBeNull();

  release();
  expect(await within(detail).findByRole("button", { name: /^Status:/ })).toBeInTheDocument();
  expect(within(detail).queryByLabelText("Loading")).toBeNull();
});
