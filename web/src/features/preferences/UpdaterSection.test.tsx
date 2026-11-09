import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import { expect, test } from "vitest";
import { renderWithProviders } from "../../test/render";
import { server } from "../../test/server";
import { UpdaterSection } from "./UpdaterSection";

const idle = { state: "idle" };

function updater(body: Record<string, unknown>) {
  server.use(
    http.get("*/api/v1/updater", () =>
      HttpResponse.json({
        configured: true,
        status: idle,
        version: "1111111",
        main: { sha: "2222222222222222222222222222222222222222", subject: "feat: something" },
        running_work: [],
        logs: [],
        ...body,
      }),
    ),
  );
}

test("is hidden when the server has no updater set up", async () => {
  server.use(
    http.get("*/api/v1/updater", () =>
      HttpResponse.json({
        configured: false,
        status: idle,
        version: "",
        running_work: [],
        logs: [],
      }),
    ),
  );
  renderWithProviders(<UpdaterSection />);
  await waitFor(() => expect(screen.queryByText("Server update")).not.toBeInTheDocument());
});

test("shows the running version and the main commit", async () => {
  updater({});
  renderWithProviders(<UpdaterSection />);
  expect(await screen.findByTestId("update-running-version")).toHaveTextContent("1111111");
  expect(screen.getByTestId("update-main")).toHaveTextContent("2222222 feat: something");
});

test("the dialog lists running work and sends the shown SHA", async () => {
  updater({
    running_work: [{ kind: "agent_session", task_id: "MOD-1", detail: "do it (running)" }],
  });
  let sent: unknown = null;
  server.use(
    http.post("*/api/v1/updater/requests", async ({ request }) => {
      sent = await request.json();
      return new HttpResponse(null, { status: 202 });
    }),
  );
  renderWithProviders(<UpdaterSection />);
  await userEvent.click(await screen.findByRole("button", { name: "Update" }));
  expect(await screen.findByRole("list", { name: "Running work" })).toHaveTextContent(
    "Agent session MOD-1",
  );
  await userEvent.click(screen.getByRole("button", { name: "Update anyway" }));
  await waitFor(() => expect(sent).toEqual({ sha: "2222222222222222222222222222222222222222" }));
});

test("the button is off when the running version is main", async () => {
  updater({ version: "2222222" });
  renderWithProviders(<UpdaterSection />);
  expect(await screen.findByRole("button", { name: "Update" })).toBeDisabled();
});

test("shows the step while an update runs", async () => {
  updater({
    status: { state: "building", sha: "2222222222222222222222222222222222222222" },
    logs: ["20261109-120000"],
  });
  server.use(
    http.get("*/api/v1/updater/logs/:name", () =>
      HttpResponse.json({ name: "20261109-120000", text: "$ make install\n" }),
    ),
  );
  renderWithProviders(<UpdaterSection />);
  expect(await screen.findByRole("status")).toHaveTextContent("Building (2222222)");
  expect(await screen.findByLabelText("Update log")).toHaveTextContent("make install");
  expect(screen.getByRole("button", { name: "Update" })).toBeDisabled();
});

test("a failed fetch during an update says reconnecting, not an error", async () => {
  let calls = 0;
  server.use(
    http.get("*/api/v1/updater", () => {
      calls += 1;
      if (calls > 1) return HttpResponse.error();
      return HttpResponse.json({
        configured: true,
        status: { state: "verifying", sha: "2222222222222222222222222222222222222222" },
        version: "1111111",
        main: { sha: "2222222222222222222222222222222222222222", subject: "x" },
        running_work: [],
        logs: [],
      });
    }),
  );
  const { queryClient } = renderWithProviders(<UpdaterSection />);
  expect(await screen.findByRole("status")).toHaveTextContent("Waiting for the new server");
  await queryClient.refetchQueries({ queryKey: ["updater"] });
  await waitFor(() => expect(screen.getByRole("status")).toHaveTextContent("Reconnecting"));
  expect(screen.queryByRole("alert")).not.toBeInTheDocument();
});

test("a rolled back update shows the message", async () => {
  updater({ status: { state: "rolled_back", message: "the new server did not become healthy" } });
  renderWithProviders(<UpdaterSection />);
  expect(await screen.findByRole("alert")).toHaveTextContent(
    "Rolled back: the new server did not become healthy",
  );
});

test("Check for updates reports what the server did", async () => {
  updater({});
  server.use(
    http.post("*/api/v1/updater/check", () =>
      HttpResponse.json({
        sha: "3333333333333333333333333333333333333333",
        subject: "feat: newer",
        advanced: true,
        message: "",
      }),
    ),
  );
  renderWithProviders(<UpdaterSection />);
  await userEvent.click(await screen.findByRole("button", { name: "Check for updates" }));
  expect(await screen.findByTestId("update-check-result")).toHaveTextContent(
    "main moved to 3333333",
  );
});

test("Check for updates shows a main that was not moved", async () => {
  updater({});
  server.use(
    http.post("*/api/v1/updater/check", () =>
      HttpResponse.json({
        sha: "2222222222222222222222222222222222222222",
        subject: "x",
        advanced: false,
        message: "local main and origin/main have diverged, so main was not moved",
      }),
    ),
  );
  renderWithProviders(<UpdaterSection />);
  await userEvent.click(await screen.findByRole("button", { name: "Check for updates" }));
  expect(await screen.findByTestId("update-check-result")).toHaveTextContent("diverged");
});

test("a failed check shows the server's message", async () => {
  updater({});
  server.use(
    http.post("*/api/v1/updater/check", () =>
      HttpResponse.json(
        {
          title: "Bad Gateway",
          status: 502,
          detail: "git fetch origin: exit status 128: Permission denied (publickey)",
        },
        { status: 502, headers: { "Content-Type": "application/problem+json" } },
      ),
    ),
  );
  renderWithProviders(<UpdaterSection />);
  await userEvent.click(await screen.findByRole("button", { name: "Check for updates" }));
  expect(await screen.findByRole("alert")).toHaveTextContent("Permission denied");
});

test("a queued request shows as in progress and the buttons are off", async () => {
  updater({
    requested: {
      sha: "2222222222222222222222222222222222222222",
      requested_by: "owner",
      requested_at: new Date().toISOString(),
    },
  });
  renderWithProviders(<UpdaterSection />);
  expect(await screen.findByRole("status")).toHaveTextContent(
    "Update requested, waiting for the updater (2222222)",
  );
  expect(screen.getByRole("button", { name: "Update" })).toBeDisabled();
  expect(screen.getByRole("button", { name: "Check for updates" })).toBeDisabled();
  expect(screen.queryByText(/has not picked it up/)).not.toBeInTheDocument();
});

test("a request nobody picked up for a while points at the launchd agent", async () => {
  updater({
    requested: {
      sha: "2222222222222222222222222222222222222222",
      requested_by: "owner",
      requested_at: new Date(Date.now() - 60_000).toISOString(),
    },
  });
  renderWithProviders(<UpdaterSection />);
  expect(await screen.findByText(/has not picked it up/)).toBeInTheDocument();
});

// The section is at the bottom of the page, so the status and the log keep one
// size whatever the state is. Rendering them always is what holds that.
test("the log box and status row are there when nothing runs, without a spinner", async () => {
  updater({});
  renderWithProviders(<UpdaterSection />);
  expect(await screen.findByLabelText("Update log")).toHaveTextContent("No update log yet.");
  expect(screen.getByRole("status")).toHaveTextContent("No update running.");
  expect(screen.queryByTestId("update-spinner")).not.toBeInTheDocument();
});

test("a spinner shows while an update is queued or running, and the log box stays", async () => {
  updater({
    requested: {
      sha: "2222222222222222222222222222222222222222",
      requested_by: "owner",
      requested_at: new Date().toISOString(),
    },
  });
  renderWithProviders(<UpdaterSection />);
  expect(await screen.findByTestId("update-spinner")).toBeInTheDocument();
  expect(screen.getByLabelText("Update log")).toBeInTheDocument();
});

test("the log of a finished update is kept in the box and not polled", async () => {
  let reads = 0;
  updater({ status: { state: "succeeded", to_version: "2222222" }, logs: ["20261109-120000"] });
  server.use(
    http.get("*/api/v1/updater/logs/:name", () => {
      reads += 1;
      return HttpResponse.json({ name: "20261109-120000", text: "$ make install\ndone\n" });
    }),
  );
  renderWithProviders(<UpdaterSection />);
  await waitFor(() =>
    expect(screen.getByLabelText("Update log")).toHaveTextContent("make install"),
  );
  expect(screen.getByRole("status")).toHaveTextContent("Updated to 2222222.");
  expect(reads).toBe(1);
});
