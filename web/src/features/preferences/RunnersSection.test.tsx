import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import { beforeEach, expect, test } from "vitest";
import type { Runner, RunnerJob } from "../../api/types";
import { renderApp } from "../../test/render";
import { offlineWait, projectRunner, runner, runnerJob } from "../../test/runners";
import { selectOption } from "../../test/select";
import { server } from "../../test/server";

let list: Runner[];
let jobs: { waiting: RunnerJob[]; running: RunnerJob[] };
let calls: { path: string; body: unknown }[];

const tools = {
  claude: { found: true, version: "2.1.0 (Claude Code)", signed_in: true },
  codex: { found: false },
  git: { found: true, version: "git version 2.55.0" },
  gh: { found: true, version: "gh version 2.96.0 (2026-10-01)", signed_in: false },
};

beforeEach(() => {
  list = [runner("local", { capabilities: { tools } }), runner("studio")];
  jobs = { waiting: [], running: [] };
  calls = [];
  const record = async (request: Request) => {
    const text = await request.text();
    calls.push({
      path: `${request.method} ${new URL(request.url).pathname.replace("/api/v1", "")}`,
      body: text === "" ? undefined : (JSON.parse(text) as unknown),
    });
  };
  const enrollment = (name: string) => ({
    code: "ABCD-EFGH",
    expires_at: "2026-12-28T05:10:00Z",
    runner: runner(name, { status: "not_connected", online: false }),
  });
  server.use(
    http.get("*/api/v1/runners", () => HttpResponse.json(list)),
    http.get("*/api/v1/runner-jobs", ({ request }) => {
      const state = new URL(request.url).searchParams.get("state") as keyof typeof jobs;
      return HttpResponse.json(jobs[state]);
    }),
    http.post("*/api/v1/runners", async ({ request }) => {
      await record(request);
      const made = enrollment("laptop");
      list = [...list, made.runner];
      return HttpResponse.json(made, { status: 201 });
    }),
    http.post("*/api/v1/runners/:name/code", async ({ request, params }) => {
      await record(request);
      return HttpResponse.json(enrollment(String(params.name)));
    }),
    http.post("*/api/v1/runners/:name/retry-update", async ({ request, params }) => {
      await record(request);
      return HttpResponse.json(list.find((entry) => entry.name === params.name));
    }),
    http.post("*/api/v1/runners/:name/revoke", async ({ request, params }) => {
      await record(request);
      list = list.filter((entry) => entry.name !== params.name);
      return HttpResponse.json(runner(String(params.name), { status: "revoked" }));
    }),
    http.patch("*/api/v1/runners/:name", async ({ request, params }) => {
      await record(request);
      const body = calls.at(-1)?.body as { max_sessions?: number };
      list = list.map((entry) => (entry.name === params.name ? { ...entry, ...body } : entry));
      return HttpResponse.json(list.find((entry) => entry.name === params.name));
    }),
    http.post("*/api/v1/runner-jobs/:id/cancel", async ({ request, params }) => {
      await record(request);
      return HttpResponse.json(runnerJob(String(params.id), { state: "canceled" }));
    }),
    http.put("*/api/v1/runner-defaults", async ({ request }) => {
      await record(request);
      return HttpResponse.json([]);
    }),
  );
});

async function row(name: string) {
  const runners = await screen.findByRole("list", { name: "Runners" });
  return within(runners).findByRole("listitem", { name });
}

test("thisServerComesFirstShowsItsToolsAndCannotBeRevoked", async () => {
  renderApp("/preferences");
  const local = await row("This server");
  const found = within(within(local).getByRole("list", { name: "Tools of This server" }))
    .getAllByRole("listitem")
    .map((item) => item.textContent);
  expect(found).toEqual([
    "claude 2.1.0",
    "codex not found",
    "git 2.55.0",
    "gh 2.96.0, not signed in",
  ]);
  expect(within(local).queryByRole("button", { name: /Revoke/ })).toBeNull();
  expect(within(local).getByRole("button", { name: "Disable This server" })).toBeEnabled();
  expect(
    within(await row("studio")).getByRole("button", { name: "Revoke studio" }),
  ).toBeInTheDocument();
});

test("aServerWithoutOtherRunnersHasNoDefaultRunners", async () => {
  list = [runner("local")];
  renderApp("/preferences");
  await row("This server");
  expect(screen.queryByRole("heading", { name: "Default runners" })).toBeNull();
  expect(screen.queryByRole("heading", { name: "Waiting for a runner" })).toBeNull();
});

test("addRunnerShowsTheCommandsTheCodeAndTheConnection", async () => {
  const user = userEvent.setup();
  renderApp("/preferences");
  await row("studio");
  await user.click(screen.getByRole("button", { name: "Add runner" }));
  const form = await screen.findByRole("dialog", { name: "Add runner" });
  expect(within(form).getByRole("button", { name: "Create" })).toBeDisabled();
  await user.type(within(form).getByLabelText(/^Name/), "laptop");
  await user.click(within(form).getByRole("button", { name: "Create" }));

  const made = await screen.findByRole("dialog", { name: "Connect laptop" });
  expect(calls).toEqual([{ path: "POST /runners", body: { name: "laptop" } }]);
  expect(made).toHaveTextContent(/milepost runner register --url http/);
  expect(made).toHaveTextContent("milepost runner run");
  expect(made).toHaveTextContent("ABCD-EFGH");
  expect(made).toHaveTextContent("Not connected yet");
  expect(within(made).getAllByRole("button", { name: /^Copy/ })).toHaveLength(3);
  await user.click(within(made).getByRole("button", { name: "Close" }));

  await user.click(within(await row("laptop")).getByRole("button", { name: "New code" }));
  const again = await screen.findByRole("dialog", { name: "New code for laptop" });
  await user.click(within(again).getByRole("button", { name: "New code" }));
  await screen.findByRole("dialog", { name: "Connect laptop" });
  expect(calls.at(-1)?.path).toBe("POST /runners/laptop/code");
});

test("aRefusedNameIsExplainedInTheDialog", async () => {
  const user = userEvent.setup();
  server.use(
    http.post("*/api/v1/runners", () =>
      HttpResponse.json(
        { title: "Conflict", status: 409, detail: "a runner named studio exists" },
        { status: 409 },
      ),
    ),
  );
  renderApp("/preferences");
  await row("studio");
  await user.click(screen.getByRole("button", { name: "Add runner" }));
  await user.type(await screen.findByLabelText(/^Name/), "studio");
  await user.click(screen.getByRole("button", { name: "Create" }));
  expect(await screen.findByRole("alert")).toHaveTextContent("a runner named studio exists");
});

test("disableAndRevokeActOnTheNamedRunner", async () => {
  const user = userEvent.setup();
  list = [
    runner("local"),
    runner("studio", {
      online: false,
      status: "offline",
      sessions: [
        {
          session_id: "s1",
          kind: "task",
          display_id: "MOD-1",
          project_prefix: "MOD",
          state: "running",
          title: "Fix it",
        },
      ],
    }),
  ];
  renderApp("/preferences");
  await user.click(within(await row("studio")).getByRole("button", { name: "Disable studio" }));
  await waitFor(() =>
    expect(calls).toEqual([{ path: "PATCH /runners/studio", body: { enabled: false } }]),
  );

  await user.click(within(await row("studio")).getByRole("button", { name: "Revoke studio" }));
  const dialog = await screen.findByRole("dialog", { name: "Revoke studio?" });
  expect(within(dialog).getByRole("list", { name: "Sessions that end" })).toHaveTextContent(
    "MOD-1 Fix it",
  );
  expect(dialog).toHaveTextContent("studio cannot be reached now");
  await user.click(within(dialog).getByRole("button", { name: "Revoke" }));
  await waitFor(() => expect(screen.queryByRole("listitem", { name: "studio" })).toBeNull());
  expect(calls.at(-1)?.path).toBe("POST /runners/studio/revoke");
});

const commit = "0123456789abcdef0123456789abcdef01234567";

test("aRunnerThatUpdatesShowsItsCommitAndTheJobsItWaitsFor", async () => {
  list = [runner("local"), runner("studio", { update: { state: "draining", commit } })];
  jobs.running = [
    runnerJob("j1", { state: "running", runner: "studio" }),
    runnerJob("j2", { state: "running", runner: "studio" }),
    runnerJob("j3", { state: "running", runner: "local" }),
  ];
  renderApp("/preferences");
  const studio = await row("studio");
  expect(await within(studio).findByText("Updating: waiting for 2 jobs")).toBeInTheDocument();
  expect(within(studio).getByText("0123456789ab")).toHaveAttribute("title", commit);
  expect(within(studio).getAllByRole("button", { name: /^Cancel/ })).toHaveLength(2);
  expect(within(studio).queryByRole("button", { name: /^Retry/ })).toBeNull();
  expect(within(await row("This server")).queryByText(/Updating|Same as/)).toBeNull();
});

test("aFailedUpdateSaysWhyAndCanBeRetried", async () => {
  const user = userEvent.setup();
  list = [
    runner("local"),
    runner("studio", { update: { state: "failed", commit, message: "did not start" } }),
  ];
  renderApp("/preferences");
  const studio = await row("studio");
  expect(studio).toHaveTextContent("Update failed: did not start. Still on the old version");
  await user.click(within(studio).getByRole("button", { name: "Retry the update of studio" }));
  expect(await within(studio).findByRole("status")).toHaveTextContent("Retry requested");
  expect(calls.at(-1)?.path).toBe("POST /runners/studio/retry-update");
});

test("sessionsLinkToTheirAgentTabAndJobsCanBeCanceled", async () => {
  const user = userEvent.setup();
  list = [
    runner("local"),
    runner("studio", {
      sessions: [
        {
          session_id: "s1",
          kind: "task",
          display_id: "MOD-1",
          project_prefix: "MOD",
          state: "running",
          title: "Fix it",
        },
      ],
    }),
  ];
  jobs = {
    running: [runnerJob("j1", { state: "running", runner: "studio", display_id: "MOD-2" })],
    waiting: [runnerJob("j2", { display_id: "MOD-3", wait: offlineWait })],
  };
  renderApp("/preferences");
  const running = await within(await row("studio")).findByRole("list", {
    name: "Running on studio",
  });
  const link = within(running).getByRole("link", { name: "MOD-1" });
  expect(link.getAttribute("href")).toMatch(/tasks\/MOD-1\?.*tab=agent.*session=s1/);
  // The session itself is stopped in its Agent tab, only the job is canceled here.
  expect(await within(running).findAllByRole("button")).toHaveLength(1);

  const waiting = await screen.findByRole("list", { name: "Waiting for a runner" });
  expect(waiting).toHaveTextContent(/Refine MOD-3 studio is offline since/);
  await user.click(within(waiting).getByRole("button", { name: "Cancel Refine MOD-3" }));
  await waitFor(() => expect(calls.at(-1)?.path).toBe("POST /runner-jobs/j2/cancel"));
});

test("defaultRunnersAreAnOrderedList", async () => {
  const user = userEvent.setup();
  server.use(
    http.get("*/api/v1/runner-defaults", () => HttpResponse.json([projectRunner("studio")])),
  );
  renderApp("/preferences");
  await screen.findByRole("list", { name: "Default runners" });
  await selectOption(
    user,
    screen.getByRole("combobox", { name: "Add a default runner" }),
    "This server",
  );
  await waitFor(() => expect(calls.at(-1)?.path).toBe("PUT /runner-defaults"));
  expect(JSON.stringify(calls.at(-1)?.body)).toContain('["studio","local"]');
});

test("aRowShowsTheLoadAndTheWorkingAgents", async () => {
  const gib = 1024 ** 3;
  list = [
    runner("local", {
      load: { cpu_percent: 42, memory_used: 11.2 * gib, memory_total: 16 * gib },
      working_sessions: 1,
    }),
    runner("studio", { max_sessions: 2, working_sessions: 2 }),
  ];
  renderApp("/preferences");
  const texts = async (name: string) =>
    within(within(await row(name)).getByRole("list", { name: `Load of ${name}` }))
      .getAllByRole("listitem")
      .map((item) => item.textContent);
  expect(await texts("This server")).toEqual(["CPU 42%", "Memory 11.2 of 16 GB"]);
  const bars = (await row("This server")).querySelectorAll<HTMLElement>("[style]");
  expect([...bars].map((bar) => bar.style.width)).toEqual(["42%", "70%"]);
  expect(await row("This server")).toHaveTextContent("1 agent working");
  // Nothing was reported, so there is no bar that would read as 0%.
  const studio = await row("studio");
  expect(within(studio).queryByRole("list", { name: "Load of studio" })).toBeNull();
  expect(studio).toHaveTextContent("2 of 2 agents working");
});

test("theLimitIsSavedOnEnterAndOnLeavingTheField", async () => {
  const user = userEvent.setup();
  renderApp("/preferences");
  const field = within(await row("This server")).getByRole("spinbutton", {
    name: "Most agents working at once on This server",
  });
  expect(field).toHaveValue(null);
  await user.type(field, "3{Enter}");
  await waitFor(() =>
    expect(calls).toEqual([{ path: "PATCH /runners/local", body: { max_sessions: 3 } }]),
  );
  await within(await row("This server")).findByText("0 of 3 agents working");
  expect(field).toHaveValue(3);

  // Leaving it unchanged saves nothing.
  await user.tab();
  expect(calls).toHaveLength(1);

  await user.clear(field);
  await user.tab();
  await waitFor(() => expect(calls.at(-1)?.body).toEqual({ max_sessions: 0 }));
  expect(calls).toHaveLength(2);
});

test("aNumberEnteredWhileTheLastOneIsSavedStays", async () => {
  const user = userEvent.setup();
  renderApp("/preferences");
  const local = await row("This server");
  const field = within(local).getByRole("spinbutton");
  await user.type(field, "4");
  fireEvent.submit(field);
  // Before the field is locked.
  fireEvent.change(field, { target: { value: "5" } });
  await within(local).findByText("0 of 4 agents working");
  await waitFor(() => expect(field).not.toHaveAttribute("readonly"));
  expect(field).toHaveValue(5);
  await user.click(field);
  await user.tab();
  await waitFor(() => expect(calls.at(-1)?.body).toEqual({ max_sessions: 5 }));
});

test("aLimitOutOfRangeIsNotSent", async () => {
  const user = userEvent.setup();
  renderApp("/preferences");
  const studio = await row("studio");
  const field = within(studio).getByRole("spinbutton");
  await user.type(field, "101{Enter}");
  expect(await within(studio).findByRole("alert")).toHaveTextContent(
    "Enter a number from 1 to 100",
  );
  expect(calls).toEqual([]);
  await user.clear(field);
  expect(within(studio).queryByRole("alert")).toBeNull();
});

test("theRunnersShowLoadingUntilTheyArrive", async () => {
  let release = () => {};
  const held = new Promise<void>((resolve) => (release = resolve));
  // Returns nothing, so the next handler answers once released.
  server.use(http.get("*/api/v1/runners", () => held));
  renderApp("/preferences");
  const section = await screen.findByRole("region", { name: "Runners" });
  expect(within(section).getByLabelText("Loading")).toBeInTheDocument();

  release();
  await row("This server");
  await waitFor(() => expect(within(section).queryByLabelText("Loading")).toBeNull());
});

test("theDefaultRunnersShowLoadingUntilTheyArrive", async () => {
  let release = () => {};
  const held = new Promise<void>((resolve) => (release = resolve));
  server.use(http.get("*/api/v1/runner-defaults", () => held));
  renderApp("/preferences");
  await row("studio");
  const section = screen.getByRole("region", { name: "Runners" });
  expect(within(section).getByRole("heading", { name: "Default runners" })).toBeInTheDocument();
  expect(within(section).getByLabelText("Loading")).toBeInTheDocument();

  release();
  await waitFor(() => expect(within(section).queryByLabelText("Loading")).toBeNull());
  expect(within(section).getByRole("combobox", { name: "Add a default runner" })).toBeVisible();
});

test("aFailedLoadOfTheDefaultRunnersSaysSo", async () => {
  server.use(http.get("*/api/v1/runner-defaults", () => new HttpResponse(null, { status: 500 })));
  renderApp("/preferences");
  await row("studio");
  expect(await screen.findByText(/^Could not load the default runners/)).toHaveAttribute(
    "role",
    "alert",
  );
});
