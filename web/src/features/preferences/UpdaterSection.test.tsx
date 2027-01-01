import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import { expect, test, vi } from "vitest";
import { queryKeys } from "../../api/queries";
import { renderWithProviders } from "../../test/render";
import { server } from "../../test/server";
import { UpdaterSection } from "./UpdaterSection";

const idle = { state: "idle" };
const running = "1111111111111111111111111111111111111111";
const latest = "2222222222222222222222222222222222222222";

const build = {
  sha: latest,
  subject: "feat: something",
  version: "v1-9-g2222222",
  available: true,
  newer: 12,
  compare_url: "https://github.com/ksoichiro/milepost/compare/1111111...2222222",
};

function info(body: Record<string, unknown> = {}) {
  return {
    configured: true,
    service_manager: "systemd",
    status: idle,
    version: "1111111",
    sha: running,
    subject: "fix: before",
    latest: build,
    latest_error: "",
    running_work: [],
    waiting_runners: [],
    restart_sessions: [],
    service_files_command: "",
    logs: [],
    ...body,
  };
}

function updater(body: Record<string, unknown> = {}) {
  server.use(http.get("*/api/v1/updater", () => HttpResponse.json(info(body))));
}

test("is hidden when the server has no updater set up", async () => {
  server.use(
    http.get("*/api/v1/updater", () =>
      HttpResponse.json(info({ configured: false, latest: undefined, version: "" })),
    ),
  );
  renderWithProviders(<UpdaterSection />);
  await waitFor(() => expect(screen.queryByText("Server update")).not.toBeInTheDocument());
});

test("shows the running and the latest build with what is in between", async () => {
  updater();
  renderWithProviders(<UpdaterSection />);
  expect(await screen.findByTestId("update-running-version")).toHaveTextContent(
    "1111111 fix: before",
  );
  expect(screen.getByTestId("update-latest")).toHaveTextContent("v1-9-g2222222 feat: something");
  expect(screen.getByTestId("update-distance")).toHaveTextContent("12 commits newer, see changes");
  expect(screen.getByRole("link", { name: "see changes" })).toHaveAttribute(
    "href",
    build.compare_url,
  );
});

test.each([
  ["one commit", { newer: 1 }, "1 commit newer, see changes"],
  ["an older build", { newer: -2, available: false }, "Older than the running build, see changes"],
  ["a running build of unknown place", { newer: 0 }, "See changes"],
])("says how far apart the builds are: %s", async (_, change, want) => {
  updater({ latest: { ...build, ...change } });
  renderWithProviders(<UpdaterSection />);
  expect((await screen.findByTestId("update-distance")).textContent).toBe(want);
});

test("says why the builds cannot be read, and keeps the update off", async () => {
  updater({ latest: undefined, latest_error: "no valid signature by a known key" });
  renderWithProviders(<UpdaterSection />);
  expect(await screen.findByText(/no valid signature/)).toBeInTheDocument();
  expect(screen.getByRole("button", { name: "Update" })).toBeDisabled();
  expect(screen.getByRole("button", { name: "Check for updates" })).toBeEnabled();
});

test("names the command when the service files changed", async () => {
  updater({ service_files_command: "make install-vps-units" });
  renderWithProviders(<UpdaterSection />);
  const note = await screen.findByRole("note");
  expect(note).toHaveTextContent("The service files changed");
  expect(note).toHaveTextContent("run make install-vps-units.");
});

test("the dialog names the runners and sessions that an update leaves behind", async () => {
  updater({
    waiting_runners: ["studio"],
    restart_sessions: [
      { session_id: "s1", display_id: "MOD-1", title: "Fix it", runner: "mac" },
      { session_id: "s2", display_id: "", title: "", runner: "studio" },
    ],
  });
  renderWithProviders(<UpdaterSection />);
  await userEvent.click(await screen.findByRole("button", { name: "Update" }));
  expect(await screen.findByRole("list", { name: "Runners to update" })).toHaveTextContent(
    "studio",
  );
  const sessions = within(screen.getByRole("list", { name: "Sessions to restart" }));
  expect(sessions.getAllByRole("listitem").map((li) => li.textContent)).toEqual([
    "MOD-1 Fix it (mac)",
    "Chat (studio)",
  ]);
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
  await waitFor(() => expect(sent).toEqual({ sha: latest }));
});

test("the button is off when the latest build runs", async () => {
  updater({ sha: latest, latest: { ...build, available: false, newer: 0, compare_url: "" } });
  renderWithProviders(<UpdaterSection />);
  expect(await screen.findByTestId("update-distance")).toHaveTextContent(/^Up to date$/);
  expect(await screen.findByRole("button", { name: "Update" })).toBeDisabled();
});

test("shows the step while an update runs", async () => {
  updater({
    status: { state: "downloading", sha: latest },
    logs: ["20261109-120000"],
  });
  server.use(
    http.get("*/api/v1/updater/logs/:name", () =>
      HttpResponse.json({ name: "20261109-120000", text: "stop the server\n" }),
    ),
  );
  renderWithProviders(<UpdaterSection />);
  expect(await screen.findByRole("status")).toHaveTextContent("Downloading (2222222)");
  expect(await screen.findByLabelText("Update log")).toHaveTextContent("stop the server");
  expect(screen.getByRole("button", { name: "Update" })).toBeDisabled();
});

test("a failed fetch during an update says reconnecting, not an error", async () => {
  let calls = 0;
  server.use(
    http.get("*/api/v1/updater", () => {
      calls += 1;
      if (calls > 1) return HttpResponse.error();
      return HttpResponse.json(info({ status: { state: "verifying", sha: latest } }));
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

test.each([
  [true, "Found a new build: 3333333 feat: newer"],
  [false, "No new build. The latest is 3333333."],
])("Check for updates says what it found (changed: %s)", async (changed, want) => {
  updater();
  server.use(
    http.post("*/api/v1/updater/check", () =>
      HttpResponse.json({ sha: "3".repeat(40), subject: "feat: newer", changed }),
    ),
  );
  renderWithProviders(<UpdaterSection />);
  await userEvent.click(await screen.findByRole("button", { name: "Check for updates" }));
  expect(await screen.findByTestId("update-check-result")).toHaveTextContent(want);
});

test("a failed check shows the server's message", async () => {
  updater({});
  server.use(
    http.post("*/api/v1/updater/check", () =>
      HttpResponse.json(
        {
          title: "Bad Gateway",
          status: 502,
          detail: "latest.json: 503 Service Unavailable",
        },
        { status: 502, headers: { "Content-Type": "application/problem+json" } },
      ),
    ),
  );
  renderWithProviders(<UpdaterSection />);
  await userEvent.click(await screen.findByRole("button", { name: "Check for updates" }));
  expect(await screen.findByRole("alert")).toHaveTextContent("503 Service Unavailable");
});

test("a queued request shows as in progress and the buttons are off", async () => {
  updater({
    requested: {
      sha: latest,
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

test.each([
  ["launchd", "launchctl list"],
  ["systemd", "systemctl --user status milepost-updater.path"],
])("a request nobody picked up for a while points at %s", async (manager, want) => {
  updater({
    service_manager: manager,
    requested: {
      sha: latest,
      requested_by: "owner",
      requested_at: new Date(Date.now() - 60_000).toISOString(),
    },
  });
  renderWithProviders(<UpdaterSection />);
  expect(await screen.findByText(/has not picked it up/)).toHaveTextContent(want);
});

// Every poll brings the same answer while nothing picks the request up, so no
// render comes from there.
test("the hint appears on a page that stays open", async () => {
  vi.useFakeTimers({
    toFake: ["setTimeout", "clearTimeout", "Date"],
    shouldAdvanceTime: true,
  });
  try {
    updater({
      requested: {
        sha: latest,
        requested_by: "owner",
        requested_at: new Date().toISOString(),
      },
    });
    renderWithProviders(<UpdaterSection />);
    await screen.findByRole("status");
    expect(screen.queryByText(/has not picked it up/)).not.toBeInTheDocument();
    await act(() => vi.advanceTimersByTimeAsync(21_000));
    expect(screen.getByText(/has not picked it up/)).toBeInTheDocument();
  } finally {
    vi.useRealTimers();
  }
});

// The page offers the reload when the health endpoint has a new version.
test("a new running version makes the page read the server's version again", async () => {
  updater({ status: { state: "verifying", sha: latest } });
  const { queryClient } = renderWithProviders(<UpdaterSection />);
  await screen.findByTestId("update-running-version");
  const refresh = vi.spyOn(queryClient, "invalidateQueries");
  updater({ status: { state: "succeeded", to_version: "2222222" }, version: "2222222" });
  await queryClient.refetchQueries({ queryKey: ["updater"] });
  await waitFor(() => expect(refresh).toHaveBeenCalledWith({ queryKey: queryKeys.serverVersion }));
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
      sha: latest,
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
      return HttpResponse.json({ name: "20261109-120000", text: "stop the server\ndone\n" });
    }),
  );
  renderWithProviders(<UpdaterSection />);
  await waitFor(() =>
    expect(screen.getByLabelText("Update log")).toHaveTextContent("stop the server"),
  );
  expect(screen.getByRole("status")).toHaveTextContent("Updated to 2222222.");
  expect(reads).toBe(1);
});
