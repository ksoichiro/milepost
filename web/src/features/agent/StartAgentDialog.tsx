import * as Dialog from "@radix-ui/react-dialog";
import { useEffect, useRef, useState, type FormEvent, type KeyboardEvent } from "react";
import { errorMessage, useStartAgent } from "../../api/mutations";
import { useSettings } from "../../api/queries";
import type { AgentSession, AgentStartInput } from "../../api/types";
import { renderLaunchTextFromPreferences, taskUrl } from "../../lib/launchText";
import { getPreferences, setPreferences } from "../../lib/preferences";
import { useViewport } from "../../lib/useViewport";
import { findBlanks } from "../refine/blanks";
import styles from "../paseo/StartPaseoDialog.module.css";
import {
  EFFORTS,
  MODELS,
  MODES,
  choiceLabel,
  effectiveAgentDefaults,
  pickAgentChoices,
  resolveAgentChoices,
  type AgentChoices,
} from "./choices";

type Props = {
  // Only what the dialog shows and the launch text needs, so a list row works.
  task: { display_id: string; title: string; body: string | null; prefix: string };
  repoPath: string;
  onClose(): void;
  onStarted(session: AgentSession): void;
};

export function StartAgentDialog({ task, repoPath, onClose, onStarted }: Props) {
  const phone = useViewport() === "phone";
  const start = useStartAgent();
  const [prompt, setPrompt] = useState(() =>
    renderLaunchTextFromPreferences(task, taskUrl(task.prefix, task.display_id)),
  );
  const [saved] = useState(() => getPreferences());
  const settings = useSettings();
  const defaults = settings.data ? effectiveAgentDefaults(settings.data) : null;
  // null until the owner changes a select, so the fields follow the settings
  // when they arrive after the dialog opened (design: agent defaults 4.5).
  const [edited, setEdited] = useState<AgentChoices | null>(null);
  const choices =
    edited ??
    resolveAgentChoices(
      pickAgentChoices({
        model: saved.agentModel,
        effort: saved.agentEffort,
        mode: saved.agentMode,
      }),
      saved.agentChoiceDefaults,
      defaults,
    );
  const [error, setError] = useState<string | null>(null);

  const pending = start.isPending;
  const contentRef = useRef<HTMLDivElement>(null);
  // The focused control is disabled while pending, which drops focus to the
  // body and lets list shortcuts act behind the dialog. Parking focus on the
  // dialog keeps them suppressed.
  useEffect(() => {
    if (pending) contentRef.current?.focus();
  }, [pending]);
  const canStart = prompt.trim() !== "" && !pending;

  function submit() {
    if (!canStart) return;
    // Empty values are left out so claude uses its own defaults.
    const input: AgentStartInput = {
      prompt,
      ...(choices.model !== "" && { model: choices.model }),
      ...(choices.effort !== "" && { effort: choices.effort }),
      permission_mode: choices.mode,
    };
    setPreferences({
      agentModel: choices.model || null,
      agentEffort: choices.effort || null,
      agentMode: choices.mode,
      // Without settings the defaults are unknown; keep the recorded ones.
      ...(defaults !== null && { agentChoiceDefaults: defaults }),
    });
    setError(null);
    start.mutate(
      { taskId: task.display_id, input },
      {
        onSuccess: (accepted) => onStarted(accepted.session),
        onError: (failure) => setError(errorMessage(failure)),
      },
    );
  }

  function onSubmit(formEvent: FormEvent<HTMLFormElement>) {
    formEvent.preventDefault();
    submit();
  }

  function onKeyDown(event: KeyboardEvent<HTMLFormElement>) {
    if (event.key === "Enter" && (event.metaKey || event.ctrlKey)) {
      event.preventDefault();
      submit();
    }
  }

  // A warning only: the owner may start on purpose to have the agent
  // work the questions out.
  const openQuestions = findBlanks(task.body ?? "").length;

  return (
    <Dialog.Root
      open
      onOpenChange={(open) => {
        // Closing mid-start would drop the outcome and invite a second start.
        if (!open && !pending) onClose();
      }}
    >
      <Dialog.Portal>
        <Dialog.Overlay className={styles.overlay} />
        <Dialog.Content
          ref={contentRef}
          className={phone ? styles.sheet : styles.dialog}
          aria-describedby={undefined}
        >
          <Dialog.Title className={styles.title}>Start {task.display_id} agent</Dialog.Title>
          <p className={styles.repo}>
            <code>{repoPath}</code> (new worktree)
          </p>
          <form className={styles.form} onSubmit={onSubmit} onKeyDown={onKeyDown}>
            <label className={styles.field}>
              Prompt
              <textarea
                className={styles.control}
                rows={4}
                value={prompt}
                disabled={pending}
                onChange={(changeEvent) => setPrompt(changeEvent.target.value)}
              />
            </label>
            <div className={styles.selects}>
              <label className={styles.field}>
                Model
                <select
                  className={styles.control}
                  value={choices.model}
                  disabled={pending}
                  onChange={(changeEvent) =>
                    setEdited({ ...choices, model: changeEvent.target.value })
                  }
                >
                  {MODELS.map((value) => (
                    <option key={value} value={value}>
                      {choiceLabel(value)}
                    </option>
                  ))}
                </select>
              </label>
              <label className={styles.field}>
                Effort
                <select
                  className={styles.control}
                  value={choices.effort}
                  disabled={pending}
                  onChange={(changeEvent) =>
                    setEdited({ ...choices, effort: changeEvent.target.value })
                  }
                >
                  {EFFORTS.map((value) => (
                    <option key={value} value={value}>
                      {choiceLabel(value)}
                    </option>
                  ))}
                </select>
              </label>
              <label className={styles.field}>
                Mode
                <select
                  className={styles.control}
                  value={choices.mode}
                  disabled={pending}
                  onChange={(changeEvent) =>
                    setEdited({ ...choices, mode: changeEvent.target.value })
                  }
                >
                  {MODES.map((value) => (
                    <option key={value} value={value}>
                      {value}
                    </option>
                  ))}
                </select>
              </label>
            </div>
            {openQuestions > 0 && (
              <p className={styles.warning}>
                {openQuestions === 1
                  ? "1 open question remains in the description."
                  : `${openQuestions} open questions remain in the description.`}
              </p>
            )}
            {error !== null && (
              <p role="alert" className={styles.error}>
                {error}
              </p>
            )}
            <div className={styles.actions}>
              <Dialog.Close className={styles.secondary} type="button" disabled={pending}>
                Cancel
              </Dialog.Close>
              <button className={styles.primary} type="submit" disabled={!canStart}>
                {pending && <span className={styles.spinner} aria-hidden="true" />}
                Start
              </button>
            </div>
          </form>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
