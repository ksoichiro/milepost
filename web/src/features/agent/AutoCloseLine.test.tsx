import { screen } from "@testing-library/react";
import { HttpResponse, http } from "msw";
import { expect, test } from "vitest";
import type { AgentSession } from "../../api/types";
import { renderWithProviders } from "../../test/render";
import { server } from "../../test/server";
import { AutoCloseLine } from "./AutoCloseLine";

const sessions = (...states: string[]) => states.map((state) => ({ state }) as AgentSession);

function answer(body: { enabled: boolean; close: boolean; reasons: string[] }) {
  let calls = 0;
  server.use(
    http.get("*/api/v1/tasks/MOD-1/auto-close", () => {
      calls++;
      return HttpResponse.json({ basis: [], ...body });
    }),
  );
  return () => calls;
}

const settle = () => new Promise((resolve) => setTimeout(resolve, 100));

test("showsEveryReasonATaskStaysOpen", async () => {
  answer({ enabled: true, close: false, reasons: ["`x` is not merged", "no record"] });
  renderWithProviders(<AutoCloseLine taskId="MOD-1" sessions={sessions("idle", "finished")} />);
  expect(await screen.findByText(/^Not closed automatically:/)).toHaveTextContent(
    "Not closed automatically: x is not merged; no record",
  );
  expect(screen.getByText("x").tagName).toBe("CODE");
});

test.each([
  ["the setting is off", { enabled: false, close: false, reasons: [] }],
  ["the task is about to close", { enabled: true, close: true, reasons: [] }],
])("showsNothingWhen %s", async (_, body) => {
  const calls = answer(body);
  renderWithProviders(<AutoCloseLine taskId="MOD-1" sessions={sessions("idle")} />);
  await settle();
  expect(calls()).toBe(1);
  expect(screen.queryByText(/Not closed/)).not.toBeInTheDocument();
});

test.each([[["idle", "running"]], [["requires_action"]], [[]]])(
  "doesNotAskWithSessions %j",
  async (states) => {
    const calls = answer({ enabled: true, close: false, reasons: ["busy"] });
    renderWithProviders(<AutoCloseLine taskId="MOD-1" sessions={sessions(...states)} />);
    await settle();
    expect(calls()).toBe(0);
    expect(screen.queryByText(/Not closed/)).not.toBeInTheDocument();
  },
);
