import { screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import { expect, test, vi } from "vitest";
import type { components } from "../../api/schema";
import { renderWithProviders } from "../../test/render";
import { server } from "../../test/server";
import { AgentToolbar } from "./AgentToolbar";

type Schemas = components["schemas"];

function session(over: Partial<Schemas["AgentSession"]> = {}): Schemas["AgentSession"] {
  return {
    id: "s1",
    task_id: "t",
    state: "idle",
    branch: "agent/one",
    worktree_path: "/w/one",
    preview_url: null,
    created_at: "2026-10-31T01:00:00Z",
    ...over,
  } as Schemas["AgentSession"];
}

function serve(opts: { preview?: string | null; changes?: Schemas["Change"][] } = {}) {
  server.use(
    http.get("*/api/v1/agent-sessions/status", () =>
      HttpResponse.json({ available: true, reason: "" }),
    ),
    http.get("*/api/v1/agent-sessions/s1", () =>
      HttpResponse.json(session({ preview_url: opts.preview ?? null })),
    ),
    http.get("*/api/v1/agent-sessions/s1/changes", () =>
      HttpResponse.json({ changes: opts.changes ?? [] }),
    ),
  );
}

function renderToolbar(s = session(), sessions = [s]) {
  renderWithProviders(
    <AgentToolbar taskId="MOD-1" sessions={sessions} session={s} onSelect={vi.fn()} />,
  );
}

test("previewHiddenWithoutUrl", async () => {
  serve({ preview: null });
  renderToolbar();
  await screen.findByRole("button", { name: /Changes/ });
  expect(screen.queryByRole("link", { name: "Preview" })).not.toBeInTheDocument();
});

test("previewOpensInNewTab", async () => {
  serve({ preview: "https://x.ts.net:8443/p/abc/" });
  renderToolbar();
  const link = await screen.findByRole("link", { name: "Preview" });
  expect(link).toHaveAttribute("href", "https://x.ts.net:8443/p/abc/");
  expect(link).toHaveAttribute("target", "_blank");
  expect(link.getAttribute("rel")).toContain("noopener");
});

test("copyPathWritesWorktree", async () => {
  const user = userEvent.setup();
  serve();
  const writeText = vi.fn().mockResolvedValue(undefined);
  Object.defineProperty(navigator, "clipboard", { value: { writeText }, configurable: true });
  renderToolbar();
  await user.click(screen.getByRole("button", { name: "Copy path" }));
  expect(writeText).toHaveBeenCalledWith("/w/one");
});

test("changesCountAndList", async () => {
  const user = userEvent.setup();
  serve({
    changes: [
      { path: "a.go", status: "M" },
      { path: "b.go", status: "?" },
    ],
  });
  renderToolbar();
  const button = await screen.findByRole("button", { name: "Changes (2)" });
  await user.click(button);
  expect(await screen.findByText("a.go")).toBeInTheDocument();
  expect(screen.getByText("b.go")).toBeInTheDocument();
});

test("changesHiddenWhenFinished", async () => {
  serve();
  renderToolbar(session({ state: "finished" }));
  await screen.findByText("finished");
  expect(screen.queryByRole("button", { name: /Changes/ })).not.toBeInTheDocument();
  expect(screen.queryByRole("button", { name: "Copy path" })).not.toBeInTheDocument();
});

test("mergeAndFinishNeedsASessionThatIsNotFinished", async () => {
  serve();
  const done = session({ state: "finished" });
  renderWithProviders(
    <AgentToolbar taskId="MOD-1" sessions={[done]} session={done} onSelect={vi.fn()} />,
  );
  await screen.findByText("finished");
  expect(screen.queryByRole("button", { name: "Merge and finish" })).not.toBeInTheDocument();
});

test("selectListsSessionsAndSwitches", async () => {
  const user = userEvent.setup();
  serve();
  const a = session({ id: "s1", created_at: "2026-10-31T01:00:00Z", branch: "agent/one" });
  const b = session({ id: "s2", created_at: "2026-10-31T02:00:00Z", branch: "agent/two" });
  const onSelect = vi.fn();
  renderWithProviders(
    <AgentToolbar taskId="MOD-1" sessions={[b, a]} session={a} onSelect={onSelect} />,
  );
  const select = screen.getByRole("combobox", { name: "Session" });
  expect(select).toHaveValue("s1");
  await user.selectOptions(select, "s2");
  expect(onSelect).toHaveBeenCalledWith("s2");
});

test("interruptOnlyWhileWorking", async () => {
  serve();
  renderToolbar(session({ state: "running" }));
  expect(await screen.findByRole("button", { name: "Interrupt" })).toBeInTheDocument();
});
