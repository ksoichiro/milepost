import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import { expect, test } from "vitest";
import { renderWithProviders } from "../../test/render";
import { server } from "../../test/server";
import { UsageButton } from "./UsageButton";

function limit(utilization: number) {
  const resets = new Date(Date.now() + 3_600_000).toISOString();
  return {
    five_hour: { utilization, resets_at: resets, status: "allowed" },
    seven_day: { utilization: 0.1, resets_at: resets, status: "allowed" },
    received_at: new Date().toISOString(),
  };
}

test("fetchesNothingUntilOpened", async () => {
  let reads = 0;
  server.use(
    http.get("*/api/v1/agent-sessions/rate-limit", () => {
      reads++;
      return HttpResponse.json(limit(0.3));
    }),
  );
  renderWithProviders(<UsageButton className="x" />);
  expect(reads).toBe(0);
  await userEvent.click(screen.getByRole("button", { name: "Usage" }));
  expect(await screen.findByRole("region", { name: "Claude Code" })).toBeInTheDocument();
  expect(screen.getByRole("region", { name: "Codex" })).toBeInTheDocument();
  await waitFor(() => expect(reads).toBe(2));
});

test("refreshReplacesTheShownValues", async () => {
  server.use(
    http.get("*/api/v1/agent-sessions/rate-limit", ({ request }) =>
      HttpResponse.json(
        new URL(request.url).searchParams.get("backend") === "codex" ? limit(0.5) : limit(0.3),
      ),
    ),
    http.post("*/api/v1/agent-sessions/rate-limit/refresh", ({ request }) =>
      HttpResponse.json(
        new URL(request.url).searchParams.get("backend") === "codex" ? limit(0.55) : limit(0.92),
      ),
    ),
  );
  renderWithProviders(<UsageButton className="x" />);
  await userEvent.click(screen.getByRole("button", { name: "Usage" }));
  expect(await screen.findByText("30%")).toBeInTheDocument();
  await userEvent.click(screen.getByRole("button", { name: "Refresh" }));
  expect(await screen.findByText("92%")).toBeInTheDocument();
  expect(screen.getByText("55%")).toBeInTheDocument();
});

test("showsTheReasonARefreshFailed", async () => {
  server.use(
    http.get("*/api/v1/agent-sessions/rate-limit", () => HttpResponse.json(limit(0.3))),
    http.post("*/api/v1/agent-sessions/rate-limit/refresh", ({ request }) =>
      new URL(request.url).searchParams.get("backend") === "codex"
        ? HttpResponse.json(
            { title: "Bad Gateway", detail: "codex is not signed in" },
            { status: 502 },
          )
        : HttpResponse.json(limit(0.4)),
    ),
  );
  renderWithProviders(<UsageButton className="x" />);
  await userEvent.click(screen.getByRole("button", { name: "Usage" }));
  await userEvent.click(await screen.findByRole("button", { name: "Refresh" }));
  expect(await screen.findByRole("alert")).toHaveTextContent(/not signed in/);
  expect(await screen.findByText("40%")).toBeInTheDocument();
});
