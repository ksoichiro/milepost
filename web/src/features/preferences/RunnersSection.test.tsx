import { screen, waitFor, within } from "@testing-library/react";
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
    http.post("*/api/v1/runners/:name/revoke", async ({ request, params }) => {
      await record(request);
      list = list.filter((entry) => entry.name !== params.name);
      return HttpResponse.json(runner(String(params.name), { status: "revoked" }));
    }),
    http.patch("*/api/v1/runners/:name", async ({ request, params }) => {
      await record(request);
      return HttpResponse.json(runner(String(params.name)));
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
