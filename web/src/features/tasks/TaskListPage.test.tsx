import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { expect, test, vi } from "vitest";
import { lastProject, listState, rememberListState, rememberProject } from "../../lib/lastVisited";
import { tasks } from "../../test/handlers";
import { renderApp } from "../../test/render";
import { server } from "../../test/server";
import { mockViewport } from "../../test/viewport";
import { taskIdText } from "../../test/taskId";

async function groupLabels() {
  const list = await screen.findByRole("listbox", { name: "Tasks" });
  await within(list).findAllByRole("option");
  return within(list)
    .getAllByRole("group")
    .map((group) => group.getAttribute("aria-label"));
}

function row(displayId: string) {
  const found = screen
    .getAllByRole("option")
    .find((candidate) => within(candidate).queryByText(taskIdText(displayId)) !== null);
  if (!found) throw new Error(`no row for ${displayId}`);
  return found;
}

test("rendersGroupedTasksAfterASkeleton", async () => {
  renderApp("/p/MOD");

  expect(await screen.findByLabelText("Loading")).toBeInTheDocument();
  // MOD-4 is done and finished tasks are hidden by default.
  expect(await groupLabels()).toEqual(["P0", "P2", "No priority"]);
  expect(screen.queryByText(taskIdText("MOD-4"))).not.toBeInTheDocument();
  expect(screen.queryByLabelText("Loading")).not.toBeInTheDocument();
});

test("appliesRememberedListStateWhenTheUrlOmitsIt", async () => {
  rememberListState("MOD", { group: "status", done: true });
  const { router } = renderApp("/p/MOD");

  expect(await groupLabels()).toEqual(["Backlog", "Todo", "In Progress", "Done", "Canceled"]);
  expect(router.state.location.search).toMatchObject({ group: "status", done: true });
  expect(screen.getByText(taskIdText("MOD-4"))).toBeInTheDocument();
});

test("explicitUrlBeatsRememberedListState", async () => {
  rememberListState("MOD", { group: "status", done: true });
  const { router } = renderApp("/p/MOD?group=milestone");

  expect(await groupLabels()).toEqual(["No milestone"]);
  expect(router.state.location.search).toMatchObject({ group: "milestone", done: true });
});

test("persistsGroupAndDoneChanges", async () => {
  const user = userEvent.setup();
  const { router } = renderApp("/p/MOD");
  await groupLabels();

  await user.click(screen.getByRole("button", { name: "Status" }));
  await user.click(screen.getByRole("checkbox", { name: "Show finished" }));

  await waitFor(() => expect(listState("MOD")).toEqual({ group: "status", done: true }));
  expect(router.state.location.search).toMatchObject({ group: "status", done: true });

  // Going back to the default must stick even though the URL then omits it.
  await user.click(screen.getByRole("button", { name: "Priority" }));
  await waitFor(() => expect(listState("MOD")).toEqual({ group: "priority", done: true }));
  expect(router.state.location.search).not.toHaveProperty("group");
  expect(screen.getByRole("button", { name: "Priority" })).toHaveAttribute("aria-pressed", "true");
});

test("enterOpensTheTaskRouteKeepingTheSearch", async () => {
  const user = userEvent.setup();
  const { router } = renderApp("/p/MOD?group=status");
  await groupLabels();

  await user.click(row("MOD-1"));
  expect(row("MOD-1")).toHaveAttribute("aria-selected", "true");
  await user.keyboard("{Enter}");

  await waitFor(() => expect(router.state.location.pathname).toBe("/p/MOD/tasks/MOD-1"));
  expect(router.state.location.search).toMatchObject({ group: "status" });
  // The detail route renders the same list beside the detail pane.
  expect(await screen.findByRole("region", { name: "Task MOD-1" })).toBeInTheDocument();
  expect(row("MOD-1")).toHaveAttribute("aria-selected", "true");
});

test("queryTouchingFinishedDisablesTheToggle", async () => {
  renderApp("/p/MOD?q=category%3Adone");
  await groupLabels();

  expect(screen.getByRole("checkbox", { name: "Show finished" })).toBeDisabled();
});

test("showsTheServerFilterErrorInline", async () => {
  server.use(
    http.get("*/api/v1/tasks", () =>
      HttpResponse.json(
        { title: "Bad Request", status: 400, detail: "unknown filter field nosuch" },
        { status: 400 },
      ),
    ),
  );
  renderApp("/p/MOD?q=nosuch%3A1");

  expect(await screen.findByRole("alert")).toHaveTextContent("unknown filter field nosuch");
});

test("unknownProjectRedirectsHomeAndForgetsIt", async () => {
  rememberProject("GONE");
  const { router } = renderApp("/p/GONE");

  await waitFor(() => expect(router.state.location.pathname).toBe("/p/MOD"));
  expect(lastProject()).toBe("MOD");
  expect(await groupLabels()).toEqual(["P0", "P2", "No priority"]);
});

test("phoneOpeningATaskHidesTheListAndShowsBack", async () => {
  mockViewport(390);
  const user = userEvent.setup();
  const { router } = renderApp("/p/MOD");
  await groupLabels();

  await user.click(row("MOD-1"));
  await user.keyboard("{Enter}");

  await waitFor(() => expect(router.state.location.pathname).toBe("/p/MOD/tasks/MOD-1"));
  expect(await screen.findByRole("button", { name: "Back" })).toBeInTheDocument();
  expect(screen.queryByRole("listbox", { name: "Tasks" })).not.toBeInTheDocument();
  expect(screen.queryByRole("button", { name: "New task" })).not.toBeInTheDocument();
  expect(screen.queryByRole("link", { name: "Ask about this project" })).not.toBeInTheDocument();

  await user.click(screen.getByRole("button", { name: "Back" }));
  await waitFor(() => expect(router.state.location.pathname).toBe("/p/MOD"));
  expect(await screen.findByRole("listbox", { name: "Tasks" })).toBeInTheDocument();
});

// The list is unmounted under the detail page, and closing is a fresh
// navigation that the router would scroll to the top.
test("phoneClosingTheDetailReturnsTheListToItsScroll", async () => {
  mockViewport(390);
  const scrolls: unknown[][] = [];
  const scrollTo = vi.spyOn(window, "scrollTo").mockImplementation((...args: unknown[]) => {
    scrolls.push(args);
  });
  Object.defineProperty(window, "scrollY", { configurable: true, value: 600 });
  try {
    const user = userEvent.setup();
    const { router } = renderApp("/p/MOD");
    await groupLabels();

    await user.click(row("MOD-2"));
    await waitFor(() => expect(router.state.location.pathname).toBe("/p/MOD/tasks/MOD-2"));
    await screen.findByRole("button", { name: "Back" });
    Object.defineProperty(window, "scrollY", { configurable: true, value: 0 });
    scrolls.length = 0;

    await user.click(screen.getByRole("button", { name: "Back" }));
    await screen.findByRole("listbox", { name: "Tasks" });
    await waitFor(() => expect(scrolls.at(-1)).toEqual([0, 600]));
  } finally {
    scrollTo.mockRestore();
    Reflect.deleteProperty(window, "scrollY");
  }
});

test("phoneTappingARowOpensTheDetail", async () => {
  mockViewport(390);
  const user = userEvent.setup();
  const { router } = renderApp("/p/MOD");
  await groupLabels();

  await user.click(row("MOD-1"));

  await waitFor(() => expect(router.state.location.pathname).toBe("/p/MOD/tasks/MOD-1"));
});

test("desktopKeepsTheListBesideTheDetail", async () => {
  mockViewport(1280);
  renderApp("/p/MOD/tasks/MOD-1");

  expect(await screen.findByRole("listbox", { name: "Tasks" })).toBeInTheDocument();
  expect(await screen.findByRole("region", { name: "Task MOD-1" })).toBeInTheDocument();
});

test("desktopDividerResizesTheDetailWithinBoundsAndRemembersIt", async () => {
  mockViewport(1280);
  const user = userEvent.setup();
  const { container } = renderApp("/p/MOD/tasks/MOD-1");

  const divider = await screen.findByRole("separator", { name: "Resize detail pane" });
  const page = container.querySelector<HTMLElement>("[data-detail]");
  const width = () => page?.style.getPropertyValue("--detail-width");
  // jsdom has no layout: a 1400px page allows the full 560 to 960px range.
  vi.spyOn(page as HTMLElement, "getBoundingClientRect").mockReturnValue({
    width: 1400,
    right: 1400,
  } as DOMRect);
  expect(width()).toBe("");

  divider.focus();
  await user.keyboard("{End}");
  expect(width()).toBe("960px");
  expect(localStorage.getItem("milepost.detailWidth")).toBe("960");

  await user.keyboard("{Home}");
  expect(width()).toBe("560px");

  await user.keyboard("{ArrowLeft}");
  expect(width()).toBe("576px");
  await user.keyboard("{Shift>}{ArrowLeft}{/Shift}");
  expect(width()).toBe("704px");
  for (let i = 0; i < 40; i++) await user.keyboard("{ArrowLeft}");
  expect(width()).toBe("960px");

  await user.dblClick(divider);
  expect(width()).toBe("");
  expect(localStorage.getItem("milepost.detailWidth")).toBeNull();
});

test("desktopDividerDragClampsAndPersistsTheLastMove", async () => {
  mockViewport(1280);
  const { container } = renderApp("/p/MOD/tasks/MOD-1");

  const divider = await screen.findByRole("separator", { name: "Resize detail pane" });
  const page = container.querySelector<HTMLElement>("[data-detail]");
  vi.spyOn(page as HTMLElement, "getBoundingClientRect").mockReturnValue({
    width: 1400,
    right: 1400,
  } as DOMRect);
  divider.setPointerCapture = vi.fn();
  divider.releasePointerCapture = vi.fn();
  divider.hasPointerCapture = () => true;

  fireEvent.pointerDown(divider, { pointerId: 1, clientX: 700 });
  fireEvent.pointerMove(divider, { pointerId: 1, clientX: 800 });
  expect(page?.style.getPropertyValue("--detail-width")).toBe("600px");
  // Past the bounds on both sides.
  fireEvent.pointerMove(divider, { pointerId: 1, clientX: 100 });
  expect(page?.style.getPropertyValue("--detail-width")).toBe("960px");
  fireEvent.pointerMove(divider, { pointerId: 1, clientX: 1300 });
  fireEvent.pointerUp(divider, { pointerId: 1 });
  expect(page?.style.getPropertyValue("--detail-width")).toBe("560px");
  expect(localStorage.getItem("milepost.detailWidth")).toBe("560");
});

test("desktopRestoresAndClampsTheStoredDetailWidth", async () => {
  mockViewport(1280);
  localStorage.setItem("milepost.detailWidth", "5000");
  const { container } = renderApp("/p/MOD/tasks/MOD-1");

  await screen.findByRole("separator", { name: "Resize detail pane" });
  expect(
    container.querySelector<HTMLElement>("[data-detail]")?.style.getPropertyValue("--detail-width"),
  ).toBe("960px");
});

test("desktopFullscreenHidesTheListAndDividerAndKeepsTheStoredWidth", async () => {
  mockViewport(1280);
  localStorage.setItem("milepost.detailWidth", "700");
  const user = userEvent.setup();
  const { container } = renderApp("/p/MOD/tasks/MOD-1");
  await screen.findByRole("listbox", { name: "Tasks" });

  const toggle = await screen.findByRole("button", { name: "Full screen" });
  expect(toggle).toHaveAttribute("aria-pressed", "false");
  await user.click(toggle);

  expect(screen.queryByRole("listbox", { name: "Tasks" })).not.toBeInTheDocument();
  expect(screen.queryByRole("separator", { name: "Resize detail pane" })).not.toBeInTheDocument();
  expect(screen.getByRole("region", { name: "Task MOD-1" })).toBeInTheDocument();
  expect(screen.getByRole("button", { name: "Full screen" })).toHaveAttribute(
    "aria-pressed",
    "true",
  );
  expect(localStorage.getItem("milepost.detailWidth")).toBe("700");

  await user.click(screen.getByRole("button", { name: "Full screen" }));
  expect(await screen.findByRole("listbox", { name: "Tasks" })).toBeInTheDocument();
  expect(screen.getByRole("separator", { name: "Resize detail pane" })).toBeInTheDocument();
  expect(
    container.querySelector<HTMLElement>("[data-detail]")?.style.getPropertyValue("--detail-width"),
  ).toBe("700px");
});

test("desktopFullscreenKeyTogglesAndStaysAcrossTasksAndReloads", async () => {
  mockViewport(1280);
  const user = userEvent.setup();
  const { router } = renderApp("/p/MOD/tasks/MOD-1");
  await screen.findByRole("listbox", { name: "Tasks" });

  await user.keyboard("f");
  await waitFor(() =>
    expect(screen.queryByRole("listbox", { name: "Tasks" })).not.toBeInTheDocument(),
  );
  expect(JSON.parse(localStorage.getItem("milepost.preferences.v1") ?? "{}").detailFullscreen).toBe(
    true,
  );

  // The list keys still move through the tasks without leaving full screen.
  await user.keyboard("j");
  await waitFor(() => expect(router.state.location.pathname).not.toBe("/p/MOD/tasks/MOD-1"));
  expect(screen.queryByRole("listbox", { name: "Tasks" })).not.toBeInTheDocument();

  await user.keyboard("f");
  expect(await screen.findByRole("listbox", { name: "Tasks" })).toBeInTheDocument();
});

test("desktopFullscreenIsRestoredFromThePreference", async () => {
  mockViewport(1280);
  localStorage.setItem("milepost.preferences.v1", JSON.stringify({ detailFullscreen: true }));
  renderApp("/p/MOD/tasks/MOD-1");

  expect(await screen.findByRole("region", { name: "Task MOD-1" })).toBeInTheDocument();
  expect(screen.queryByRole("listbox", { name: "Tasks" })).not.toBeInTheDocument();
});

test("tabletHasNoFullscreenToggleAndTheKeyDoesNothing", async () => {
  mockViewport(900);
  const user = userEvent.setup();
  renderApp("/p/MOD/tasks/MOD-1");
  await screen.findByRole("region", { name: "Task MOD-1" });

  expect(screen.queryByRole("button", { name: "Full screen" })).not.toBeInTheDocument();
  await user.keyboard("f");
  expect(localStorage.getItem("milepost.preferences.v1")).toBeNull();
});

// Below 1024px the list is not rendered under the detail, so a field key
// would edit a row nobody can see and pop open once the detail closes.
test("tabletFieldShortcutsWaitWhileTheDetailReplacesTheList", async () => {
  mockViewport(900);
  const user = userEvent.setup();
  const { router } = renderApp("/p/MOD/tasks/MOD-1");
  const detail = await screen.findByRole("region", { name: "Task MOD-1" });
  await within(detail).findByRole("textbox", { name: "Task title" });
  expect(screen.queryByRole("listbox", { name: "Tasks" })).not.toBeInTheDocument();

  // j still follows the list order.
  await user.keyboard("j");
  await waitFor(() => expect(router.state.location.pathname).toBe("/p/MOD/tasks/MOD-2"));
  await within(await screen.findByRole("region", { name: "Task MOD-2" })).findByRole("textbox", {
    name: "Task title",
  });

  await user.keyboard("p");
  expect(screen.queryByRole("listbox", { name: "Priority" })).not.toBeInTheDocument();
  expect(document.body).not.toHaveAttribute("data-popover-open");

  await user.keyboard("{Escape}");
  await waitFor(() => expect(router.state.location.pathname).toBe("/p/MOD"));
  const list = await screen.findByRole("listbox", { name: "Tasks" });
  await within(list).findAllByRole("option");
  for (const name of ["Priority", "Status", "Type", "Milestone"]) {
    expect(screen.queryByRole("listbox", { name })).not.toBeInTheDocument();
  }
  expect(document.body).not.toHaveAttribute("data-popover-open");
  expect(within(list).queryByRole("textbox")).not.toBeInTheDocument();
});

test("phoneListStacksTheAskButtonAboveNewTask", async () => {
  mockViewport(390);
  renderApp("/p/MOD");
  await groupLabels();

  const ask = screen.getByRole("link", { name: "Ask about this project" });
  const newTask = screen.getByRole("button", { name: "New task" });
  expect(ask).toHaveAttribute("href", "/p/MOD/ask?new=true");
  expect(ask).toHaveAttribute("data-fab-stacked", "");
  // Rendered before the + so it comes first when tabbing, as it sits above it.
  expect(ask.compareDocumentPosition(newTask) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
});

test("labelChipsOnRowsOpenTheFilteredList", async () => {
  const user = userEvent.setup();
  const first = tasks[0];
  if (!first) throw new Error("no fixture task");
  first.labels = [
    { id: "01LABEL0", name: "bug", color: "#d73a4a" },
    { id: "01LABEL1", name: "needs design", color: "" },
  ];
  const { router } = renderApp("/p/MOD?q=priority%3AP0%20label%3Aold");

  const chip = await within(await screen.findByRole("listbox", { name: "Tasks" })).findByRole(
    "link",
    { name: "needs design" },
  );
  await user.click(chip);

  await waitFor(() =>
    expect(router.state.location.search).toMatchObject({ q: 'priority:P0 label:"needs design"' }),
  );
  // The click only follows the link, it does not open the task.
  expect(router.state.location.pathname).toBe("/p/MOD");
});

// A project whose only tasks are finished: the list is empty until the
// "open:all" term of Show finished is sent.
function onlyFinished(count: number) {
  server.use(
    http.get("*/api/v1/tasks", ({ request }) => {
      const q = new URL(request.url).searchParams.get("q") ?? "";
      const all = tasks.filter((task) => task.status_category === "done").slice(0, count);
      return HttpResponse.json({ items: q.includes("open:all") ? all : [], next_cursor: "" });
    }),
  );
}

test("emptyListWithOnlyFinishedTasksOffersToShowThem", async () => {
  const user = userEvent.setup();
  onlyFinished(1);
  const { router } = renderApp("/p/MOD");

  expect(await screen.findByText("No open tasks.")).toBeInTheDocument();
  await user.click(screen.getByRole("button", { name: "Show finished (1)" }));

  expect(router.state.location.search).toMatchObject({ done: true });
  expect(await screen.findByText(taskIdText("MOD-4"))).toBeInTheDocument();
});

test("emptyListWithAFilterOffersToClearIt", async () => {
  const user = userEvent.setup();
  server.use(http.get("*/api/v1/tasks", () => HttpResponse.json({ items: [], next_cursor: "" })));
  const { router } = renderApp("/p/MOD?q=nosuchword");

  expect(await screen.findByText("No tasks match this filter.")).toBeInTheDocument();
  await user.click(screen.getByRole("button", { name: "Clear filter" }));

  // The default query is left out of the URL.
  expect(router.state.location.search).not.toHaveProperty("q", "nosuchword");
  expect(await screen.findByText("No tasks yet.")).toBeInTheDocument();
});

test("emptyProjectHintsAtTheCreateKey", async () => {
  server.use(http.get("*/api/v1/tasks", () => HttpResponse.json({ items: [], next_cursor: "" })));
  renderApp("/p/MOD");

  expect(await screen.findByText("No tasks yet.")).toBeInTheDocument();
  expect(screen.getByText(/to create one/)).toBeInTheDocument();
  const pane = screen.getByText("No tasks yet.").parentElement as HTMLElement;
  expect(within(pane).queryByRole("button", { name: "New task" })).not.toBeInTheDocument();
});

test("emptyProjectOnAPhoneOffersANewTaskButton", async () => {
  mockViewport(390);
  const user = userEvent.setup();
  server.use(http.get("*/api/v1/tasks", () => HttpResponse.json({ items: [], next_cursor: "" })));
  renderApp("/p/MOD");

  await screen.findByText("No tasks yet.");
  expect(screen.queryByText(/to create one/)).not.toBeInTheDocument();
  const pane = screen.getByText("No tasks yet.").parentElement as HTMLElement;
  await user.click(within(pane).getByRole("button", { name: "New task" }));

  expect(await screen.findByRole("dialog")).toBeInTheDocument();
});
