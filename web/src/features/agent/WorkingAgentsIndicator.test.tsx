import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import { expect, test } from "vitest";
import { queryKeys } from "../../api/queries";
import type { components } from "../../api/schema";
import { server } from "../../test/server";
import { renderWithProviders } from "../../test/render";
import { WorkingAgentsIndicator } from "./WorkingAgentsIndicator";

type Attention = components["schemas"]["AgentAttention"];

function item(id: number, overrides: Partial<Attention> = {}): Attention {
  return {
    session_id: `01SES${id}`,
    kind: "task",
    display_id: `MOD-${id}`,
    project_prefix: "MOD",
    title: `Task number ${id}`,
    badge: "working",
    question: false,
    reason: "",
    resume_at: null,
    resume_kind: "",
    started_at: new Date(Date.now() - 65_000).toISOString(),
    ...overrides,
  };
}

function serve(items: Attention[]) {
  server.use(http.get("*/api/v1/agent-sessions/attention", () => HttpResponse.json({ items })));
}

const listName = "Agents working";

test("workingIndicatorHiddenWhenNoneWork", async () => {
  serve([item(1, { badge: "needs_you" }), item(2, { kind: "chat", display_id: "" })]);
  const { container, queryClient } = renderWithProviders(
    <WorkingAgentsIndicator variant="rail" />,
    { route: "/p/MOD" },
  );

  await waitFor(() => expect(queryClient.getQueryData(queryKeys.agentAttention)).toBeDefined());
  expect(container.querySelector("button")).toBeNull();
});

test("workingIndicatorCountsOnlyWorkingTaskSessions", async () => {
  serve([
    item(1),
    item(2),
    item(3, { badge: "needs_you" }),
    item(4, { kind: "chat", display_id: "", title: "A chat" }),
  ]);
  renderWithProviders(<WorkingAgentsIndicator variant="rail" />, { route: "/p/MOD" });

  const button = await screen.findByRole("button", { name: "2 agents working" });
  expect(button).toHaveAttribute("title", "2 agents working");
  expect(button).toHaveTextContent(/^2$/);
});

test("workingIndicatorSingular", async () => {
  serve([item(1)]);
  renderWithProviders(<WorkingAgentsIndicator variant="topbar" />, { route: "/p/MOD" });

  expect(await screen.findByRole("button", { name: "1 agent working" })).toBeInTheDocument();
});

test("workingIndicatorPopoverLinksToTask", async () => {
  const user = userEvent.setup();
  serve([item(1), item(2, { project_prefix: "OTH", display_id: "OTH-2" })]);
  const rendered = renderWithProviders(<WorkingAgentsIndicator variant="rail" />, {
    route: "/p/MOD",
  });

  await user.click(await screen.findByRole("button", { name: "2 agents working" }));

  const list = screen.getByRole("list", { name: listName });
  expect(list.parentElement).toBe(document.body);
  const rows = within(list).getAllByRole("link");
  expect(rows).toHaveLength(2);
  expect(rows[0]).toHaveTextContent("MOD-1");
  expect(rows[0]).toHaveTextContent("Task number 1");
  expect(rows[0]).toHaveTextContent(/1:0[5-9]$/);

  await user.click(rows[1] as HTMLElement);
  if (!("router" in rendered)) throw new Error("expected a router");
  expect(rendered.router.state.location.pathname).toBe("/p/OTH/tasks/OTH-2");
  expect(screen.queryByRole("list", { name: listName })).toBeNull();
});

test("workingIndicatorPopoverClosesOnEscapeAndOutsideClick", async () => {
  const user = userEvent.setup();
  serve([item(1)]);
  renderWithProviders(<WorkingAgentsIndicator variant="rail" />, { route: "/p/MOD" });
  const button = await screen.findByRole("button", { name: "1 agent working" });

  await user.click(button);
  expect(screen.getByRole("list", { name: listName })).toBeInTheDocument();
  // The shortcut layer skips a handled key, so Escape does not also close
  // the task detail behind the popover.
  let prevented = false;
  const spy = (event: KeyboardEvent) => {
    prevented = event.defaultPrevented;
  };
  window.addEventListener("keydown", spy);
  await user.keyboard("{Escape}");
  window.removeEventListener("keydown", spy);
  expect(prevented).toBe(true);
  expect(screen.queryByRole("list", { name: listName })).toBeNull();

  await user.click(button);
  expect(screen.getByRole("list", { name: listName })).toBeInTheDocument();
  await user.click(document.body);
  expect(screen.queryByRole("list", { name: listName })).toBeNull();
});
