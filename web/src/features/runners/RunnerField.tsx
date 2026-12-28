import { Select } from "../../components/Select";
import styles from "../agent/StartDialog.module.css";
import { LOCAL_RUNNER, runnerLabel, runnerStatusText } from "./runnerText";
import type { useRunnerChoice } from "./useRunnerChoice";

export function RunnerField({
  choice,
  disabled,
}: {
  choice: ReturnType<typeof useRunnerChoice>;
  disabled: boolean;
}) {
  if (choice.runners.length < 2) return null;
  const current = choice.runners.find((runner) => runner.name === choice.value);
  return (
    <>
      <label className={styles.field}>
        Runner
        <Select
          className={styles.fill}
          value={choice.value}
          disabled={disabled}
          onChange={choice.choose}
          options={choice.runners.map((runner) => ({
            value: runner.name,
            label: runnerLabel(runner.name),
            description: runnerStatusText(runner),
          }))}
        />
      </label>
      {current !== undefined && current.status !== "online" && (
        <p role="status" className={styles.warning}>
          {runnerLabel(current.name)}:{" "}
          {runnerStatusText(current).replace(/^./, (letter) => letter.toLowerCase())}. The start
          waits until {current.name === LOCAL_RUNNER ? "this server" : current.name} can take it.
        </p>
      )}
    </>
  );
}
