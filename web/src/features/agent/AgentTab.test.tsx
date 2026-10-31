import { screen } from "@testing-library/react";
import { expect, test, vi } from "vitest";
import type { AgentSession } from "../../api/types";
import { renderWithProviders } from "../../test/render";
import { AgentTab } from "./AgentTab";

const state = vi.hoisted(() => ({ value: "running" }));

const session = (value: string) =>
  ({
    id: "s1",
    state: value,
    worktree_path: "/w",
    created_at: "2026-10-31T00:00:00Z",
  }) as AgentSession;

vi.mock("../../api/queries", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../../api/queries")>()),
  useTask: () => ({ data: { agent_sessions: [session(state.value)] } }),
}));
vi.mock("./useAgentStream", () => ({
  useAgentStream: () => ({ events: [], session: session(state.value), connected: true }),
}));

test.each([
  ["running", true],
  ["requires_action", true],
  ["idle", false],
  ["failed", false],
  ["finished", false],
])("interruptVisibleOnlyWhileWorking %s", (value, visible) => {
  state.value = value;
  renderWithProviders(<AgentTab taskId="T-1" />);
  expect(screen.queryByRole("button", { name: "Interrupt" }) !== null).toBe(visible);
});
