import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import type { components } from "../../api/schema";
import { renderWithProviders } from "../../test/render";
import { server } from "../../test/server";
import { mockViewport } from "../../test/viewport";
import { ChatListPane } from "./ChatListPane";

type AgentChat = components["schemas"]["AgentChat"];

const ago = (minutes: number) => new Date(Date.now() - minutes * 60_000).toISOString();

const chats: AgentChat[] = [
  {
    id: "c1",
    title: "Older question",
    state: "idle",
    badge: "your_turn",
    done: false,
    created_at: ago(300),
    updated_at: ago(120),
  },
  {
    id: "c2",
    title: "Newer question",
    state: "running",
    badge: "working",
    done: false,
    created_at: ago(10),
    updated_at: ago(5),
  },
];

let renames: unknown[] = [];
let deletes: string[] = [];

beforeEach(() => {
  renames = [];
  deletes = [];
  server.use(
    http.get("*/api/v1/projects/MOD/chats", () => HttpResponse.json({ items: chats })),
    http.patch("*/api/v1/agent-sessions/:sid", async ({ params, request }) => {
      renames.push({ sid: params.sid, ...((await request.json()) as object) });
      return HttpResponse.json({ id: params.sid });
    }),
    http.delete("*/api/v1/agent-sessions/:sid", ({ params }) => {
      deletes.push(String(params.sid));
      return new HttpResponse(null, { status: 204 });
    }),
  );
});

afterEach(() => {
  vi.restoreAllMocks();
});

// renderWithProviders types its result as a union; with a route it always
// carries the router.
function withRouter<T extends object>(view: T): Extract<T, { router: unknown }> {
  if (!("router" in view)) throw new Error("rendered without a router");
  return view as Extract<T, { router: unknown }>;
}

function renderPane(selected?: string) {
  return withRouter(
    renderWithProviders(<ChatListPane prefix="MOD" selected={selected} />, {
      route: selected === undefined ? "/p/MOD/ask" : `/p/MOD/ask/${selected}`,
    }),
  );
}

test("listsChatsNewestFirstWithBadgeAndTime", async () => {
  renderPane();
  const list = await screen.findByRole("list", { name: "Chats" });
  await within(list).findByText("Newer question");
  const rows = within(list).getAllByRole("listitem");
  expect(rows.map((row) => within(row).getByRole("link").textContent)).toEqual([
    expect.stringContaining("Newer question"),
    expect.stringContaining("Older question"),
  ]);
  expect(within(rows[0]!).getByLabelText("Working")).toBeInTheDocument();
  expect(within(rows[0]!).getByText("5m ago")).toBeInTheDocument();
  expect(within(rows[1]!).getByLabelText("Your turn")).toBeInTheDocument();
  expect(within(rows[1]!).getByText("2h ago")).toBeInTheDocument();
  expect(within(rows[0]!).getByRole("link")).toHaveAttribute("href", "/p/MOD/ask/c2");
});

test("showsNoBadgeForAStoppedChat", async () => {
  server.use(
    http.get("*/api/v1/projects/MOD/chats", () =>
      HttpResponse.json({
        items: [
          {
            id: "c3",
            title: "Ended question",
            state: "stopped",
            badge: "",
            done: false,
            created_at: ago(60),
            updated_at: ago(30),
          },
        ],
      }),
    ),
  );
  renderPane();
  const list = await screen.findByRole("list", { name: "Chats" });
  const row = (await within(list).findByText("Ended question")).closest("li")!;
  expect(within(row).queryByTitle(/^Agent: /)).toBeNull();
  expect(within(row).getByText("30m ago")).toBeInTheDocument();
});

test("marksTheSelectedChat", async () => {
  renderPane("c1");
  const link = await screen.findByRole("link", { name: /Older question/ });
  expect(link).toHaveAttribute("aria-current", "page");
  expect(screen.getByRole("link", { name: /Newer question/ })).not.toHaveAttribute("aria-current");
});

test("newChatOpensTheForm", async () => {
  const user = userEvent.setup();
  const { router } = renderPane("c1");
  await user.click(await screen.findByRole("button", { name: "New chat" }));
  await waitFor(() => expect(router.state.location.pathname).toBe("/p/MOD/ask"));
});

test("phoneNewChatIsAFabThatOpensTheForm", async () => {
  mockViewport(390);
  const user = userEvent.setup();
  const { router } = renderPane("c1");
  const buttons = await screen.findAllByRole("button", { name: "New chat" });
  expect(buttons).toHaveLength(1);
  expect(buttons[0]).toHaveAttribute("data-fab");
  await user.click(buttons[0]!);
  await waitFor(() => expect(router.state.location.pathname).toBe("/p/MOD/ask"));
  expect(router.state.location.search).toEqual({ new: true });
});

test("desktopNewChatIsNotAFab", async () => {
  renderPane("c1");
  expect(await screen.findByRole("button", { name: "New chat" })).not.toHaveAttribute("data-fab");
});

test("renamesFromTheRowMenu", async () => {
  const user = userEvent.setup();
  renderPane();
  await user.click(await screen.findByRole("button", { name: "Actions for Older question" }));
  await user.click(await screen.findByRole("menuitem", { name: "Rename" }));
  const input = screen.getByRole("textbox", { name: "Chat title" });
  expect(input).toHaveValue("Older question");
  await user.clear(input);
  await user.type(input, "Renamed{Enter}");
  await waitFor(() => expect(renames).toEqual([{ sid: "c1", title: "Renamed" }]));
});

test("marksAChatDoneAndReopensIt", async () => {
  const user = userEvent.setup();
  server.use(
    http.get("*/api/v1/projects/MOD/chats", () =>
      HttpResponse.json({
        items: [{ ...chats[0]!, badge: "", done: true }, chats[1]],
      }),
    ),
  );
  renderPane();
  await user.click(await screen.findByRole("button", { name: "Actions for Newer question" }));
  await user.click(await screen.findByRole("menuitem", { name: "Mark done" }));
  await waitFor(() => expect(renames).toEqual([{ sid: "c2", done: true }]));
  await user.click(await screen.findByRole("button", { name: "Actions for Older question" }));
  await user.click(await screen.findByRole("menuitem", { name: "Reopen" }));
  await waitFor(() => expect(renames).toContainEqual({ sid: "c1", done: false }));
});

test("deleteConfirmsFirst", async () => {
  const user = userEvent.setup();
  const confirm = vi.spyOn(window, "confirm").mockReturnValueOnce(false).mockReturnValueOnce(true);
  renderPane();
  await user.click(await screen.findByRole("button", { name: "Actions for Older question" }));
  await user.click(await screen.findByRole("menuitem", { name: "Delete" }));
  expect(confirm).toHaveBeenCalledTimes(1);
  expect(deletes).toEqual([]);

  await user.click(screen.getByRole("button", { name: "Actions for Older question" }));
  await user.click(await screen.findByRole("menuitem", { name: "Delete" }));
  await waitFor(() => expect(deletes).toEqual(["c1"]));
});

test("deletingTheOpenChatGoesBackToTheForm", async () => {
  const user = userEvent.setup();
  vi.spyOn(window, "confirm").mockReturnValue(true);
  const { router } = renderPane("c1");
  await user.click(await screen.findByRole("button", { name: "Actions for Older question" }));
  await user.click(await screen.findByRole("menuitem", { name: "Delete" }));
  await waitFor(() => expect(router.state.location.pathname).toBe("/p/MOD/ask"));
});

test("taskChatRowLinksToTheTaskAskTab", async () => {
  server.use(
    http.get("*/api/v1/projects/MOD/chats", () =>
      HttpResponse.json({
        items: [{ ...chats[0], task: "MOD-1" }, chats[1]],
      }),
    ),
  );
  renderPane();
  const list = await screen.findByRole("list", { name: "Chats" });
  const rows = await within(list).findAllByRole("listitem");
  const taskRow = rows.find((row) => within(row).queryByText("Older question"))!;
  const plainRow = rows.find((row) => within(row).queryByText("Newer question"))!;

  const link = within(taskRow).getByRole("link", { name: "MOD-1" });
  expect(link.getAttribute("href")).toContain("tab=ask");
  expect(link.getAttribute("href")).toContain(`session=${chats[0]!.id}`);
  expect(within(plainRow).getAllByRole("link")).toHaveLength(1);
});

test("helpListShowsTheHelpChatsAndLinksUnderHelp", async () => {
  server.use(http.get("*/api/v1/help-chats", () => HttpResponse.json({ items: chats })));
  const { router } = withRouter(renderWithProviders(<ChatListPane />, { route: "/help" }));
  expect(await screen.findByRole("heading", { name: "Ask about milepost" })).toBeInTheDocument();
  const list = await screen.findByRole("list", { name: "Chats" });
  const link = await within(list).findByRole("link", { name: /Newer question/ });
  expect(link).toHaveAttribute("href", "/help/c2");
  const user = userEvent.setup();
  await user.click(screen.getByRole("button", { name: "New chat" }));
  await waitFor(() => expect(router.state.location.pathname).toBe("/help"));
  expect(router.state.location.search).toEqual({ new: true });
});

const searchChats: AgentChat[] = [
  { ...chats[0]!, task: "MOD-7" },
  { ...chats[1]!, done: true },
  { ...chats[1]!, id: "c3", title: "Third thing", updated_at: ago(1) },
];

function useSearchHandlers(bodyMatches: string[] = []) {
  const queries: string[] = [];
  server.use(
    http.get("*/api/v1/projects/MOD/chats", ({ request }) => {
      const q = new URL(request.url).searchParams.get("q");
      if (q === null) return HttpResponse.json({ items: searchChats });
      queries.push(q);
      return HttpResponse.json({ items: searchChats.filter((c) => bodyMatches.includes(c.id)) });
    }),
  );
  return queries;
}

async function visibleTitles() {
  const list = await screen.findByRole("list", { name: "Chats" });
  return within(list)
    .getAllByRole("listitem")
    .map((row) => within(row).getAllByRole("link")[0]!.textContent);
}

test("searchFiltersByTitleAndTaskIdIncludingDoneChats", async () => {
  useSearchHandlers();
  const user = userEvent.setup();
  renderPane();
  await screen.findByText("Third thing");
  const box = screen.getByRole("searchbox", { name: "Search chats" });
  await user.type(box, "NEWER");
  await waitFor(async () => expect(await visibleTitles()).toHaveLength(1));
  expect((await visibleTitles())[0]).toContain("Newer question");
  await user.clear(box);
  await user.type(box, "mod-7");
  await waitFor(async () => expect(await visibleTitles()).toHaveLength(1));
  expect((await visibleTitles())[0]).toContain("Older question");
  await user.clear(box);
  await waitFor(async () => expect(await visibleTitles()).toHaveLength(3));
});

test("searchShowsAMessageWhenNothingMatches", async () => {
  useSearchHandlers();
  const user = userEvent.setup();
  renderPane();
  await user.type(await screen.findByRole("searchbox", { name: "Search chats" }), "zzz");
  expect(await screen.findByText("No chats match.")).toBeInTheDocument();
  expect(screen.queryByRole("list", { name: "Chats" })).toBeNull();
});

test("searchAddsChatsWhoseConversationMatches", async () => {
  const queries = useSearchHandlers(["c3"]);
  const user = userEvent.setup();
  renderPane();
  await screen.findByText("Third thing");
  await user.type(screen.getByRole("searchbox", { name: "Search chats" }), "needle");
  await waitFor(async () => expect(await visibleTitles()).toHaveLength(1));
  expect((await visibleTitles())[0]).toContain("Third thing");
  // Typing is debounced: one request for the whole word.
  expect(queries).toEqual(["needle"]);
});

test("searchWorksOnTheHelpList", async () => {
  server.use(
    http.get("*/api/v1/help-chats", ({ request }) => {
      const q = new URL(request.url).searchParams.get("q");
      return HttpResponse.json({ items: q === "body" ? [chats[0]] : chats });
    }),
  );
  const user = userEvent.setup();
  renderWithProviders(<ChatListPane />, { route: "/help" });
  await screen.findByText("Newer question");
  await user.type(screen.getByRole("searchbox", { name: "Search chats" }), "body");
  await waitFor(async () => expect(await visibleTitles()).toHaveLength(1));
  expect((await visibleTitles())[0]).toContain("Older question");
});
