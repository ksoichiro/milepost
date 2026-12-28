import * as Dialog from "@radix-ui/react-dialog";
import { Play } from "lucide-react";
import { useEffect, useRef, useState, type FormEvent } from "react";
import { errorMessage, useStartAgent } from "../../api/mutations";
import { useSettings, useWorkKinds } from "../../api/queries";
import type { AgentStartInput, Task } from "../../api/types";
import { ButtonIcon } from "../../components/ButtonIcon";
import { Select } from "../../components/Select";
import { toast } from "../../components/Toast";
import {
  appendWorkKindInstructions,
  renderLaunchText,
  taskUrl,
  workKindInstructions,
} from "../../lib/launchText";
import { useLaunchDefaults } from "../../lib/useLaunchDefaults";
import { useViewport } from "../../lib/useViewport";
import { BACKENDS, backendLabel, choiceLabel, type Backend } from "./choices";
import { failedMessage, freeSlots, leftOutMessage, planBulkStart } from "./bulkStart";
import { useAgentChoices } from "./useAgentChoices";
import { RunnerField } from "../runners/RunnerField";
import { useRunnerChoice } from "../runners/useRunnerChoice";
import styles from "./StartDialog.module.css";

type Props = {
  // The checked tasks, at least two, in list order.
  tasks: Task[];
  prefix: string;
  repoPath: string;
  launchTemplate?: string;
  refineLanguage?: string | null;
  workKinds?: ReadonlyArray<string>;
  onClose(): void;
  // The tasks an agent was started on, so the list can untick them.
  onDone(startedIds: string[]): void;
};

// Starts one agent per checked task after a single confirmation. The choices
// are shared, the prompt of each task is built like auto start builds it.
export function BulkStartDialog({
  tasks,
  prefix,
  repoPath,
  launchTemplate,
  refineLanguage,
  workKinds = [],
  onClose,
  onDone,
}: Props) {
  const phone = useViewport() === "phone";
  const start = useStartAgent();
  const launch = useLaunchDefaults({
    launch_template: launchTemplate,
    refine_language: refineLanguage,
  });
  const kinds = useWorkKinds();
  const runner = useRunnerChoice(prefix, repoPath);
  const { backend, setBackend, choices, edit, options, remember } = useAgentChoices();
  const settings = useSettings();
  // The slots may have changed since the list was loaded.
  const refetchSettings = settings.refetch;
  useEffect(() => {
    void refetchSettings();
  }, [refetchSettings]);
  const plan = planBulkStart(tasks, freeSlots(settings.data?.agent_auto_start_status));
  const [running, setRunning] = useState(false);
  const contentRef = useRef<HTMLDivElement>(null);
  // The focused control is disabled while sending, which drops focus to the
  // body and lets list shortcuts act behind the dialog.
  useEffect(() => {
    if (running) contentRef.current?.focus();
  }, [running]);

  // Work kinds need the definitions; a failed request leaves the text without
  // them rather than blocking Start, as in the dialog for one task.
  const ready =
    launch.template !== undefined &&
    launch.language !== undefined &&
    (workKinds.length === 0 || kinds.data !== undefined || kinds.isError);
  const canStart =
    ready &&
    !running &&
    !settings.isFetching &&
    settings.data !== undefined &&
    plan.start.length > 0;

  function promptFor(task: Task): string {
    const kindText =
      workKinds.length === 0
        ? ""
        : workKindInstructions(
            kinds.data?.work_kinds ?? [],
            workKinds,
            (task.labels ?? []).map((label) => label.name),
          );
    return appendWorkKindInstructions(
      renderLaunchText(
        launch.template ?? "",
        task,
        taskUrl(prefix, task.display_id),
        launch.language ?? "",
      ),
      kindText,
    );
  }

  async function submit() {
    if (!canStart) return;
    setRunning(true);
    remember();
    const started: string[] = [];
    const failed: string[] = [];
    // One after another, so the first tasks of the list are the ones that
    // start and a failure does not stop the others.
    for (const task of plan.start) {
      const input: AgentStartInput = {
        prompt: promptFor(task),
        ...(backend === "codex" && { backend }),
        ...(choices.model !== "" && { model: choices.model }),
        ...(choices.effort !== "" && { effort: choices.effort }),
        permission_mode: choices.mode,
        ...runner.input,
      };
      try {
        await start.mutateAsync({ taskId: task.display_id, input });
        started.push(task.id);
      } catch (failure) {
        failed.push(`${task.display_id} (${errorMessage(failure)})`);
      }
    }
    if (failed.length > 0) toast.error(failedMessage(failed, plan.start.length));
    if (plan.left.length > 0) {
      toast.info(leftOutMessage(plan.left.map((task) => task.display_id)));
    }
    onDone(started);
    onClose();
  }

  function onSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    void submit();
  }

  const count = plan.start.length;
  return (
    <Dialog.Root
      open
      onOpenChange={(open) => {
        // Closing mid-start would drop the outcome and invite a second start.
        if (!open && !running) onClose();
      }}
    >
      <Dialog.Portal>
        <Dialog.Overlay className={styles.overlay} />
        <Dialog.Content
          ref={contentRef}
          className={phone ? styles.sheet : styles.dialog}
          aria-describedby={undefined}
        >
          <Dialog.Title className={styles.title}>Start agents on {tasks.length} tasks</Dialog.Title>
          <p className={styles.repo}>
            <code>{runner.path}</code> (a new worktree for each task)
          </p>
          <form className={styles.form} onSubmit={onSubmit}>
            <ul className={styles.taskList} aria-label="Tasks">
              {tasks.map((task) => (
                <li key={task.id} className={plan.left.includes(task) ? styles.left : undefined}>
                  {task.display_id} {task.title}
                </li>
              ))}
            </ul>
            <RunnerField choice={runner} disabled={running} />
            <div className={styles.selects}>
              <label className={styles.field}>
                Backend
                <Select
                  className={styles.fill}
                  value={backend}
                  disabled={running}
                  onChange={(value) => setBackend(value as Backend)}
                  options={BACKENDS.map((value) => ({ value, label: backendLabel(value) }))}
                />
              </label>
              <label className={styles.field}>
                Model
                <Select
                  className={styles.fill}
                  value={choices.model}
                  disabled={running}
                  onChange={(value) => edit({ ...choices, model: value })}
                  options={options.models.map((value) => ({ value, label: choiceLabel(value) }))}
                />
              </label>
              <label className={styles.field}>
                Effort
                <Select
                  className={styles.fill}
                  value={choices.effort}
                  disabled={running}
                  onChange={(value) => edit({ ...choices, effort: value })}
                  options={options.efforts.map((value) => ({ value, label: choiceLabel(value) }))}
                />
              </label>
              <label className={styles.field}>
                Mode
                <Select
                  className={styles.fill}
                  value={choices.mode}
                  disabled={running}
                  onChange={(value) => edit({ ...choices, mode: value })}
                  options={options.modes.map((value) => ({ value, label: value }))}
                />
              </label>
            </div>
            <p className={styles.muted}>
              Each prompt comes from the project's Launch template and the instructions of the
              task's work kinds. Agents start from the default branch.
            </p>
            {settings.data !== undefined && plan.left.length > 0 && (
              <p role="status" className={styles.warning}>
                {count === 0
                  ? `No free slot: ${settings.data.agent_auto_start_status.working} of ${settings.data.agent_auto_start_status.max_working} agents are working. Nothing will start.`
                  : `${count} of ${tasks.length} tasks will start: the limit is ${settings.data.agent_auto_start_status.max_working} agents working at once. The struck out tasks will not start.`}
              </p>
            )}
            {plan.waiting > 0 && (
              <p className={styles.warning}>
                {plan.waiting === 1
                  ? "1 task is waiting on someone else. Starting it moves it to in progress."
                  : `${plan.waiting} tasks are waiting on someone else. Starting them moves them to in progress.`}
              </p>
            )}
            <div className={styles.actions}>
              <Dialog.Close className={styles.secondary} type="button" disabled={running}>
                Cancel
              </Dialog.Close>
              <button className={styles.primary} type="submit" disabled={!canStart}>
                {running ? (
                  <span className={styles.spinner} aria-hidden="true" />
                ) : (
                  <ButtonIcon icon={Play} />
                )}
                {count === 1 ? "Start 1 agent" : `Start ${count} agents`}
              </button>
            </div>
          </form>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
