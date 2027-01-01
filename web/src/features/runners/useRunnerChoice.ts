import { useState } from "react";
import { useProjectRunners, useRunners } from "../../api/queries";
import { runnerSlots } from "./capacity";

// Which runner a new session goes to. Nothing is sent until the owner chooses,
// so the server picks the first one that is online when the start runs.
export function useRunnerChoice(prefix: string, projectPath: string) {
  const runners = useProjectRunners(prefix).data ?? [];
  const [chosen, setChosen] = useState<string | null>(null);
  const first = runners.find((runner) => runner.status === "online") ?? runners[0];
  const value = chosen ?? first?.name ?? "";
  const path = runners.find((runner) => runner.name === value)?.repo_path;
  const slots = runnerSlots(useRunners().data, value);
  return {
    runners,
    value,
    choose: setChosen,
    input: chosen === null ? {} : { runner: chosen },
    path: path || projectPath,
    // How full it is, when it has a limit.
    slots,
  };
}
