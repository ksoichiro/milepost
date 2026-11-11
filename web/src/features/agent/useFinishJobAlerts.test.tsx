import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import { expect, test, vi } from "vitest";
import { useFinishTask } from "../../api/mutations";
import { toast } from "../../components/Toast";
import { agentJob } from "../../test/handlers";
import { renderWithProviders } from "../../test/render";
import { server } from "../../test/server";
import { useFinishJobAlerts } from "./useFinishJobAlerts";

// The owner has left the task: nothing watches MOD-1's own job list here, only
// the app-wide alert.
function Probe() {
  useFinishJobAlerts();
  const finish = useFinishTask("MOD-1");
  return (
    <button type="button" onClick={() => finish.mutate({ merge: [] })}>
      go
    </button>
  );
}

test("announcesAFinishThatEndedBeforeAnyPollSawItRunning", async () => {
  const info = vi.spyOn(toast, "info");
  server.use(
    // 202 with the running job, then the job is already done at the first read.
    http.post("*/api/v1/tasks/MOD-1/finish", () => HttpResponse.json(agentJob(), { status: 202 })),
    http.get("*/api/v1/agent-jobs/01JOB0", () =>
      HttpResponse.json(
        agentJob({ state: "succeeded", merged: ["https://github.com/o/r/pull/1"] }),
      ),
    ),
    http.get("*/api/v1/agent-jobs", () =>
      HttpResponse.json({
        items: [agentJob({ state: "succeeded", merged: ["https://github.com/o/r/pull/1"] })],
      }),
    ),
  );
  renderWithProviders(<Probe />, { route: "/" });
  await userEvent.setup().click(await screen.findByRole("button", { name: "go" }));
  await waitFor(() =>
    expect(info).toHaveBeenCalledWith("Finished MOD-1, merged 1 pull request", {
      action: { label: "Open", onClick: expect.any(Function) },
    }),
  );
  expect(info).toHaveBeenCalledTimes(1);
});
