import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { expect, test, vi } from "vitest";
import type { Project } from "../../api/types";
import { toast } from "../../components/Toast";
import { projects, workKind, workKinds, writes } from "../../test/handlers";
import { renderApp } from "../../test/render";
import {
  offlineWait,
  projectRunner,
  runner,
  runnerJob,
  serveProjectRunners,
} from "../../test/runners";
import { server } from "../../test/server";
import { selectOption } from "../../test/select";

test("prefixChangeRequiresConfirm", async () => {
  const user = userEvent.setup();
  const { router } = renderApp("/p/MOD/settings");

  const input = await screen.findByLabelText("Prefix");
  await user.clear(input);
  await user.type(input, "new");
  await user.click(screen.getByRole("button", { name: "Change prefix" }));

  const dialog = await screen.findByRole("alertdialog");
  expect(dialog).toHaveTextContent("Existing IDs change: MOD-42 becomes NEW-42");
  expect(writes.filter((write) => write.method === "PATCH")).toEqual([]);

  await user.click(screen.getByRole("button", { name: "Change prefix and IDs" }));

  await waitFor(() =>
    expect(writes).toContainEqual({ method: "PATCH", id: "MOD", body: { prefix: "NEW" } }),
  );
  await waitFor(() => expect(router.state.location.pathname).toBe("/p/NEW/settings"));
});

test("cancelingThePrefixConfirmSendsNothing", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD/settings");

  const input = await screen.findByLabelText("Prefix");
  await user.clear(input);
  await user.type(input, "NEW");
  await user.click(screen.getByRole("button", { name: "Change prefix" }));
  await user.click(await screen.findByRole("button", { name: "Cancel" }));

  expect(writes.filter((write) => write.method === "PATCH")).toEqual([]);
});

test("renameProjectAutosaves", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD/settings");

  const name = await screen.findByLabelText("Project name");
  await user.clear(name);
  await user.type(name, "Ore mod");

  await waitFor(
    () => expect(writes).toContainEqual({ method: "PATCH", id: "MOD", body: { name: "Ore mod" } }),
    {
      timeout: 3000,
    },
  );
});

test("archiveProjectConfirmsThenGoesHome", async () => {
  const user = userEvent.setup();
  const { router } = renderApp("/p/MOD/settings");

  await user.click(await screen.findByRole("button", { name: "Archive project" }));
  expect(writes.filter((write) => write.method === "PATCH")).toEqual([]);
  await user.click(await screen.findByRole("button", { name: "Archive" }));

  await waitFor(() =>
    expect(writes).toContainEqual({ method: "PATCH", id: "MOD", body: { archived: true } }),
  );
  // "/" falls back to the first project that is still open.
  await waitFor(() => expect(router.state.location.pathname).toBe("/p/FUDA"));
});

test("repoPathAutosaves", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD/settings");

  await user.type(await screen.findByLabelText("Local repository path"), "/src/mod");

  await waitFor(
    () =>
      expect(writes).toContainEqual({
        method: "PATCH",
        id: "MOD",
        body: { repo_path: "/src/mod" },
      }),
    { timeout: 3000 },
  );
});

test("repoPathClearSendsEmpty", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD/settings");

  const input = await screen.findByLabelText("Local repository path");
  await user.type(input, "/src/mod");
  await waitFor(() => expect(writes).toHaveLength(1), { timeout: 3000 });
  await user.clear(input);

  await waitFor(
    () => expect(writes).toContainEqual({ method: "PATCH", id: "MOD", body: { repo_path: "" } }),
    { timeout: 3000 },
  );
});

test("repoPath422ShowsError", async () => {
  const toastError = vi.spyOn(toast, "error");
  try {
    server.use(
      http.patch(
        "*/api/v1/projects/:prefix",
        () =>
          HttpResponse.json(
            { title: "Unprocessable Entity", status: 422, detail: "repo_path must be absolute" },
            { status: 422 },
          ),
        { once: true },
      ),
    );
    const user = userEvent.setup();
    renderApp("/p/MOD/settings");

    await user.type(await screen.findByLabelText("Local repository path"), "relative");

    await waitFor(() => expect(toastError).toHaveBeenCalledWith("repo_path must be absolute"), {
      timeout: 3000,
    });
  } finally {
    toastError.mockRestore();
  }
});

function projectWithLocalFiles(files: string[] | null) {
  return http.get("*/api/v1/projects", () =>
    HttpResponse.json([
      {
        id: "01PROJMOD",
        prefix: "MOD",
        name: "Minecraft mod",
        description: "",
        next_task_number: 4,
        open_task_count: 3,
        archived_at: null,
        repo_path: "/work/mod",
        refine_language: null,
        refine_auto_apply: true,
        agent_local_files: files,
        created_at: "2026-01-01T00:00:00Z",
        updated_at: "2026-01-01T00:00:00Z",
      },
    ]),
  );
}

test("shows the agent local files one per line", async () => {
  server.use(projectWithLocalFiles(["secrets.txt", "config/*.local.json"]));
  renderApp("/p/MOD/settings");

  const field = await screen.findByLabelText("Agent local files");
  await waitFor(() => expect(field).toHaveValue("secrets.txt\nconfig/*.local.json"));
});

test("saves one pattern per line", async () => {
  server.use(projectWithLocalFiles(null));
  const user = userEvent.setup();
  renderApp("/p/MOD/settings");

  const field = await screen.findByLabelText("Agent local files");
  await user.type(field, " a \n\n b");

  await waitFor(
    () =>
      expect(writes).toContainEqual({
        method: "PATCH",
        id: "MOD",
        body: { agent_local_files: ["a", "b"] },
      }),
    { timeout: 3000 },
  );
});

test("saves an empty list when cleared", async () => {
  server.use(projectWithLocalFiles(["secrets.txt"]));
  const user = userEvent.setup();
  renderApp("/p/MOD/settings");

  const field = await screen.findByLabelText("Agent local files");
  await waitFor(() => expect(field).toHaveValue("secrets.txt"));
  await user.clear(field);

  await waitFor(
    () =>
      expect(writes).toContainEqual({
        method: "PATCH",
        id: "MOD",
        body: { agent_local_files: [] },
      }),
    { timeout: 3000 },
  );
});

test("saves the refine instructions", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD/settings");

  const field = await screen.findByLabelText("Refine instructions");
  await user.type(field, "Skip naming questions");

  await waitFor(
    () =>
      expect(writes).toContainEqual({
        method: "PATCH",
        id: "MOD",
        body: { refine_instructions: "Skip naming questions" },
      }),
    { timeout: 3000 },
  );
});

test("workKindsChecklistSavesTheCheckedKindsInOrder", async () => {
  const user = userEvent.setup();
  workKinds.push(workKind(1, { name: "review" }), workKind(2, { name: "spike" }));
  renderApp("/p/MOD/settings");

  await user.click(await screen.findByRole("checkbox", { name: "spike" }));
  await waitFor(() =>
    expect(writes).toContainEqual({ method: "PATCH", id: "MOD", body: { work_kinds: ["spike"] } }),
  );
  await waitFor(() => expect(screen.getByRole("checkbox", { name: "spike" })).toBeChecked());
  await user.click(screen.getByRole("checkbox", { name: "review" }));
  await waitFor(() =>
    expect(writes).toContainEqual({
      method: "PATCH",
      id: "MOD",
      body: { work_kinds: ["spike", "review"] },
    }),
  );
});

test("saves the launch template and previews it with the sample task", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD/settings");

  const field = await screen.findByLabelText("Launch template");
  expect(await screen.findByTestId("launch-preview")).toHaveTextContent(
    "Work on MOD-42. Reply in Japanese.",
  );
  await user.type(field, "Work on {{id}: {{title}");

  await waitFor(
    () =>
      expect(writes).toContainEqual({
        method: "PATCH",
        id: "MOD",
        body: { launch_template: "Work on {id}: {title}" },
      }),
    { timeout: 3000 },
  );
  // The preview follows the saved value.
  await waitFor(() =>
    expect(screen.getByTestId("launch-preview")).toHaveTextContent("Work on MOD-42: Example task"),
  );
});

test("resetsTheLaunchTemplateToTheInheritedOne", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD/settings");

  const field = await screen.findByLabelText("Launch template");
  const reset = screen.getByRole("button", { name: "Reset to default" });
  await waitFor(() =>
    expect(field).toHaveAttribute("placeholder", "Work on {id}. Reply in {language}."),
  );
  expect(reset).toBeDisabled();
  await user.type(field, "Work on {{id}");
  await waitFor(() => expect(reset).toBeEnabled(), { timeout: 3000 });
  await user.click(reset);
  await waitFor(() =>
    expect(writes).toContainEqual({ method: "PATCH", id: "MOD", body: { launch_template: "" } }),
  );
  await waitFor(() => expect(field).toHaveValue(""));
});

test("integrationSelectDefaultsToPullRequestsAndSavesLocalMerge", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD/settings");

  const select = await screen.findByLabelText("Integration");
  expect(select).toHaveAttribute("data-value", "pr");
  await selectOption(user, select, "local-merge");

  await waitFor(() =>
    expect(writes).toContainEqual({
      method: "PATCH",
      id: "MOD",
      body: { integration: "local-merge" },
    }),
  );
});

test("mergeMethodSelectDefaultsToThePreferencesAndSavesSquash", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD/settings");

  const select = await screen.findByLabelText("Merge method");
  expect(select).toHaveAttribute("data-value", "");
  await selectOption(user, select, "squash");

  await waitFor(() =>
    expect(writes).toContainEqual({
      method: "PATCH",
      id: "MOD",
      body: { merge_method: "squash" },
    }),
  );
});

test("refineAutoBackendSelectDefaultsToServerDefaultAndSavesCodex", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD/settings");

  const select = await screen.findByLabelText("Automatic refine runs on");
  expect(select).toHaveAttribute("data-value", "");
  await selectOption(user, select, "codex");

  await waitFor(() =>
    expect(writes).toContainEqual({
      method: "PATCH",
      id: "MOD",
      body: { refine_auto_backend: "codex" },
    }),
  );
});

test("refineLanguagePlaceholderShowsDefault", async () => {
  renderApp("/p/MOD/settings");

  const input = await screen.findByLabelText("Language");
  await waitFor(() => expect(input).toHaveAttribute("placeholder", "Japanese (default)"));
});

test("refineAutoApplyCheckboxReflectsAndSavesTheProject", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD/settings");

  const box = await screen.findByLabelText("Apply refine proposals automatically");
  expect(box).toBeChecked();
  expect(screen.getByText(/still wait for Apply/)).toBeInTheDocument();
  await user.click(box);

  await waitFor(() =>
    expect(writes).toContainEqual({
      method: "PATCH",
      id: "MOD",
      body: { refine_auto_apply: false },
    }),
  );
});

test("refineReviewToTodoBoxSavesTheProject", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD/settings");

  const box = await screen.findByLabelText("Move to Todo when a refinement is marked reviewed");
  expect(box).toBeChecked();
  await user.click(box);

  await waitFor(() =>
    expect(writes).toContainEqual({
      method: "PATCH",
      id: "MOD",
      body: { refine_review_to_todo: false },
    }),
  );
});

test("mergedReviewBoxSavesTheProject", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD/settings");

  const box = await screen.findByLabelText("Review merges in the Merged view");
  expect(box).toBeChecked();
  await user.click(box);

  await waitFor(() =>
    expect(writes).toContainEqual({
      method: "PATCH",
      id: "MOD",
      body: { merged_review_enabled: false },
    }),
  );
});

test("autoCloseBoxIsOffByDefaultAndSavesTheProject", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD/settings");

  const box = await screen.findByLabelText("Close finished tasks automatically");
  expect(box).not.toBeChecked();
  await user.click(box);

  await waitFor(() =>
    expect(writes).toContainEqual({
      method: "PATCH",
      id: "MOD",
      body: { auto_close_merged: true },
    }),
  );
});

test("weeklyRefineAnalysisSwitchSavesTheProject", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD/settings");

  const toggle = await screen.findByRole("switch", { name: "Weekly refine analysis" });
  expect(toggle).not.toBeChecked();
  await user.click(toggle);

  await waitFor(() =>
    expect(writes).toContainEqual({
      method: "PATCH",
      id: "MOD",
      body: { refine_analysis_enabled: true },
    }),
  );
});

test("refineAutoApplyFailureIsReportedAndBoxKeepsServerValue", async () => {
  const toastError = vi.spyOn(toast, "error");
  try {
    server.use(
      http.patch("*/api/v1/projects/:prefix", () =>
        HttpResponse.json(
          { title: "Internal Server Error", status: 500, detail: "boom" },
          { status: 500 },
        ),
      ),
    );
    const user = userEvent.setup();
    renderApp("/p/MOD/settings");

    const box = await screen.findByLabelText("Apply refine proposals automatically");
    await user.click(box);

    await waitFor(() => expect(toastError).toHaveBeenCalled());
    await waitFor(() => expect(box).toBeChecked());
  } finally {
    toastError.mockRestore();
  }
});

test("refineAutoStartIsDisabledUntilTheProjectHasARepositoryPath", async () => {
  renderApp("/p/MOD/settings");

  const box = await screen.findByLabelText("Refine tasks automatically after a quiet period");
  expect(box).not.toBeChecked();
  expect(box).toBeDisabled();
  expect(screen.getByText(/Set a repository path first: automatic refine/)).toBeInTheDocument();
});

test("refineAutoStartCheckboxSavesTheProject", async () => {
  server.use(
    http.get("*/api/v1/projects", () =>
      HttpResponse.json([
        {
          id: "01PROJMOD",
          prefix: "MOD",
          name: "Minecraft mod",
          description: "",
          next_task_number: 4,
          open_task_count: 3,
          archived_at: null,
          repo_path: "/work/mod",
          refine_language: null,
          refine_auto_apply: true,
          refine_auto_start: false,
          created_at: "2026-01-01T00:00:00Z",
          updated_at: "2026-01-01T00:00:00Z",
        },
      ]),
    ),
  );
  const user = userEvent.setup();
  renderApp("/p/MOD/settings");

  const box = await screen.findByLabelText("Refine tasks automatically after a quiet period");
  await waitFor(() => expect(box).toBeEnabled());
  await user.click(box);

  await waitFor(() =>
    expect(writes).toContainEqual({
      method: "PATCH",
      id: "MOD",
      body: { refine_auto_start: true },
    }),
  );
});

test("agentAutoStartIsDisabledUntilTheProjectHasARepositoryPath", async () => {
  renderApp("/p/MOD/settings");

  const box = await screen.findByLabelText("Start agents on Todo tasks automatically");
  expect(box).not.toBeChecked();
  expect(box).toBeDisabled();
});

test("agentAutoStartCheckboxSavesTheProject", async () => {
  server.use(
    http.get("*/api/v1/projects", () =>
      HttpResponse.json([
        {
          id: "01PROJMOD",
          prefix: "MOD",
          name: "Minecraft mod",
          description: "",
          next_task_number: 4,
          open_task_count: 3,
          archived_at: null,
          repo_path: "/work/mod",
          refine_language: null,
          refine_auto_apply: true,
          agent_auto_start: false,
          created_at: "2026-01-01T00:00:00Z",
          updated_at: "2026-01-01T00:00:00Z",
        },
      ]),
    ),
  );
  const user = userEvent.setup();
  renderApp("/p/MOD/settings");

  const box = await screen.findByLabelText("Start agents on Todo tasks automatically");
  await waitFor(() => expect(box).toBeEnabled());
  await user.click(box);

  await waitFor(() =>
    expect(writes).toContainEqual({
      method: "PATCH",
      id: "MOD",
      body: { agent_auto_start: true },
    }),
  );
});

test.each([
  { autoStart: false, unblocked: false, enabled: false, saved: undefined },
  { autoStart: true, unblocked: false, enabled: true, saved: true },
  { autoStart: false, unblocked: true, enabled: true, saved: false },
])("startAfterPrerequisiteCheckbox %o", async ({ autoStart, unblocked, enabled, saved }) => {
  server.use(
    http.get("*/api/v1/projects", () =>
      HttpResponse.json([
        {
          id: "01PROJMOD",
          prefix: "MOD",
          name: "Minecraft mod",
          description: "",
          next_task_number: 4,
          open_task_count: 3,
          archived_at: null,
          repo_path: "/work/mod",
          refine_language: null,
          refine_auto_apply: true,
          agent_auto_start: autoStart,
          agent_auto_start_unblocked: unblocked,
          created_at: "2026-01-01T00:00:00Z",
          updated_at: "2026-01-01T00:00:00Z",
        },
      ]),
    ),
  );
  const user = userEvent.setup();
  renderApp("/p/MOD/settings");

  // The box above it is enabled once the project with its repository is loaded.
  await waitFor(() =>
    expect(screen.getByLabelText("Start agents on Todo tasks automatically")).toBeEnabled(),
  );
  const box = screen.getByLabelText(/^Also start a task outside the auto start hours/);
  if (!enabled) {
    expect(box).toBeDisabled();
    return;
  }
  expect(box).toBeEnabled();
  await user.click(box);
  await waitFor(() =>
    expect(writes).toContainEqual({
      method: "PATCH",
      id: "MOD",
      body: { agent_auto_start_unblocked: saved },
    }),
  );
});

test("everySectionSaysHowItSaves", async () => {
  renderApp("/p/MOD/settings");

  for (const [name, text] of [
    ["Project", /Text fields save by themselves/],
    ["Statuses", /Renames save by themselves/],
    ["Task types", /Renames save by themselves/],
  ] as const) {
    const section = (await screen.findByRole("heading", { name })).closest("section");
    expect(section).toHaveTextContent(text);
  }
});

test("createRepositoryWithoutUrlInitsAndShowsBackupNote", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD/settings");

  await user.click(await screen.findByRole("button", { name: "Create repository" }));

  await waitFor(() =>
    expect(writes).toContainEqual({ method: "POST", id: "MOD/repository", body: {} }),
  );
  expect(await screen.findByText(/back the directory up yourself/)).toBeInTheDocument();
  expect(screen.queryByRole("button", { name: "Create repository" })).not.toBeInTheDocument();
  expect(await screen.findByLabelText("Local repository path")).toHaveValue("/repos/mod");
});

test("createRepositoryClonesTheUrl", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD/settings");

  await user.type(await screen.findByLabelText("Remote URL"), " git@github.com:me/notes.git ");
  await user.click(screen.getByRole("button", { name: "Create repository" }));

  await waitFor(() =>
    expect(writes).toContainEqual({
      method: "POST",
      id: "MOD/repository",
      body: { url: "git@github.com:me/notes.git" },
    }),
  );
  expect(
    await screen.findByText(/cloned this repository from git@github.com:me\/notes.git/),
  ).toBeInTheDocument();
});

test("createRepositoryShowsGitsMessageInline", async () => {
  const toastError = vi.spyOn(toast, "error");
  try {
    server.use(
      http.post(
        "*/api/v1/projects/:prefix/repository",
        () =>
          HttpResponse.json(
            {
              title: "Unprocessable Entity",
              status: 422,
              detail: "git clone https://example.com/x failed: repository not found",
            },
            { status: 422 },
          ),
        { once: true },
      ),
    );
    const user = userEvent.setup();
    renderApp("/p/MOD/settings");

    await user.type(await screen.findByLabelText("Remote URL"), "https://example.com/x");
    await user.click(screen.getByRole("button", { name: "Create repository" }));

    // Toasts left by earlier tests are alerts too, so match the text.
    expect(await screen.findByText(/repository not found/)).toHaveAttribute("role", "alert");
    expect(toastError).not.toHaveBeenCalled();
    expect(screen.getByRole("button", { name: "Create repository" })).toBeEnabled();
  } finally {
    toastError.mockRestore();
  }
});

// Serves MOD as the server answers after a runner was asked for the repository.
function askedRunner(over: Partial<Project>) {
  const mod = projects.find((project) => project.prefix === "MOD");
  if (mod) Object.assign(mod, over);
}

test("createRepositoryWaitsForAnOfflineRunnerAndCanBeCanceled", async () => {
  const user = userEvent.setup();
  let canceled = "";
  server.use(
    http.post("*/api/v1/projects/:prefix/repository", () => {
      askedRunner({
        repo_creation: { job_id: "j1", state: "waiting", runner: "studio", wait: offlineWait },
      });
      return HttpResponse.json(projects.find((project) => project.prefix === "MOD"));
    }),
    http.post("*/api/v1/runner-jobs/:id/cancel", ({ params }) => {
      canceled = String(params.id);
      askedRunner({ repo_creation: undefined });
      return HttpResponse.json(runnerJob(canceled, { state: "canceled" }));
    }),
  );
  renderApp("/p/MOD/settings");

  await user.click(await screen.findByRole("button", { name: "Create repository" }));
  const notice = (await screen.findByText(/studio is offline since/)).closest("div")!;
  expect(notice).toHaveTextContent("Create repository: Waiting for a runner.");
  expect(screen.queryByRole("button", { name: "Create repository" })).not.toBeInTheDocument();

  await user.click(within(notice).getByRole("button", { name: "Cancel" }));
  expect(await screen.findByRole("button", { name: "Create repository" })).toBeEnabled();
  expect(canceled).toBe("j1");
});

test("createRepositoryShowsTheRunnerAtWork", async () => {
  askedRunner({ repo_creation: { job_id: "j1", state: "running", runner: "studio" } });
  renderApp("/p/MOD/settings");

  expect(await screen.findByText("Creating the repository on studio…")).toBeInTheDocument();
  expect(screen.queryByRole("button", { name: "Create repository" })).not.toBeInTheDocument();
});

test("createRepositoryShowsWhyTheRunnerFailedAndOffersAnotherTry", async () => {
  askedRunner({
    repo_creation: { job_id: "j1", state: "failed", runner: "studio", error: "/repos/mod exists" },
  });
  renderApp("/p/MOD/settings");

  expect(await screen.findByText("/repos/mod exists")).toHaveAttribute("role", "alert");
  expect(screen.getByRole("button", { name: "Create repository" })).toBeEnabled();
});

test("aRepositoryOnARunnerOffersNoCreate", async () => {
  askedRunner({ runner_paths: [{ runner: "studio", repo_path: "/repos/mod" }] });
  renderApp("/p/MOD/settings");

  expect(await screen.findByText(/This server has no copy/)).toBeInTheDocument();
  expect(screen.queryByRole("button", { name: "Create repository" })).not.toBeInTheDocument();
});

// The list of runners is not polled while it is empty.
test("aRepositoryMadeOnARunnerShowsUpInTheRunners", async () => {
  const user = userEvent.setup();
  server.use(
    http.get("*/api/v1/runners", () => HttpResponse.json([runner("studio")])),
    http.post("*/api/v1/projects/:prefix/repository", () => {
      askedRunner({ runner_paths: [{ runner: "studio", repo_path: "/on/studio" }] });
      serveProjectRunners([
        projectRunner("studio", {
          check: { path: "/on/studio", ok: true, error: "", checked_at: "2026-12-01T00:00:00Z" },
        }),
      ]);
      return HttpResponse.json(projects.find((project) => project.prefix === "MOD"));
    }),
  );
  renderApp("/p/MOD/settings");

  await user.click(await screen.findByRole("button", { name: "Create repository" }));
  expect(await screen.findByText("Repository found")).toBeInTheDocument();
});

test("projectWithRepoPathOffersNoCreate", async () => {
  server.use(
    http.get("*/api/v1/projects", () =>
      HttpResponse.json([
        {
          id: "01PROJMOD",
          prefix: "MOD",
          name: "Minecraft mod",
          description: "",
          next_task_number: 1,
          archived_at: null,
          created_at: "2026-10-24T00:00:00Z",
          updated_at: "2026-10-24T00:00:00Z",
          repo_path: "/work/mod",
          refine_language: null,
          open_task_count: 0,
        },
      ]),
    ),
  );
  renderApp("/p/MOD/settings");

  expect(await screen.findByLabelText("Local repository path")).toHaveValue("/work/mod");
  expect(screen.queryByRole("button", { name: "Create repository" })).not.toBeInTheDocument();
  expect(screen.queryByText(/back the directory up/)).not.toBeInTheDocument();
});

test("useAsInboxLocksRepositoryAndArchive", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD/settings");

  const box = await screen.findByRole("checkbox", { name: "Use as inbox" });
  expect(box).not.toBeChecked();
  expect(screen.getByRole("button", { name: "Archive project" })).toBeEnabled();
  await user.click(box);

  await waitFor(() =>
    expect(writes).toContainEqual({ method: "PATCH", id: "MOD", body: { inbox: true } }),
  );
  await waitFor(() => expect(box).toBeChecked());
  // The inbox cannot have a repository or be archived.
  expect(screen.queryByLabelText("Local repository path")).not.toBeInTheDocument();
  expect(screen.queryByRole("button", { name: "Create repository" })).not.toBeInTheDocument();
  expect(screen.getByRole("button", { name: "Archive project" })).toBeDisabled();
  expect(screen.getByText(/Clear "Use as inbox" before archiving/)).toBeInTheDocument();
});

test("useAsInboxIsOffWhileTheProjectHasARepository", async () => {
  const mod = projects.find((project) => project.prefix === "MOD");
  if (mod) mod.repo_path = "/src/mod";
  renderApp("/p/MOD/settings");

  expect(await screen.findByRole("checkbox", { name: "Use as inbox" })).toBeDisabled();
  expect(screen.getByText(/Clear the repository path first/)).toBeInTheDocument();
});

test("saves the agent instruction paths one per line", async () => {
  server.use(projectWithLocalFiles(null));
  const user = userEvent.setup();
  renderApp("/p/MOD/settings");

  const field = await screen.findByLabelText("Agent instruction paths");
  await user.type(field, "docs/**\n\n RULES.md ");

  await waitFor(
    () =>
      expect(writes).toContainEqual({
        method: "PATCH",
        id: "MOD",
        body: { instruction_paths: ["docs/**", "RULES.md"] },
      }),
    { timeout: 3000 },
  );
});

test("autoMergeSelectDefaultsToOffAndSavesDocsTests", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD/settings");

  const select = await screen.findByLabelText("Automatic merge");
  expect(select).toHaveAttribute("data-value", "off");
  await selectOption(user, select, "docs_tests");

  await waitFor(() =>
    expect(writes).toContainEqual({
      method: "PATCH",
      id: "MOD",
      body: { auto_merge: "docs_tests" },
    }),
  );
});

test("autoMergeSelectSavesCode", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD/settings");

  const select = await screen.findByLabelText("Automatic merge");
  await selectOption(user, select, "code");

  await waitFor(() =>
    expect(writes).toContainEqual({
      method: "PATCH",
      id: "MOD",
      body: { auto_merge: "code" },
    }),
  );
});

test("saves the automatic merge check command", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD/settings");

  const field = await screen.findByLabelText("Automatic merge check command");
  await user.type(field, " make ci ");

  await waitFor(
    () =>
      expect(writes).toContainEqual({
        method: "PATCH",
        id: "MOD",
        body: { auto_merge_check_command: "make ci" },
      }),
    { timeout: 3000 },
  );
});

test("autoMergeCheckSourceDefaultsToCommandAndSavesGitHubCI", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD/settings");

  const select = await screen.findByLabelText("Automatic merge check source");
  expect(select).toHaveAttribute("data-value", "command");
  expect(screen.getByText(/Empty means only documentation-only changes pass/)).toBeInTheDocument();
  await selectOption(user, select, "github_ci");

  await waitFor(() =>
    expect(writes).toContainEqual({
      method: "PATCH",
      id: "MOD",
      body: { auto_merge_check_source: "github_ci" },
    }),
  );
  // The command's hint no longer promises what is not true for this source.
  expect(await screen.findByText("Not used while the check source is GitHub CI.")).toBeVisible();
  expect(screen.queryByText(/Empty means only documentation-only changes pass/)).toBeNull();
});

test("githubCIAndLocalMergeCannotBeChosenTogether", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD/settings");

  // Local merge first: GitHub CI is offered but disabled.
  await selectOption(user, await screen.findByLabelText("Integration"), "local-merge");
  const source = await screen.findByLabelText("Automatic merge check source");
  await user.click(source);
  const ci = within(await screen.findByRole("listbox"))
    .getAllByRole("option")
    .find((option) => option.getAttribute("data-value") === "github_ci");
  expect(ci).toHaveAttribute("aria-disabled", "true");
  await user.keyboard("{Escape}");

  // Back to pull requests, choose GitHub CI: now local merge is the disabled one.
  await selectOption(user, screen.getByLabelText("Integration"), "pr");
  await selectOption(user, screen.getByLabelText("Automatic merge check source"), "github_ci");
  await waitFor(() =>
    expect(writes).toContainEqual({
      method: "PATCH",
      id: "MOD",
      body: { auto_merge_check_source: "github_ci" },
    }),
  );
  await waitFor(() =>
    expect(screen.getByLabelText("Automatic merge check source")).toHaveAttribute(
      "data-value",
      "github_ci",
    ),
  );
  await user.click(screen.getByLabelText("Integration"));
  const local = within(await screen.findByRole("listbox"))
    .getAllByRole("option")
    .find((option) => option.getAttribute("data-value") === "local-merge");
  expect(local).toHaveAttribute("aria-disabled", "true");
});

test("aFailedLoadSaysSoInsteadOfLoading", async () => {
  server.use(
    http.get("*/api/v1/projects/:prefix/statuses", () => new HttpResponse(null, { status: 500 })),
  );
  renderApp("/p/MOD/settings");
  expect(await screen.findByText("Could not load settings.")).toHaveAttribute("role", "alert");
  expect(screen.queryByLabelText("Loading")).toBeNull();
});
