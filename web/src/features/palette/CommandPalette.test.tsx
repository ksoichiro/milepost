import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { delay, http, HttpResponse } from "msw";
import { afterEach, expect, test, vi } from "vitest";
import type { components } from "../../api/schema";
import {
  aiSearches,
  autoStartFixture,
  noAgentDefaults,
  projects,
  savedFilters,
  tasks,
  writes,
} from "../../test/handlers";
import { renderApp } from "../../test/render";
import { server } from "../../test/server";
import { closePalette } from "./paletteState";

// The open flag is module state, so a test that ends with the palette open
// would start the next one with it open.
afterEach(closePalette);

async function waitForRows() {
  const list = await screen.findByRole("listbox", { name: "Tasks" });
  await within(list).findAllByRole("option");
}

async function openPalette(user: ReturnType<typeof userEvent.setup>) {
  await user.keyboard("{Control>}k{/Control}");
  return screen.findByRole("dialog", { name: "Command palette" });
}

test("modKOpensAndEscapeCloses", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD");
  await waitForRows();

  const dialog = await openPalette(user);
  expect(within(dialog).getByRole("combobox")).toHaveFocus();

  await user.keyboard("{Escape}");
  await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
});

test("typingSearchesAfterDebounce", async () => {
  const user = userEvent.setup();
  const queries: string[] = [];
  server.use(
    http.get("*/api/v1/search", ({ request }) => {
      queries.push(new URL(request.url).searchParams.get("q") ?? "");
      const task = tasks[0];
      return HttpResponse.json({
        hits: [{ task, snippet: "Add the \u0002ore\u0003 generation config" }],
      });
    }),
  );
  renderApp("/p/MOD");
  await waitForRows();
  const dialog = await openPalette(user);

  await user.type(within(dialog).getByRole("combobox"), "ore");
  // Typing is faster than the pause, so nothing has been asked yet.
  expect(queries).toEqual([]);

  const option = await within(dialog).findByRole("option", { name: /MOD-1/ });
  expect(queries).toEqual(["ore"]);
  expect(option).toHaveTextContent("MOD");
  expect(option).toHaveTextContent("In Progress");
  const marks = option.querySelectorAll("mark");
  expect(Array.from(marks).map((mark) => mark.textContent)).toEqual(["ore"]);
});

test("enterOpensTheHitAndModEnterOpensItsList", async () => {
  const user = userEvent.setup();
  const { router } = renderApp("/p/FUDA");
  await screen.findByRole("heading", { name: "Tasks" });
  let dialog = await openPalette(user);

  await user.type(within(dialog).getByRole("combobox"), "hammer");
  await within(dialog).findByRole("option", { name: /MOD-2/ });
  await user.keyboard("{Enter}");
  await waitFor(() => expect(router.state.location.pathname).toBe("/p/MOD/tasks/MOD-2"));
  await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());

  await router.navigate({ to: "/p/$prefix", params: { prefix: "FUDA" } });
  dialog = await openPalette(user);
  await user.type(within(dialog).getByRole("combobox"), "hammer");
  await within(dialog).findByRole("option", { name: /MOD-2/ });
  await user.keyboard("{Control>}{Enter}{/Control}");
  await waitFor(() => expect(router.state.location.pathname).toBe("/p/MOD"));
});

test("displayIdEnterNavigatesDirectly", async () => {
  const user = userEvent.setup();
  const { router } = renderApp("/p/MOD");
  await waitForRows();
  const dialog = await openPalette(user);

  await user.type(within(dialog).getByRole("combobox"), "mod-3{Enter}");

  await waitFor(() => expect(router.state.location.pathname).toBe("/p/MOD/tasks/MOD-3"));
});

test("commandSwitchProjectNavigates", async () => {
  const user = userEvent.setup();
  const { router } = renderApp("/p/MOD");
  await waitForRows();
  const dialog = await openPalette(user);

  await user.click(within(dialog).getByRole("option", { name: "Switch project…" }));
  // The list is replaced in place by one entry per project.
  await user.click(await within(dialog).findByRole("option", { name: /FUDA/ }));

  await waitFor(() => expect(router.state.location.pathname).toBe("/p/FUDA"));
  await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
});

test("showBranchStatusCommandOpensTheBranchesPage", async () => {
  const user = userEvent.setup();
  const { router } = renderApp("/p/MOD");
  await waitForRows();
  const dialog = await openPalette(user);

  await user.click(within(dialog).getByRole("option", { name: "Show branch status" }));

  await waitFor(() => expect(router.state.location.pathname).toBe("/p/MOD/branches"));
});

test("showMergedChangesCommandIsHiddenWhenMergedReviewIsOff", async () => {
  const user = userEvent.setup();
  server.use(
    http.get("*/api/v1/projects", () =>
      HttpResponse.json(projects.map((p) => ({ ...p, merged_review_enabled: false }))),
    ),
  );
  renderApp("/p/MOD");
  await waitForRows();
  const dialog = await openPalette(user);
  await within(dialog).findByRole("option", { name: "Show branch status" });
  expect(within(dialog).queryByRole("option", { name: "Show merged changes" })).toBeNull();
});

test("showMergedChangesCommandOpensMergedView", async () => {
  const user = userEvent.setup();
  const { router } = renderApp("/p/MOD");
  await waitForRows();
  const dialog = await openPalette(user);
  await user.click(within(dialog).getByRole("option", { name: "Show merged changes" }));
  await waitFor(() => expect(router.state.location.search).toMatchObject({ view: "merged" }));
  expect(router.state.location.pathname).toBe("/p/MOD/branches");
});

test("goToLabelsCommandOpensTheLabelsPage", async () => {
  const user = userEvent.setup();
  const { router } = renderApp("/p/MOD");
  await waitForRows();
  const dialog = await openPalette(user);

  await user.click(within(dialog).getByRole("option", { name: "Go to Labels" }));

  await waitFor(() => expect(router.state.location.pathname).toBe("/p/MOD/labels"));
});

test("projectCommandsNeedAProjectInTheUrl", async () => {
  const user = userEvent.setup();
  renderApp("/preferences");
  await screen.findByRole("heading", { name: "Preferences" });
  const dialog = await openPalette(user);

  expect(within(dialog).queryByRole("option", { name: "New task" })).not.toBeInTheDocument();
  expect(within(dialog).queryByRole("option", { name: "Milestones" })).not.toBeInTheDocument();
  expect(within(dialog).queryByRole("option", { name: "Go to Labels" })).not.toBeInTheDocument();
  expect(within(dialog).getByRole("option", { name: "Preferences" })).toBeInTheDocument();
});

test("preferencesSectionCommandOpensThatSection", async () => {
  const user = userEvent.setup();
  const { router } = renderApp("/p/MOD/milestones");
  await screen.findByRole("heading", { name: /Milestones/ });
  const dialog = await openPalette(user);

  await user.click(within(dialog).getByRole("option", { name: "Preferences: Server" }));

  await waitFor(() => expect(router.state.location.pathname).toBe("/preferences"));
  expect(router.state.location.hash).toBe("server");
});

test("preferencesSectionEntriesAppearOnceEach", async () => {
  const user = userEvent.setup();
  // Equal React keys are what showed the entries twice, and React only warns.
  const logged = vi.spyOn(console, "error").mockImplementation(() => undefined);
  renderApp("/p/MOD/milestones");
  await screen.findByRole("heading", { name: /Milestones/ });
  const dialog = await openPalette(user);
  await user.keyboard(">Preferences: ");

  const labels = within(dialog)
    .getAllByRole("option")
    .map((option) => option.textContent);
  expect(labels.length).toBeGreaterThan(1);
  expect(new Set(labels).size).toBe(labels.length);
  expect(logged).not.toHaveBeenCalled();
  logged.mockRestore();
});

test("askAboutMilepostNeedsNoProjectAndOpensTheHelpChats", async () => {
  const user = userEvent.setup();
  const { router } = renderApp("/preferences");
  await screen.findByRole("heading", { name: "Preferences" });
  const dialog = await openPalette(user);

  await user.click(within(dialog).getByRole("option", { name: "Ask about milepost" }));

  await waitFor(() => expect(router.state.location.pathname).toBe("/help"));
  expect(router.state.location.search).toEqual({ new: true });
});

test("newTaskCommandStartsTheCreateRow", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD/milestones");
  await screen.findByRole("heading", { name: /Milestones/ });
  const dialog = await openPalette(user);

  await user.click(within(dialog).getByRole("option", { name: "New task" }));

  expect(await screen.findByPlaceholderText("New task title")).toBeInTheDocument();
});

test("toggleThemeCyclesThePreference", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD");
  await waitForRows();
  const dialog = await openPalette(user);

  await user.click(within(dialog).getByRole("option", { name: "Toggle theme" }));

  expect(JSON.parse(localStorage.getItem("milepost.preferences.v1") ?? "{}").theme).toBe("light");
});

test("keyboardShortcutsCommandOpensTheOverlay", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD");
  await waitForRows();
  const dialog = await openPalette(user);

  await user.click(within(dialog).getByRole("option", { name: "Keyboard shortcuts" }));

  expect(await screen.findByRole("dialog", { name: "Keyboard shortcuts" })).toBeInTheDocument();
});

test("listShortcutsDoNotFireWhileTheInputHasFocus", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD");
  await waitForRows();
  const dialog = await openPalette(user);
  const input = within(dialog).getByRole("combobox");

  await user.type(input, "j");

  expect(input).toHaveValue("j");
  const selected = screen
    .getAllByRole("option", { hidden: true })
    .filter(
      (candidate) =>
        candidate.getAttribute("aria-selected") === "true" && !dialog.contains(candidate),
    );
  expect(selected).toEqual([]);
});

test("enterDuringDebounceDoesNotActivateStaleHit", async () => {
  const user = userEvent.setup();
  server.use(
    http.get("*/api/v1/search", async ({ request }) => {
      const q = new URL(request.url).searchParams.get("q") ?? "";
      if (q === "foo") {
        await delay(100);
        return HttpResponse.json({ hits: [{ task: tasks[1], snippet: "foo" }] });
      }
      return HttpResponse.json({ hits: [{ task: tasks[0], snippet: "fo" }] });
    }),
  );
  const { router } = renderApp("/p/MOD");
  await waitForRows();
  const dialog = await openPalette(user);
  const input = within(dialog).getByRole("combobox");

  await user.type(input, "fo");
  await within(dialog).findByRole("option", { name: /MOD-1/ });
  await user.type(input, "o{Enter}");

  // The hit of "fo" is stale now and Enter must not open it.
  expect(router.state.location.pathname).toBe("/p/MOD");
  expect(screen.getByRole("dialog")).toBeInTheDocument();

  await within(dialog).findByRole("option", { name: /MOD-2/ });
  await user.keyboard("{Enter}");
  await waitFor(() => expect(router.state.location.pathname).toBe("/p/MOD/tasks/MOD-2"));
});

test("enterBeforeDebounceDoesNotRunACommand", async () => {
  const user = userEvent.setup();
  const { router } = renderApp("/p/MOD");
  await waitForRows();
  const dialog = await openPalette(user);

  await user.type(within(dialog).getByRole("combobox"), "m{Enter}");

  expect(screen.getByRole("dialog")).toBeInTheDocument();
  expect(router.state.location.pathname).toBe("/p/MOD");
  expect(localStorage.getItem("milepost.preferences.v1")).toBeNull();
});

function settingsWith(override: components["schemas"]["AutoStartOverride"] | null) {
  server.use(
    http.get("*/api/v1/settings", () =>
      HttpResponse.json({
        refine_model: null,
        refine_model_default: null,
        refine_check_model: null,
        refine_check_model_default: "haiku",
        refine_light_model: null,
        refine_light_model_default: "haiku",
        refine_codex_light_model: null,
        refine_codex_light_model_default: "",
        refine_codex_model: null,
        refine_codex_model_default: null,
        refine_codex_check_model: null,
        refine_codex_check_model_default: null,
        refine_auto_start_delay: null,
        refine_auto_start_delay_default: "5m",
        refine_auto_start_limit: null,
        refine_auto_start_limit_default: 1,
        refine_auto_fallbacks: [],
        merge_method: null,
        merge_method_default: "merge",
        launch_template: null,
        launch_template_default: "Work on {id}. Reply in {language}.",
        pr_watch_minutes: 30,
        agent_events_retention_days: 90,
        ...noAgentDefaults,
        ...autoStartFixture,
        agent_auto_start_status: { ...autoStartFixture.agent_auto_start_status, override },
      } satisfies components["schemas"]["Settings"]),
    ),
  );
}

test("autoStartCommandAsksForHoursAndSetsTheOverride", async () => {
  const user = userEvent.setup();
  const bodies: unknown[] = [];
  server.use(
    http.put("*/api/v1/agent-auto-start/override", async ({ request }) => {
      bodies.push(await request.json());
      return HttpResponse.json({
        mode: "off",
        since: "2026-11-02T10:00:00Z",
        until: "2026-11-02T13:00:00Z",
      } satisfies components["schemas"]["AutoStartOverride"]);
    }),
  );
  renderApp("/p/MOD");
  await waitForRows();
  const palette = await openPalette(user);
  await user.type(within(palette).getByRole("combobox"), ">turn off manually");
  await user.click(await within(palette).findByRole("option", { name: /turn off manually/ }));

  const dialog = await screen.findByRole("dialog", { name: "Turn off agent auto start" });
  const hours = within(dialog).getByLabelText(/Hours/);
  await user.clear(hours);
  await user.type(hours, "3");
  await user.click(within(dialog).getByRole("button", { name: "Turn off for 3 hours" }));

  await waitFor(() => expect(bodies).toEqual([{ mode: "off", hours: 3 }]));
  await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
  // 10:00 to 13:00 in the fixture's UTC server zone.
  expect(await screen.findByText("Agent auto start is off until 13:00")).toBeInTheDocument();
  const nextPalette = await openPalette(user);
  await user.type(within(nextPalette).getByRole("combobox"), ">turn on manually");
  await user.click(await within(nextPalette).findByRole("option", { name: /turn on manually/ }));
  const nextDialog = await screen.findByRole("dialog", { name: "Turn on agent auto start" });
  expect(within(nextDialog).getByLabelText(/Hours/)).toHaveValue(3);
});

test("clearManualSettingIsOfferedOnlyDuringAnOverride", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD");
  await waitForRows();
  let palette = await openPalette(user);
  await user.type(within(palette).getByRole("combobox"), ">auto start");
  await within(palette).findByRole("option", { name: /turn on manually/ });
  expect(within(palette).queryByRole("option", { name: /clear manual setting/ })).toBeNull();
  await user.keyboard("{Escape}");
  await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());

  settingsWith({ mode: "on", since: "2026-11-02T09:00:00Z", until: "2026-11-02T15:00:00Z" });
  let cleared = 0;
  server.use(
    http.delete("*/api/v1/agent-auto-start/override", () => {
      cleared += 1;
      return new HttpResponse(null, { status: 204 });
    }),
  );
  // The settings query is cached for the open palette; a fresh render sees the override.
  renderApp("/p/MOD");
  palette = await openPalette(user);
  await user.type(within(palette).getByRole("combobox"), ">clear manual");
  await user.click(await within(palette).findByRole("option", { name: /clear manual setting/ }));
  await waitFor(() => expect(cleared).toBe(1));
  // Two apps are rendered in this test, so each has its own toast host.
  expect(await screen.findAllByText("Manual auto start setting cleared")).not.toHaveLength(0);
});

test("clearManualSettingReportsARefusalWithAToast", async () => {
  const user = userEvent.setup();
  settingsWith({ mode: "on", since: "2026-11-02T09:00:00Z", until: "2026-11-02T15:00:00Z" });
  server.use(
    http.delete("*/api/v1/agent-auto-start/override", () =>
      HttpResponse.json({ title: "Internal Server Error", status: 500 }, { status: 500 }),
    ),
  );
  renderApp("/p/MOD");
  const palette = await openPalette(user);
  await user.type(within(palette).getByRole("combobox"), ">clear manual");
  await user.click(await within(palette).findByRole("option", { name: /clear manual setting/ }));
  expect(await screen.findByRole("alert")).toBeInTheDocument();
});

type AgentChat = components["schemas"]["AgentChat"];

function chatsOf(titles: string[]): AgentChat[] {
  // Newest activity first, as the server sends them.
  return titles.map((title, index) => ({
    id: `c${index + 1}`,
    title,
    state: "idle",
    badge: "your_turn",
    done: false,
    created_at: "2026-11-01T09:00:00Z",
    updated_at: `2026-11-01T1${9 - index}:00:00Z`,
  }));
}

test("askCommandOpensTheNewChatForm", async () => {
  const user = userEvent.setup();
  const { router } = renderApp("/p/MOD");
  await waitForRows();
  const dialog = await openPalette(user);

  await user.type(within(dialog).getByRole("combobox"), ">ask");
  await user.click(await within(dialog).findByRole("option", { name: "Ask about this project" }));

  await waitFor(() => expect(router.state.location.pathname).toBe("/p/MOD/ask"));
  expect(router.state.location.search).toEqual({ new: true });
  await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
});

test("suggestIdeasCommandOpensTheNewChatFormWithThePicker", async () => {
  const user = userEvent.setup();
  const { router } = renderApp("/p/MOD");
  await waitForRows();
  const dialog = await openPalette(user);

  await user.type(within(dialog).getByRole("combobox"), ">suggest");
  await user.click(
    await within(dialog).findByRole("option", { name: "Suggest ideas for this project" }),
  );

  await waitFor(() => expect(router.state.location.pathname).toBe("/p/MOD/ask"));
  expect(router.state.location.search).toEqual({ new: true, suggest: true });
  expect(await screen.findByRole("group", { name: "Direction" })).toBeInTheDocument();
});

test("suggestIdeasCommandOpensThePickerOfAFormThatIsAlreadyOpen", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD/ask?new=true");
  await screen.findByRole("textbox", { name: "Question" });
  expect(screen.queryByRole("group", { name: "Direction" })).not.toBeInTheDocument();
  const dialog = await openPalette(user);

  await user.type(within(dialog).getByRole("combobox"), ">suggest");
  await user.click(
    await within(dialog).findByRole("option", { name: "Suggest ideas for this project" }),
  );

  expect(await screen.findByRole("group", { name: "Direction" })).toBeInTheDocument();
});

test("askCommandNeedsAProject", async () => {
  const user = userEvent.setup();
  renderApp("/preferences");
  await screen.findByRole("heading", { name: "Preferences" });
  const dialog = await openPalette(user);

  expect(within(dialog).getByRole("option", { name: "Preferences" })).toBeInTheDocument();
  expect(
    within(dialog).queryByRole("option", { name: "Ask about this project" }),
  ).not.toBeInTheDocument();
});

test("openChatCommandsListTheThreeMostRecentChats", async () => {
  const user = userEvent.setup();
  server.use(
    http.get("*/api/v1/projects/MOD/chats", () =>
      HttpResponse.json({ items: chatsOf(["Fourth", "Third", "Second", "First"]) }),
    ),
  );
  const { router } = renderApp("/p/MOD");
  await waitForRows();
  const dialog = await openPalette(user);

  await within(dialog).findByRole("option", { name: "Open chat: Fourth" });
  const labels = within(dialog)
    .getAllByRole("option")
    .map((option) => option.textContent)
    .filter((text) => text?.startsWith("Open chat: "));
  expect(labels).toEqual(["Open chat: Fourth", "Open chat: Third", "Open chat: Second"]);

  await user.type(within(dialog).getByRole("combobox"), ">third");
  await user.click(await within(dialog).findByRole("option", { name: "Open chat: Third" }));
  await waitFor(() => expect(router.state.location.pathname).toBe("/p/MOD/ask/c2"));
});

test("typingATitleFindsChatsBeyondTheThreeMostRecent", async () => {
  const user = userEvent.setup();
  server.use(
    http.get("*/api/v1/projects/MOD/chats", () =>
      HttpResponse.json({ items: chatsOf(["Fourth", "Third", "Second", "First"]) }),
    ),
  );
  const { router } = renderApp("/p/MOD");
  await waitForRows();
  const dialog = await openPalette(user);
  await within(dialog).findByRole("option", { name: "Open chat: Fourth" });
  expect(
    within(dialog).queryByRole("option", { name: "Open chat: First" }),
  ).not.toBeInTheDocument();

  await user.type(within(dialog).getByRole("combobox"), ">first");
  await user.click(await within(dialog).findByRole("option", { name: "Open chat: First" }));
  await waitFor(() => expect(router.state.location.pathname).toBe("/p/MOD/ask/c4"));
});

test("addToInboxIsOfferedOnlyWithAnInbox", async () => {
  const user = userEvent.setup();
  renderApp("/preferences");
  await screen.findByRole("heading", { name: "Preferences" });
  const dialog = await openPalette(user);

  expect(within(dialog).queryByRole("option", { name: "Add to inbox" })).not.toBeInTheDocument();
});

test("addToInboxCreatesTheTaskInTheInboxFromAnyPage", async () => {
  const milepost = projects.find((project) => project.prefix === "FUDA");
  if (milepost) milepost.inbox = true;
  const user = userEvent.setup();
  const { router } = renderApp("/preferences");
  await screen.findByRole("heading", { name: "Preferences" });
  const dialog = await openPalette(user);

  await user.click(within(dialog).getByRole("option", { name: "Add to inbox" }));
  const sheet = await screen.findByRole("dialog", { name: "New task in milepost" });
  await user.type(within(sheet).getByLabelText("Title"), "https://example.com/thread{Enter}");

  await waitFor(() =>
    expect(writes).toContainEqual({
      method: "POST",
      id: "FUDA",
      body: { title: "https://example.com/thread" },
    }),
  );
  await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
  // The owner stays where they were.
  expect(router.state.location.pathname).toBe("/preferences");
});

test("savedFilterCommandAppliesTheQueryToTheList", async () => {
  savedFilters.push({
    id: "01FILTER0",
    name: "Bugs",
    query: "label:bug",
    text: "",
    judge: false,
    created_at: "2026-11-28T00:00:00Z",
    updated_at: "2026-11-28T00:00:00Z",
  });
  const user = userEvent.setup();
  const { router } = renderApp("/p/MOD/labels");
  await screen.findByRole("heading", { name: /Labels/ });
  const dialog = await openPalette(user);

  await user.click(await within(dialog).findByRole("option", { name: "Filter: Bugs" }));

  await waitFor(() => expect(router.state.location.pathname).toBe("/p/MOD"));
  expect(router.state.location.search).toMatchObject({ q: "label:bug" });
});

test("savedAISearchCommandRunsTheAIAgain", async () => {
  savedFilters.push({
    id: "01FILTER0",
    name: "Tools",
    query: "open:true",
    text: "open tasks about tools",
    judge: true,
    created_at: "2026-11-28T00:00:00Z",
    updated_at: "2026-11-28T00:00:00Z",
  });
  const user = userEvent.setup();
  const { router } = renderApp("/p/MOD/labels");
  await screen.findByRole("heading", { name: /Labels/ });
  const dialog = await openPalette(user);

  await user.click(await within(dialog).findByRole("option", { name: "Filter: Tools" }));

  await waitFor(() => expect(router.state.location.pathname).toBe("/p/MOD"));
  expect(writes).toContainEqual({
    method: "POST",
    id: "MOD/ai-searches",
    body: { text: "open tasks about tools", saved_filter_id: "01FILTER0" },
  });
  expect(router.state.location.search).toMatchObject({ ai: aiSearches[0]?.id });
});

function seedRecent(ids: string[]) {
  localStorage.setItem(
    "milepost.recentTasks",
    JSON.stringify(ids.map((displayId) => ({ displayId, prefix: displayId.split("-")[0] }))),
  );
}

test("emptyPaletteListsRecentTasksBeforeCommands", async () => {
  const user = userEvent.setup();
  seedRecent(["MOD-2", "MOD-1"]);
  const { router } = renderApp("/p/MOD");
  await waitForRows();
  const dialog = await openPalette(user);

  const options = await within(dialog).findAllByRole("option");
  await waitFor(() => expect(within(dialog).getAllByRole("option")[0]).toHaveTextContent("MOD-2"));
  const rows = within(dialog).getAllByRole("option");
  expect(rows[1]).toHaveTextContent("MOD-1");
  expect(within(dialog).getByText("Recent tasks")).toBeInTheDocument();
  expect(options.length).toBeGreaterThan(2);

  await user.click(rows[1] as HTMLElement);
  await waitFor(() => expect(router.state.location.pathname).toBe("/p/MOD/tasks/MOD-1"));
});

test("typingHidesRecentTasks", async () => {
  const user = userEvent.setup();
  seedRecent(["MOD-2"]);
  renderApp("/p/MOD");
  await waitForRows();
  const dialog = await openPalette(user);
  await within(dialog).findByText("Recent tasks");

  await user.type(within(dialog).getByRole("combobox"), "x");
  expect(within(dialog).queryByText("Recent tasks")).not.toBeInTheDocument();
});

test("recentTaskThatNoLongerExistsIsDropped", async () => {
  const user = userEvent.setup();
  seedRecent(["MOD-999", "MOD-1"]);
  renderApp("/p/MOD");
  await waitForRows();
  const dialog = await openPalette(user);

  await waitFor(() => {
    const stored = JSON.parse(localStorage.getItem("milepost.recentTasks") ?? "[]");
    expect(stored).toEqual([{ displayId: "MOD-1", prefix: "MOD" }]);
  });
  expect(within(dialog).queryByRole("option", { name: /MOD-999/ })).not.toBeInTheDocument();
});

test("openingATaskRemembersIt", async () => {
  renderApp("/p/MOD/tasks/MOD-2");
  await waitFor(() =>
    expect(JSON.parse(localStorage.getItem("milepost.recentTasks") ?? "[]")).toEqual([
      { displayId: "MOD-2", prefix: "MOD" },
    ]),
  );
});

test("typedTextListsOnlyTaskHitsNotCommands", async () => {
  const user = userEvent.setup();
  server.use(
    http.get("*/api/v1/search", () =>
      HttpResponse.json({ hits: [{ task: tasks[0], snippet: "New project" }] }),
    ),
  );
  renderApp("/p/MOD");
  await waitForRows();
  const dialog = await openPalette(user);

  await user.type(within(dialog).getByRole("combobox"), "New project");

  await within(dialog).findByRole("option", { name: /MOD-1/ });
  expect(within(dialog).queryByRole("option", { name: "New project" })).not.toBeInTheDocument();
  expect(within(dialog).queryByText("Commands")).not.toBeInTheDocument();
});

test("commandPrefixListsOnlyCommandsAndEnterRunsTheFirst", async () => {
  const user = userEvent.setup();
  const queries: string[] = [];
  server.use(
    http.get("*/api/v1/search", ({ request }) => {
      queries.push(new URL(request.url).searchParams.get("q") ?? "");
      return HttpResponse.json({ hits: [{ task: tasks[0], snippet: "New project" }] });
    }),
  );
  seedRecent(["MOD-2"]);
  renderApp("/p/MOD");
  await waitForRows();
  const dialog = await openPalette(user);

  // No pause before Enter: commands do not wait for a search.
  await user.type(within(dialog).getByRole("combobox"), "> new project{Enter}");

  expect(await screen.findByRole("dialog", { name: "Create a project" })).toBeInTheDocument();
  expect(queries).toEqual([]);
});

test("commandPrefixHidesRecentTasksAndHits", async () => {
  const user = userEvent.setup();
  seedRecent(["MOD-2"]);
  renderApp("/p/MOD");
  await waitForRows();
  const dialog = await openPalette(user);
  await within(dialog).findByText("Recent tasks");

  await user.type(within(dialog).getByRole("combobox"), ">");

  expect(within(dialog).queryByText("Recent tasks")).not.toBeInTheDocument();
  const options = within(dialog).getAllByRole("option");
  expect(options[0]).toHaveTextContent("Switch project…");
  expect(options.some((option) => option.textContent?.includes("MOD-2"))).toBe(false);
});

test("modShiftKOpensThePaletteInCommandMode", async () => {
  const user = userEvent.setup();
  seedRecent(["MOD-2"]);
  renderApp("/p/MOD");
  await waitForRows();

  await user.keyboard("{Control>}{Shift>}K{/Shift}{/Control}");
  const dialog = await screen.findByRole("dialog", { name: "Command palette" });
  const input = within(dialog).getByRole("combobox");

  expect(input).toHaveValue(">");
  expect(within(dialog).queryByText("Recent tasks")).not.toBeInTheDocument();
  await user.type(input, "toggle theme{Enter}");
  expect(JSON.parse(localStorage.getItem("milepost.preferences.v1") ?? "{}").theme).toBe("light");
});

test("modShiftKInThePaletteSwitchesTheTextToCommands", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD");
  await waitForRows();
  const dialog = await openPalette(user);
  const input = within(dialog).getByRole("combobox");

  await user.type(input, "theme");
  await user.keyboard("{Control>}{Shift>}K{/Shift}{/Control}");

  expect(input).toHaveValue(">theme");
  expect(within(dialog).getByRole("option", { name: "Toggle theme" })).toBeInTheDocument();
});

test("noHitsHintsAtTheCommandPrefix", async () => {
  const user = userEvent.setup();
  server.use(http.get("*/api/v1/search", () => HttpResponse.json({ hits: [] })));
  renderApp("/p/MOD");
  await waitForRows();
  const dialog = await openPalette(user);

  await user.type(within(dialog).getByRole("combobox"), "zzz");

  expect(await within(dialog).findByText(/No matching tasks/)).toBeInTheDocument();
});
