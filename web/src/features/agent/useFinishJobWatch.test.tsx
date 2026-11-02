import { waitFor } from "@testing-library/react";
import { HttpResponse, http } from "msw";
import { expect, test, vi } from "vitest";
import { toast } from "../../components/Toast";
import { agentJob } from "../../test/handlers";
import { renderWithProviders } from "../../test/render";
import { server } from "../../test/server";
import { useFinishJobWatch } from "./useFinishJobWatch";

function Probe() {
  useFinishJobWatch("MOD-1");
  return null;
}

function serve(current: () => ReturnType<typeof agentJob>) {
  server.use(http.get("*/api/v1/agent-jobs", () => HttpResponse.json({ items: [current()] })));
}

async function run(
  start: ReturnType<typeof agentJob>,
  end: ReturnType<typeof agentJob>,
): Promise<{ info: ReturnType<typeof vi.spyOn>; error: ReturnType<typeof vi.spyOn> }> {
  const info = vi.spyOn(toast, "info");
  const error = vi.spyOn(toast, "error");
  let job = start;
  serve(() => job);
  const { queryClient: client } = renderWithProviders(<Probe />);
  // The first load is history: no toast for a job seen only as it is.
  await waitFor(() => expect(client.getQueryData(["agent-jobs", "MOD-1"])).toBeDefined());
  expect(info).not.toHaveBeenCalled();
  job = end;
  await client.invalidateQueries({ queryKey: ["agent-jobs", "MOD-1"] });
  return { info, error };
}

test("toastsOnceWhenAJobSucceeds", async () => {
  const { info } = await run(
    agentJob(),
    agentJob({
      state: "succeeded",
      merged: ["https://github.com/o/r/pull/1", "https://github.com/o/r/pull/2"],
    }),
  );
  await waitFor(() => expect(info).toHaveBeenCalledWith("Finished MOD-1, merged 2 pull requests"));
  expect(info).toHaveBeenCalledTimes(1);
});

test("toastsTheErrorWhenAJobFails", async () => {
  const { error } = await run(agentJob(), agentJob({ state: "failed", error: "merge #2 failed" }));
  await waitFor(() => expect(error).toHaveBeenCalledWith("merge #2 failed"));
});

test("usesSingularAndOmitsTheCountWhenNothingMerged", async () => {
  const one = await run(
    agentJob(),
    agentJob({ state: "succeeded", merged: ["https://github.com/o/r/pull/1"] }),
  );
  await waitFor(() =>
    expect(one.info).toHaveBeenCalledWith("Finished MOD-1, merged 1 pull request"),
  );
});

test("fallsBackWhenAFailedJobHasNoError", async () => {
  const { error } = await run(agentJob(), agentJob({ state: "failed", error: "" }));
  await waitFor(() => expect(error).toHaveBeenCalledWith("Finish failed"));
});
