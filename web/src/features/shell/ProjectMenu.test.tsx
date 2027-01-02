import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import { expect, test } from "vitest";
import { projects } from "../../test/handlers";
import { renderWithProviders } from "../../test/render";
import { server } from "../../test/server";
import { ProjectMenu } from "./ProjectMenu";

test("askItemLinksToTheChatListBetweenBranchesAndRefine", async () => {
  renderWithProviders(<ProjectMenu currentPrefix="MOD" />, { route: "/p/MOD" });

  await userEvent.click(await screen.findByRole("button", { name: "Project menu" }));

  const ask = await screen.findByRole("menuitem", { name: "Ask" });
  expect(ask).toHaveAttribute("href", "/p/MOD/ask");
  const names = screen.getAllByRole("menuitem").map((item) => item.textContent);
  expect(names.indexOf("Labels")).toBe(names.indexOf("Milestones") + 1);
  expect(names.indexOf("Merged")).toBe(names.indexOf("Branches") + 1);
  expect(names.indexOf("Ask")).toBe(names.indexOf("Merged") + 1);
  expect(names.indexOf("Settings")).toBe(names.indexOf("Refine") + 1);
});

test("branchesAndRefineItemsMatchTheRailOrderAndLinks", async () => {
  renderWithProviders(<ProjectMenu currentPrefix="MOD" />, { route: "/p/MOD" });

  await userEvent.click(await screen.findByRole("button", { name: "Project menu" }));

  expect(await screen.findByRole("menuitem", { name: "Branches" })).toHaveAttribute(
    "href",
    "/p/MOD/branches",
  );
  expect(screen.getByRole("menuitem", { name: "Merged" })).toHaveAttribute(
    "href",
    "/p/MOD/branches?view=merged",
  );
  expect(screen.getByRole("menuitem", { name: "Refine" })).toHaveAttribute("href", "/p/MOD/refine");
  const names = screen.getAllByRole("menuitem").map((item) => item.textContent);
  expect(names.indexOf("Schedules")).toBe(names.indexOf("Labels") + 1);
  expect(names.indexOf("Branches")).toBe(names.indexOf("Schedules") + 1);
  expect(names.indexOf("Merged")).toBe(names.indexOf("Branches") + 1);
  expect(names.indexOf("Ask")).toBe(names.indexOf("Merged") + 1);
  expect(names.indexOf("Refine")).toBe(names.indexOf("Ask") + 1);
});

test("showsNeedsYouCountsOnTasksAndAsk", async () => {
  const item = (kind: string, badge: string) => ({
    session_id: `${kind}${badge}`,
    kind,
    display_id: "",
    project_prefix: "MOD",
    title: "t",
    badge,
    question: false,
    reason: "",
    resume_at: null,
  });
  server.use(
    http.get("*/api/v1/agent-sessions/attention", () =>
      HttpResponse.json({
        items: [item("chat", "needs_you"), item("chat", "failed"), item("task", "needs_you")],
      }),
    ),
  );
  renderWithProviders(<ProjectMenu currentPrefix="MOD" />, { route: "/p/MOD" });

  await userEvent.click(await screen.findByRole("button", { name: "Project menu" }));

  expect(await screen.findByRole("menuitem", { name: /^Ask/ })).toHaveTextContent("Ask2");
  expect(screen.getByRole("menuitem", { name: /^Tasks/ })).toHaveTextContent("Tasks1");
  expect(screen.getByRole("menuitem", { name: "Labels" })).toBeInTheDocument();
});

test("listsTheInboxFirst", async () => {
  const milepost = projects.find((project) => project.prefix === "FUDA");
  if (milepost) milepost.inbox = true;
  renderWithProviders(<ProjectMenu currentPrefix="MOD" />, { route: "/p/MOD" });

  await userEvent.click(await screen.findByRole("button", { name: "Project menu" }));

  const items = await screen.findAllByRole("menuitem");
  expect(items[0]).toHaveAttribute("href", "/p/FUDA");
  expect(screen.getByRole("img", { name: "Inbox FUDA" })).toBeInTheDocument();
});

test("showsPendingSuggestionsOnRefineAndOnTheProjectRow", async () => {
  server.use(
    http.get("*/api/v1/projects", () =>
      HttpResponse.json(
        projects.map((project) => ({
          ...project,
          pending_suggestion_count: project.prefix === "MOD" ? 4 : 0,
        })),
      ),
    ),
  );
  renderWithProviders(<ProjectMenu currentPrefix="MOD" />, { route: "/p/MOD" });

  await userEvent.click(await screen.findByRole("button", { name: "Project menu" }));

  const refine = await screen.findByRole("menuitem", { name: /^Refine/ });
  expect(await within(refine).findByLabelText("Pending suggestions: 4")).toBeInTheDocument();
  expect(screen.queryByLabelText(/^Needs you/)).toBeNull();
});

test("showsWorkingCountsOfTheCurrentProjectOnTasksAndAsk", async () => {
  const item = (kind: string, badge: string, prefix: string, id: string) => ({
    session_id: id,
    kind,
    display_id: "",
    project_prefix: prefix,
    title: "t",
    badge,
    question: false,
    reason: "",
    resume_at: null,
  });
  server.use(
    http.get("*/api/v1/agent-sessions/attention", () =>
      HttpResponse.json({
        items: [
          item("task", "working", "MOD", "a"),
          item("task", "working", "MOD", "b"),
          item("chat", "working", "MOD", "c"),
          item("task", "working", "FUDA", "d"),
        ],
      }),
    ),
  );
  renderWithProviders(<ProjectMenu currentPrefix="MOD" />, { route: "/p/MOD" });

  await userEvent.click(await screen.findByRole("button", { name: "Project menu" }));

  const tasks = await screen.findByRole("menuitem", { name: /^Tasks/ });
  expect(await within(tasks).findByLabelText("Working: 2")).toBeInTheDocument();
  expect(
    within(screen.getByRole("menuitem", { name: /^Ask/ })).getByLabelText("Working: 1"),
  ).toBeInTheDocument();
});

test("showsUnreviewedMergesOnMergedAndNotOnTheProjectRow", async () => {
  server.use(
    http.get("*/api/v1/projects", () =>
      HttpResponse.json(
        projects.map((project) => ({
          ...project,
          unreviewed_merged_count: project.prefix === "MOD" ? 2 : 0,
        })),
      ),
    ),
  );
  renderWithProviders(<ProjectMenu currentPrefix="MOD" />, { route: "/p/MOD" });

  await userEvent.click(await screen.findByRole("button", { name: "Project menu" }));

  const merged = await screen.findByRole("menuitem", { name: /^Merged/ });
  expect(await within(merged).findByLabelText("Unreviewed merges: 2")).toBeInTheDocument();
  expect(screen.queryByLabelText(/^Needs you/)).toBeNull();
});

test.each([
  { where: "inAProject", currentPrefix: "MOD", route: "/p/MOD" },
  { where: "outsideAProject", currentPrefix: undefined, route: "/preferences" },
])("diskItemLinksToTheDiskScreenAbovePreferences_$where", async ({ currentPrefix, route }) => {
  renderWithProviders(<ProjectMenu currentPrefix={currentPrefix} />, { route });

  await userEvent.click(await screen.findByRole("button", { name: "Project menu" }));

  expect(await screen.findByRole("menuitem", { name: "Disk" })).toHaveAttribute("href", "/disk");
  const names = screen.getAllByRole("menuitem").map((item) => item.textContent);
  expect(names.indexOf("Preferences")).toBe(names.indexOf("Disk") + 1);
});

test("terminalIsListedWhenTheServerAllowsIt", async () => {
  server.use(
    http.get("*/api/v1/terminals", () => HttpResponse.json({ available: true, terminals: [] })),
  );
  renderWithProviders(<ProjectMenu currentPrefix="MOD" />, { route: "/p/MOD" });
  await userEvent.click(await screen.findByRole("button", { name: "Project menu" }));
  expect(await screen.findByRole("menuitem", { name: "Terminal" })).toBeInTheDocument();
});
