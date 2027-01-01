import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import { expect, test } from "vitest";
import type { components } from "../../api/schema";
import { autoStartFixture, noAgentDefaults } from "../../test/handlers";
import { renderWithProviders } from "../../test/render";
import { runner, serveRunners } from "../../test/runners";
import { server } from "../../test/server";
import { ResumeCard } from "./ResumeCard";

type Schemas = components["schemas"];

const now = new Date(2026, 10, 1, 13, 21);

function session(resumeAt: Date): Schemas["AgentSession"] {
  return {
    id: "s1",
    task_id: "t",
    state: "idle",
    branch: "agent/one",
    worktree_path: "/w/one",
    preview_url: null,
    created_at: "2026-10-31T01:00:00Z",
    resume_at: resumeAt.toISOString(),
  } as Schemas["AgentSession"];
}

test("futureTimeShowsWhenAndHowLong", () => {
  renderWithProviders(<ResumeCard session={session(new Date(2026, 10, 1, 15, 3))} now={now} />);
  expect(screen.getByText("Usage limit reached")).toBeInTheDocument();
  expect(screen.getByText("Resumes automatically at 15:03 (in 1 h 42 min).")).toBeInTheDocument();
});

test("signInFailureShowsRetry", () => {
  renderWithProviders(
    <ResumeCard
      session={{ ...session(new Date(2026, 10, 1, 15, 3)), resume_kind: "sign_in" }}
      now={now}
    />,
  );
  expect(screen.getByText("Not signed in")).toBeInTheDocument();
  expect(screen.getByText("Retries automatically at 15:03 (in 1 h 42 min).")).toBeInTheDocument();
});

test("pastTimeWaitsForASlotWithTheCounts", async () => {
  server.use(
    http.get("*/api/v1/settings", () =>
      HttpResponse.json({
        refine_model: null,
        refine_model_default: null,
        refine_check_model: null,
        refine_check_model_default: "haiku",
        refine_light_model: null,
        refine_light_model_default: "haiku",
        refine_codex_light_model: null,
        refine_codex_light_model_default: "",
        refine_codex_model: null,
        refine_codex_model_default: null,
        refine_codex_check_model: null,
        refine_codex_check_model_default: null,
        refine_auto_start_delay: null,
        refine_auto_start_delay_default: "5m",
        refine_auto_start_limit: null,
        refine_auto_start_limit_default: 1,
        refine_auto_fallbacks: [],
        merge_method: null,
        merge_method_default: "merge",
        launch_template: null,
        launch_template_default: "Work on {id}. Reply in {language}.",
        pr_watch_minutes: 30,
        agent_events_retention_days: 90,
        ...autoStartFixture,
        agent_auto_start_status: {
          ...autoStartFixture.agent_auto_start_status,
          working: 1,
          max_working: 1,
        },
        ...noAgentDefaults,
      } satisfies Schemas["Settings"]),
    ),
  );
  renderWithProviders(<ResumeCard session={session(new Date(2026, 10, 1, 13, 0))} now={now} />);
  expect(await screen.findByText("Waiting for a free slot (1 of 1 working).")).toBeInTheDocument();
});

test("pastTimeWithoutSettingsHasNoCounts", async () => {
  server.use(http.get("*/api/v1/settings", () => HttpResponse.json({}, { status: 500 })));
  renderWithProviders(<ResumeCard session={session(new Date(2026, 10, 1, 13, 0))} now={now} />);
  expect(await screen.findByText("Waiting for a free slot.")).toBeInTheDocument();
});

test("cancelSendsTheDelete", async () => {
  let called = false;
  server.use(
    http.delete("*/api/v1/agent-sessions/s1/auto-resume", () => {
      called = true;
      return new HttpResponse(null, { status: 204 });
    }),
  );
  renderWithProviders(<ResumeCard session={session(new Date(2026, 10, 1, 15, 3))} now={now} />);
  await userEvent.click(screen.getByRole("button", { name: "Cancel auto-resume" }));
  await waitFor(() => expect(called).toBe(true));
});

test("aFullRunnerIsNamedAsWhatIsWaitedFor", async () => {
  serveRunners([runner("local"), runner("studio", { max_sessions: 2, working_sessions: 2 })]);
  renderWithProviders(
    <ResumeCard
      session={{ ...session(new Date(2026, 10, 1, 13, 0)), runner: "studio" }}
      now={now}
    />,
  );
  expect(
    await screen.findByText("Waiting for a free slot on studio (2 of 2 working)."),
  ).toBeInTheDocument();
});
