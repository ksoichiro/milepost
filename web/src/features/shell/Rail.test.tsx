import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import { expect, test, vi } from "vitest";
import { projects } from "../../test/handlers";
import { renderWithProviders } from "../../test/render";
import { server } from "../../test/server";
import { Rail } from "./Rail";

// The label comes from a meta tag read once at import, so the test fixes it here.
vi.mock("../../lib/base", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../../lib/base")>()),
  instanceLabel: "pv",
}));

// The label sits in the rail, not over the screen content, so it cannot cover
// the toolbar or the detail header on the right.
test("showsTheInstanceLabelInTheRailWithAFullTitle", async () => {
  renderWithProviders(<Rail currentPrefix="MOD" />, { route: "/p/MOD" });

  const badge = await screen.findByTestId("instance-badge");
  expect(badge).toHaveTextContent("pv");
  expect(badge).toHaveAttribute("title", "pv");
  expect(badge.closest("aside")).not.toBeNull();
});

// The projects sit in a menu behind one button, so the rail keeps the same
// height however many projects there are.
async function openProjects() {
  const user = userEvent.setup();
  const nav = await screen.findByRole("navigation", { name: "Projects" });
  await user.click(await within(nav).findByRole("button", { name: /Minecraft mod|^Projects/ }));
  return { user, menu: await screen.findByRole("menu") };
}

test("keepsTheProjectRowsInAMenuBehindOneButton", async () => {
  renderWithProviders(<Rail currentPrefix="MOD" />, { route: "/p/MOD" });

  const nav = await screen.findByRole("navigation", { name: "Projects" });
  const button = await within(nav).findByRole("button", { name: "Project: Minecraft mod" });
  expect(button).toHaveTextContent("MOD");
  expect(within(nav).queryByRole("link")).toBeNull();
  expect(screen.queryByRole("menu")).toBeNull();

  const { menu } = await openProjects();
  expect(within(menu).getAllByRole("menuitem")).toHaveLength(2);
});

test("readsProjectsWithoutACurrentProject", async () => {
  renderWithProviders(<Rail />, { route: "/preferences" });

  const nav = await screen.findByRole("navigation", { name: "Projects" });
  expect(await within(nav).findByRole("button", { name: "Projects" })).toBeInTheDocument();
});

test("rendersProjectsWithOpenCounts", async () => {
  renderWithProviders(<Rail currentPrefix="MOD" />, { route: "/p/MOD" });

  const { menu: projects } = await openProjects();
  const mod = within(projects).getByRole("menuitem", { name: /MOD/ });
  const milepost = within(projects).getByRole("menuitem", { name: /FUDA/ });
  expect(within(mod).getByTestId("open-count")).toHaveTextContent("3");
  expect(within(milepost).getByTestId("open-count")).toHaveTextContent("0");
  expect(mod).toHaveAttribute("href", "/p/MOD");
});

test("marksCurrentProject", async () => {
  renderWithProviders(<Rail currentPrefix="MOD" />, { route: "/p/MOD/milestones" });

  const { user, menu: projects } = await openProjects();
  const mod = within(projects).getByRole("menuitem", { name: /MOD/ });
  expect(mod).toHaveAttribute("aria-current", "page");
  // The menu opens on the current project, so a long list starts scrolled to it.
  await waitFor(() => expect(mod).toHaveFocus());
  expect(within(projects).getByRole("menuitem", { name: /FUDA/ })).not.toHaveAttribute(
    "aria-current",
  );
  // Escape closes the menu without switching projects.
  await user.keyboard("{Escape}");
  expect(screen.queryByRole("menu")).toBeNull();

  const sections = screen.getByRole("navigation", { name: "Project sections" });
  expect(within(sections).getByRole("link", { name: /Milestones/ })).toHaveAttribute(
    "href",
    "/p/MOD/milestones",
  );
});

test("placesLabelsAndSchedulesAfterMilestonesAndRefineBeforeSettings", async () => {
  renderWithProviders(<Rail currentPrefix="MOD" />, { route: "/p/MOD" });

  const sections = await screen.findByRole("navigation", { name: "Project sections" });
  const labels = within(sections)
    .getAllByRole("link")
    .map((link) => link.textContent);
  expect(labels).toEqual([
    "Tasks",
    "Milestones",
    "Labels",
    "Schedules",
    "Branches",
    "Merged",
    "Ask",
    "Refine",
    "Settings",
  ]);
  expect(within(sections).getByRole("link", { name: "Ask" })).toHaveAttribute("href", "/p/MOD/ask");
});

test("marksBranchesCurrentOnItsPage", async () => {
  renderWithProviders(<Rail currentPrefix="MOD" />, { route: "/p/MOD/branches" });

  const sections = await screen.findByRole("navigation", { name: "Project sections" });
  const branches = within(sections).getByRole("link", { name: "Branches" });
  expect(branches).toHaveAttribute("href", "/p/MOD/branches");
  expect(branches).toHaveAttribute("aria-current", "page");
  expect(within(sections).getByRole("link", { name: "Tasks" })).not.toHaveAttribute("aria-current");
});

test("marksSchedulesCurrentOnItsPage", async () => {
  renderWithProviders(<Rail currentPrefix="MOD" />, { route: "/p/MOD/schedules" });

  const sections = await screen.findByRole("navigation", { name: "Project sections" });
  const schedules = within(sections).getByRole("link", { name: "Schedules" });
  expect(schedules).toHaveAttribute("href", "/p/MOD/schedules");
  expect(schedules).toHaveAttribute("aria-current", "page");
  expect(within(sections).getByRole("link", { name: "Tasks" })).not.toHaveAttribute("aria-current");
});

test("marksRefineCurrentOnItsPage", async () => {
  renderWithProviders(<Rail currentPrefix="MOD" />, { route: "/p/MOD/refine" });

  const sections = await screen.findByRole("navigation", { name: "Project sections" });
  const refine = within(sections).getByRole("link", { name: "Refine" });
  expect(refine).toHaveAttribute("href", "/p/MOD/refine");
  expect(refine).toHaveAttribute("aria-current", "page");
  expect(within(sections).getByRole("link", { name: "Tasks" })).not.toHaveAttribute("aria-current");
});

test.each(["/p/MOD/ask", "/p/MOD/ask/s1"])("marksAskCurrentOn %s", async (route) => {
  renderWithProviders(<Rail currentPrefix="MOD" />, { route });

  const sections = await screen.findByRole("navigation", { name: "Project sections" });
  expect(within(sections).getByRole("link", { name: "Ask" })).toHaveAttribute(
    "aria-current",
    "page",
  );
  expect(within(sections).getByRole("link", { name: "Tasks" })).not.toHaveAttribute("aria-current");
});

test("showsServerVersionAtTheBottom", async () => {
  renderWithProviders(<Rail version="5d3ae9e" />, { route: "/" });

  expect(await screen.findByTestId("server-version")).toHaveTextContent("5d3ae9e");
});

test("showsTheServerVersionFromTheCompactRailIcon", async () => {
  const user = userEvent.setup();
  renderWithProviders(<Rail version="5d3ae9e" />, { route: "/" });

  await screen.findByRole("navigation", { name: "Projects" });
  await user.hover(screen.getByRole("button", { name: "Show server version" }));
  expect(await screen.findByText("Server version 5d3ae9e")).toBeInTheDocument();
});

test("omitsVersionWhenUnknown", async () => {
  renderWithProviders(<Rail version={null} />, { route: "/" });

  await screen.findByRole("navigation", { name: "Projects" });
  expect(screen.queryByTestId("server-version")).toBeNull();
});

function attention(items: { kind: "task" | "chat"; prefix: string; badge: string }[]) {
  server.use(
    http.get("*/api/v1/agent-sessions/attention", () =>
      HttpResponse.json({
        items: items.map((item, i) => ({
          session_id: `s${i}`,
          kind: item.kind,
          display_id: item.kind === "task" ? `${item.prefix}-${i}` : "",
          project_prefix: item.prefix,
          title: "t",
          badge: item.badge,
          question: false,
          reason: "",
          resume_at: null,
        })),
      }),
    ),
  );
}

test("showsNeedsYouCountsOnTasksAndAskOfTheCurrentProjectOnly", async () => {
  attention([
    { kind: "chat", prefix: "MOD", badge: "needs_you" },
    { kind: "chat", prefix: "MOD", badge: "failed" },
    { kind: "task", prefix: "MOD", badge: "needs_you" },
    { kind: "task", prefix: "MOD", badge: "your_turn" },
    { kind: "task", prefix: "MOD", badge: "working" },
    { kind: "task", prefix: "FUDA", badge: "needs_you" },
  ]);
  renderWithProviders(<Rail currentPrefix="MOD" />, { route: "/p/MOD" });

  const sections = await screen.findByRole("navigation", { name: "Project sections" });
  const ask = within(sections).getByRole("link", { name: /^Ask/ });
  expect(await within(ask).findByLabelText("Needs you: 2")).toHaveTextContent("2");
  const tasks = within(sections).getByRole("link", { name: /^Tasks/ });
  expect(within(tasks).getByLabelText("Needs you: 1")).toBeInTheDocument();
  expect(within(sections).getByRole("link", { name: "Milestones" })).toBeInTheDocument();
});

test("countsAChatAnswerToReadOnAsk", async () => {
  attention([
    { kind: "chat", prefix: "MOD", badge: "your_turn" },
    { kind: "chat", prefix: "MOD", badge: "needs_you" },
    { kind: "task", prefix: "MOD", badge: "your_turn" },
  ]);
  renderWithProviders(<Rail currentPrefix="MOD" />, { route: "/p/MOD" });

  const sections = await screen.findByRole("navigation", { name: "Project sections" });
  const ask = within(sections).getByRole("link", { name: /^Ask/ });
  expect(await within(ask).findByLabelText("Needs you: 2")).toHaveTextContent("2");
});

test("showsNeedsYouCountsOnEveryProjectRow", async () => {
  attention([
    { kind: "chat", prefix: "MOD", badge: "needs_you" },
    { kind: "task", prefix: "FUDA", badge: "needs_you" },
    { kind: "task", prefix: "FUDA", badge: "failed" },
  ]);
  renderWithProviders(<Rail currentPrefix="MOD" />, { route: "/p/MOD" });

  // The current project's own sessions show on Tasks and Ask, so the button
  // counts only the other projects.
  const nav = await screen.findByRole("navigation", { name: "Projects" });
  expect(await within(nav).findByLabelText("Needs you in other projects: 2")).toHaveTextContent(
    "2",
  );

  const { menu: projects } = await openProjects();
  const mod = within(projects).getByRole("menuitem", { name: /MOD/ });
  expect(await within(mod).findByLabelText("Needs you: 1")).toBeInTheDocument();
  expect(within(projects).getByRole("menuitem", { name: /FUDA/ })).toHaveTextContent(/2/);
  expect(within(projects).getByLabelText("Needs you: 2")).toBeInTheDocument();
});

test("countsEveryProjectOnTheButtonWithoutACurrentProject", async () => {
  attention([
    { kind: "chat", prefix: "MOD", badge: "needs_you" },
    { kind: "task", prefix: "FUDA", badge: "needs_you" },
  ]);
  renderWithProviders(<Rail />, { route: "/preferences" });

  const nav = await screen.findByRole("navigation", { name: "Projects" });
  expect(await within(nav).findByLabelText("Needs you: 2")).toHaveTextContent("2");
});

test("showsWorkingButNoNeedsYouBadgeWhenOnlyWorking", async () => {
  attention([{ kind: "task", prefix: "MOD", badge: "working" }]);
  renderWithProviders(<Rail currentPrefix="MOD" />, { route: "/p/MOD" });

  const sections = await screen.findByRole("navigation", { name: "Project sections" });
  const tasks = within(sections).getByRole("link", { name: /^Tasks/ });
  expect(await within(tasks).findByLabelText("Working: 1")).toBeInTheDocument();
  expect(screen.queryByTestId("attention")).toBeNull();
});

test("showsWorkingCountsOfTheCurrentProjectForTasksAndAsk", async () => {
  attention([
    { kind: "task", prefix: "MOD", badge: "working" },
    { kind: "task", prefix: "MOD", badge: "working" },
    { kind: "task", prefix: "MOD", badge: "needs_you" },
    { kind: "chat", prefix: "MOD", badge: "working" },
    { kind: "task", prefix: "FUDA", badge: "working" },
  ]);
  renderWithProviders(<Rail currentPrefix="MOD" />, { route: "/p/MOD" });

  const sections = await screen.findByRole("navigation", { name: "Project sections" });
  const tasks = within(sections).getByRole("link", { name: /^Tasks/ });
  const ask = within(sections).getByRole("link", { name: /^Ask/ });
  expect(await within(tasks).findByLabelText("Working: 2")).toHaveTextContent("2");
  expect(within(tasks).getByLabelText("Needs you: 1")).toBeInTheDocument();
  expect(within(ask).getByLabelText("Working: 1")).toBeInTheDocument();
});

test("drawsNoWorkingBadgeWhenNothingWorks", async () => {
  attention([{ kind: "task", prefix: "MOD", badge: "needs_you" }]);
  renderWithProviders(<Rail currentPrefix="MOD" />, { route: "/p/MOD" });

  await screen.findAllByLabelText("Needs you: 1");
  expect(screen.queryByTestId("working")).toBeNull();
});

test("listsTheInboxFirstWithAnInboxIcon", async () => {
  const milepost = projects.find((project) => project.prefix === "FUDA");
  if (milepost) milepost.inbox = true;
  renderWithProviders(<Rail currentPrefix="MOD" />, { route: "/p/MOD" });

  const { menu } = await openProjects();
  const links = within(menu).getAllByRole("menuitem");
  expect(links[0]).toHaveAttribute("href", "/p/FUDA");
  expect(within(links[0]!).getByRole("img", { name: "Inbox FUDA" })).toBeInTheDocument();
  expect(within(links[0]!).getByTestId("open-count")).toHaveTextContent("0");
  expect(within(links[1]!).queryByRole("img")).not.toBeInTheDocument();
});

function withPending(counts: Record<string, number>) {
  server.use(
    http.get("*/api/v1/projects", () =>
      HttpResponse.json(
        projects.map((project) => ({
          ...project,
          pending_suggestion_count: counts[project.prefix] ?? 0,
        })),
      ),
    ),
  );
}

test("showsPendingSuggestionsOnRefineAndOnTheProjectRow", async () => {
  withPending({ MOD: 3, FUDA: 2 });
  renderWithProviders(<Rail currentPrefix="MOD" />, { route: "/p/MOD" });

  const sections = await screen.findByRole("navigation", { name: "Project sections" });
  const refine = within(sections).getByRole("link", { name: /^Refine/ });
  expect(await within(refine).findByLabelText("Pending suggestions: 3")).toHaveTextContent("3");
  const { menu: rows } = await openProjects();
  expect(within(rows).queryByLabelText(/^Needs you/)).toBeNull();
});

test("showsNoRefineBadgeWithoutPendingSuggestions", async () => {
  renderWithProviders(<Rail currentPrefix="MOD" />, { route: "/p/MOD" });

  const sections = await screen.findByRole("navigation", { name: "Project sections" });
  expect(within(sections).getByRole("link", { name: "Refine" })).toBeInTheDocument();
  expect(screen.queryByLabelText(/^Pending suggestions/)).toBeNull();
});

test("showsUnreviewedMergesOnMergedAndKeepsThemOutOfTheProjectRows", async () => {
  server.use(
    http.get("*/api/v1/projects", () =>
      HttpResponse.json(
        projects.map((project) => ({
          ...project,
          unreviewed_merged_count: { MOD: 5, FUDA: 1 }[project.prefix] ?? 0,
        })),
      ),
    ),
  );
  renderWithProviders(<Rail currentPrefix="MOD" />, { route: "/p/MOD" });

  const sections = await screen.findByRole("navigation", { name: "Project sections" });
  const merged = within(sections).getByRole("link", { name: /^Merged/ });
  expect(await within(merged).findByLabelText("Unreviewed merges: 5")).toHaveTextContent("5");
  const { user, menu: rows } = await openProjects();
  expect(within(rows).queryByLabelText(/^Needs you/)).toBeNull();
  await user.hover(within(rows).getByRole("menuitem", { name: /^MOD/ }));
  expect(await screen.findByRole("tooltip")).toHaveTextContent("Unreviewed: 5");
});

test("showsNoMergedBadgeWithoutUnreviewedMerges", async () => {
  renderWithProviders(<Rail currentPrefix="MOD" />, { route: "/p/MOD" });

  const sections = await screen.findByRole("navigation", { name: "Project sections" });
  expect(within(sections).getByRole("link", { name: "Merged" })).toBeInTheDocument();
  expect(screen.queryByLabelText(/^Unreviewed merges/)).toBeNull();
});

const usageWindows = () => {
  const resets = new Date(Date.now() + 3_600_000).toISOString();
  return {
    five_hour: { utilization: 0.42, resets_at: resets, status: "allowed" },
    seven_day: { utilization: 0.2, resets_at: resets, status: "allowed" },
    received_at: new Date().toISOString(),
  };
};

test("showsBothBackendsUsageInTheFullRailWithoutClicking", async () => {
  server.use(
    http.get("*/api/v1/agent-sessions/rate-limit", () => HttpResponse.json(usageWindows())),
  );
  renderWithProviders(<Rail currentPrefix="MOD" />, { route: "/p/MOD" });

  const glance = await screen.findByTestId("usage-glance");
  expect(await within(glance).findAllByText("42%")).toHaveLength(2);
  expect(within(glance).getByText("Claude")).toBeInTheDocument();
  expect(within(glance).getByText("Codex")).toBeInTheDocument();
});

test("showsTheNextBackendFiveHourBadgeInTheCollapsedRailWithoutClicking", async () => {
  server.use(
    http.get("*/api/v1/agent-sessions/rate-limit", () => HttpResponse.json(usageWindows())),
  );
  renderWithProviders(<Rail currentPrefix="MOD" collapsed />, { route: "/p/MOD" });

  await waitFor(() => expect(screen.getByTestId("usage-badge")).toHaveTextContent("42"));
});

test("linksToTheDiskScreen", async () => {
  renderWithProviders(<Rail currentPrefix="MOD" />, { route: "/p/MOD" });

  expect(await screen.findByRole("link", { name: "Disk" })).toHaveAttribute("href", "/disk");
});
