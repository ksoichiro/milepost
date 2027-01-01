import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import { beforeEach, expect, test } from "vitest";
// Installs the @dnd-kit/core mock, so it comes before anything that imports it.
import "../../test/dnd";
import type { ProjectRunner } from "../../api/types";
import { renderApp } from "../../test/render";
import { projectRunner, runner } from "../../test/runners";
import { selectOption } from "../../test/select";
import { server } from "../../test/server";

let chosen: ProjectRunner[];
let saved: unknown[];
let refusal: string | null;

beforeEach(() => {
  chosen = [];
  saved = [];
  refusal = null;
  server.use(
    http.get("*/api/v1/runners", () =>
      HttpResponse.json([
        runner("local"),
        runner("studio", { online: false, status: "offline" }),
        runner("laptop"),
      ]),
    ),
    http.get("*/api/v1/projects/:prefix/runners", () => HttpResponse.json(chosen)),
    http.put("*/api/v1/projects/:prefix/runners", async ({ request }) => {
      const body = (await request.json()) as { runners: { runner: string; repo_path?: string }[] };
      saved.push(body.runners);
      if (refusal !== null) {
        return HttpResponse.json(
          { title: "Unprocessable Entity", status: 422, detail: refusal },
          { status: 422 },
        );
      }
      chosen = body.runners.map((entry) =>
        projectRunner(entry.runner, { repo_path: entry.repo_path ?? "" }),
      );
      return HttpResponse.json(chosen);
    }),
  );
});

async function section() {
  return screen.findByRole("region", { name: "Runners" });
}

// The section shows up before its runners do.
async function loadedSection() {
  const runners = await section();
  await within(runners).findByRole("combobox");
  return runners;
}

test("anOfflineRunnerIsAddedWithItsPath", async () => {
  const user = userEvent.setup();
  renderApp("/p/MOD/settings");
  const runners = await loadedSection();
  expect(within(runners).queryByRole("list")).toBeNull();
  await selectOption(user, within(runners).getByRole("combobox"), "studio");
  await user.type(await within(runners).findByLabelText("Repository path on studio"), "/src/mod");
  await user.click(within(runners).getByRole("button", { name: "Add" }));
  await waitFor(() => expect(saved).toEqual([[{ runner: "studio", repo_path: "/src/mod" }]]));
  expect(
    await within(runners).findByRole("list", { name: "Runners of this project" }),
  ).toHaveTextContent("Not checked yet");
});

test("theServerIsAddedAtOnceAndTheOrderIsSavedWithThePaths", async () => {
  const user = userEvent.setup();
  chosen = [projectRunner("studio")];
  renderApp("/p/MOD/settings");
  const runners = await loadedSection();
  await selectOption(user, within(runners).getByRole("combobox"), "local");
  const studio = { runner: "studio", repo_path: "/on/studio" };
  await waitFor(() => expect(saved).toEqual([[studio, { runner: "local" }]]));
  await user.click(await within(runners).findByRole("button", { name: "Move This server up" }));
  await waitFor(() => expect(saved.at(-1)).toEqual([{ runner: "local" }, studio]));
  await waitFor(() =>
    expect(within(runners).getByRole("button", { name: "Remove This server" })).toBeEnabled(),
  );
  await user.click(within(runners).getByRole("button", { name: "Remove This server" }));
  await waitFor(() => expect(saved.at(-1)).toEqual([studio]));
});

test("theResultOfThePathCheckIsShown", async () => {
  chosen = [
    projectRunner("studio", {
      check: {
        path: "/on/studio",
        ok: false,
        error: "not a git repository",
        checked_at: "2026-12-28T00:00:00Z",
      },
    }),
    projectRunner("laptop", {
      check: { path: "/on/laptop", ok: true, error: "", checked_at: "2026-12-28T00:00:00Z" },
    }),
  ];
  renderApp("/p/MOD/settings");
  const runners = await loadedSection();
  expect(await within(runners).findByText("not a git repository")).toBeInTheDocument();
  expect(within(runners).getByText("Repository found")).toBeInTheDocument();
});

test("aRefusedChangeIsExplainedInTheSection", async () => {
  const user = userEvent.setup();
  chosen = [projectRunner("studio")];
  refusal = "local merge needs a project with one runner";
  renderApp("/p/MOD/settings");
  const runners = await loadedSection();
  await selectOption(user, within(runners).getByRole("combobox"), "local");
  expect(await within(runners).findByRole("alert")).toHaveTextContent(refusal);
});

test("loadingShowsUntilTheRunnersArrive", async () => {
  let release = () => {};
  const held = new Promise<void>((resolve) => (release = resolve));
  // Returns nothing, so the next handler answers once released.
  server.use(http.get("*/api/v1/projects/:prefix/runners", () => held));
  renderApp("/p/MOD/settings");
  const runners = await section();
  expect(within(runners).getByLabelText("Loading")).toBeInTheDocument();
  expect(within(runners).queryByRole("alert")).toBeNull();

  release();
  expect(await within(runners).findByRole("combobox")).toBeInTheDocument();
  expect(within(runners).queryByLabelText("Loading")).toBeNull();
});

test("aFailedLoadSaysSoInsteadOfLoading", async () => {
  server.use(
    http.get("*/api/v1/projects/:prefix/runners", () => new HttpResponse(null, { status: 500 })),
  );
  renderApp("/p/MOD/settings");
  const runners = await section();
  expect(await within(runners).findByRole("alert")).toHaveTextContent("Could not load runners");
  expect(within(runners).queryByLabelText("Loading")).toBeNull();
});
