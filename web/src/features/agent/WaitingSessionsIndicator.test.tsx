import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import { expect, test } from "vitest";
import { queryKeys } from "../../api/queries";
import type { components } from "../../api/schema";
import { server } from "../../test/server";
import { renderWithProviders } from "../../test/render";
import { waitingLabel } from "./stateLabel";
import { WaitingSessionsIndicator } from "./WaitingSessionsIndicator";

type Attention = components["schemas"]["AgentAttention"];

function item(id: number, overrides: Partial<Attention> = {}): Attention {
  return {
    session_id: `01SES${id}`,
    kind: "task",
    display_id: `MOD-${id}`,
    project_prefix: "MOD",
    title: `Task number ${id}`,
    badge: "needs_you",
    question: false,
    reason: "",
    resume_at: null,
    resume_kind: "",
    started_at: new Date().toISOString(),
    ...overrides,
  };
}

function serve(items: Attention[]) {
  server.use(http.get("*/api/v1/agent-sessions/attention", () => HttpResponse.json({ items })));
}

const listName = "Sessions waiting for you";

test("waitingIndicatorHiddenWhenNoneWait", async () => {
  serve([item(1, { badge: "working" }), item(2, { badge: "your_turn" })]);
  const { container, queryClient } = renderWithProviders(
    <WaitingSessionsIndicator variant="rail" />,
    { route: "/p/MOD" },
  );

  await waitFor(() => expect(queryClient.getQueryData(queryKeys.agentAttention)).toBeDefined());
  expect(container.querySelector("button")).toBeNull();
});

test("waitingIndicatorCountsNeedsYouAndFailedTasksAndChats", async () => {
  serve([
    item(1),
    item(2, { badge: "failed" }),
    item(3, { badge: "working" }),
    item(4, { badge: "your_turn" }),
    item(5, { kind: "chat", display_id: "", title: "A chat" }),
  ]);
  renderWithProviders(<WaitingSessionsIndicator variant="rail" />, { route: "/p/MOD" });

  const button = await screen.findByRole("button", { name: "3 sessions waiting for you" });
  expect(button).toHaveAttribute("title", "3 sessions waiting for you");
  expect(button).toHaveTextContent(/^3$/);
});

test("waitingIndicatorCountsAChatAnswerButNotATaskYourTurn", async () => {
  serve([
    item(1, { badge: "your_turn" }),
    item(2, { kind: "chat", display_id: "", title: "Answered chat", badge: "your_turn" }),
    item(3, {
      kind: "chat",
      display_id: "",
      project_prefix: "",
      title: "Help chat",
      badge: "your_turn",
    }),
  ]);
  const user = userEvent.setup();
  renderWithProviders(<WaitingSessionsIndicator variant="rail" />, { route: "/p/MOD" });

  await user.click(await screen.findByRole("button", { name: "2 sessions waiting for you" }));
  const list = await screen.findByRole("list", { name: listName });
  const chat = within(list).getByRole("link", { name: /MOD Ask/ });
  expect(chat).toHaveAttribute("href", "/p/MOD/ask/01SES2");
  expect(chat).toHaveTextContent("Your turn");
  const help = within(list).getByRole("link", { name: /Help/ });
  expect(help).toHaveAttribute("href", "/help/01SES3");
});

test("waitingIndicatorSingular", async () => {
  serve([item(1)]);
  renderWithProviders(<WaitingSessionsIndicator variant="topbar" />, { route: "/p/MOD" });

  expect(
    await screen.findByRole("button", { name: "1 session waiting for you" }),
  ).toBeInTheDocument();
});

test("waitingLabelFollowsNotificationRules", () => {
  expect(waitingLabel(item(1))).toBe("Approval needed");
  expect(waitingLabel(item(1, { question: true }))).toBe("Question");
  expect(waitingLabel(item(1, { question: true, reason: "CI failing" }))).toBe("CI failing");
  expect(waitingLabel(item(1, { badge: "failed", reason: "Conflict" }))).toBe("Failed");
});

test("waitingIndicatorPopoverLinksToTask", async () => {
  const user = userEvent.setup();
  serve([
    item(1, { question: true }),
    item(2, { project_prefix: "OTH", display_id: "OTH-2", badge: "failed" }),
  ]);
  const rendered = renderWithProviders(<WaitingSessionsIndicator variant="rail" />, {
    route: "/p/MOD",
  });

  await user.click(await screen.findByRole("button", { name: "2 sessions waiting for you" }));

  const list = screen.getByRole("list", { name: listName });
  expect(list.parentElement).toBe(document.body);
  const rows = within(list).getAllByRole("link");
  expect(rows).toHaveLength(2);
  expect(rows[0]).toHaveTextContent("MOD-1");
  expect(rows[0]).toHaveTextContent("Task number 1");
  expect(rows[0]).toHaveTextContent(/Question$/);
  expect(rows[1]).toHaveTextContent(/Failed$/);

  await user.click(rows[1] as HTMLElement);
  if (!("router" in rendered)) throw new Error("expected a router");
  expect(rendered.router.state.location.pathname).toBe("/p/OTH/tasks/OTH-2");
  expect(screen.queryByRole("list", { name: listName })).toBeNull();
});

test("waitingIndicatorChatRowOpensChat", async () => {
  const user = userEvent.setup();
  serve([item(7, { kind: "chat", display_id: "", project_prefix: "OTH", title: "A chat" })]);
  const rendered = renderWithProviders(<WaitingSessionsIndicator variant="topbar" />, {
    route: "/p/MOD",
  });

  await user.click(await screen.findByRole("button", { name: "1 session waiting for you" }));
  const row = within(screen.getByRole("list", { name: listName })).getByRole("link");
  expect(row).toHaveTextContent("OTH Ask");
  expect(row).toHaveTextContent("A chat");

  await user.click(row);
  if (!("router" in rendered)) throw new Error("expected a router");
  expect(rendered.router.state.location.pathname).toBe("/p/OTH/ask/01SES7");
});

test("waitingIndicatorPopoverClosesOnEscapeAndOutsideClick", async () => {
  const user = userEvent.setup();
  serve([item(1)]);
  renderWithProviders(<WaitingSessionsIndicator variant="rail" />, { route: "/p/MOD" });
  const button = await screen.findByRole("button", { name: "1 session waiting for you" });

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
