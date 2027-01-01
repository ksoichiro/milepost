import { useState } from "react";
import { useProjectRunners, useRunners } from "../../api/queries";
import { runnerSlots } from "./capacity";
import { LOCAL_RUNNER } from "./runnerText";

// Which runner a new session goes to. Nothing is sent until the owner chooses,
// so the server picks the first one that is online when the start runs.
export function useRunnerChoice(prefix: string, projectPath: string) {
  const list = useProjectRunners(prefix);
  const runners = list.data ?? [];
  const [chosen, setChosen] = useState<string | null>(null);
  const first = runners.find((runner) => runner.status === "online") ?? runners[0];
  const value = chosen ?? first?.name ?? "";
  const current = runners.find((runner) => runner.name === value);
  const all = useRunners().data;
  const slots = runnerSlots(all, value);
  return {
    runners,
    value,
    // Empty until the list is known, so that nothing is said about this server
    // for a project that runs elsewhere.
    id: current?.runner_id ?? (list.isPending ? "" : LOCAL_RUNNER),
    choose: setChosen,
    input: chosen === null ? {} : { runner: chosen },
    path: current?.repo_path || projectPath,
    // How full it is, when it has a limit.
    slots,
    // The CLIs it reported. Missing or empty says nothing about what is there.
    tools: all?.find((runner) => runner.name === (value || LOCAL_RUNNER))?.capabilities.tools,
  };
}
