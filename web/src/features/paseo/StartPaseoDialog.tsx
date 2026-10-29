import * as Dialog from "@radix-ui/react-dialog";
import { useEffect, useRef, useState, type FormEvent, type KeyboardEvent } from "react";
import { ApiError } from "../../api/client";
import { useOpenPaseoAgent, useStartPaseo } from "../../api/mutations";
import { usePaseoProviders } from "../../api/queries";
import type { PaseoStartInput } from "../../api/types";
import { renderLaunchTextFromPreferences, taskUrl } from "../../lib/launchText";
import { getPreferences, setPreferences } from "../../lib/preferences";
import { useViewport } from "../../lib/useViewport";
import { findBlanks } from "../refine/blanks";
import { pickChoices, type PaseoChoices } from "./choices";
import styles from "./StartPaseoDialog.module.css";

type Props = {
  // Only what the dialog shows and the launch text needs, so a list row works.
  task: { display_id: string; title: string; body: string | null; prefix: string };
  repoPath: string;
  onClose(): void;
};

type Outcome =
  | { kind: "started"; agentId: string }
  // Paseo started the agent but fuda could not record it. Starting again
  // would launch a second agent, so the form is not offered.
  | { kind: "unrecorded"; agentId: string }
  | { kind: "error"; message: string };

function failure(error: Error): Outcome {
  if (error instanceof ApiError) {
    if (error.agentId !== undefined) return { kind: "unrecorded", agentId: error.agentId };
    return { kind: "error", message: error.status === 0 ? "You are offline" : error.detail };
  }
  // The request may have reached the server before the connection dropped.
  return {
    kind: "error",
    message: "The agent may have started. Check Paseo before trying again.",
  };
}

export function StartPaseoDialog({ task, repoPath, onClose }: Props) {
  const phone = useViewport() === "phone";
  const providersQuery = usePaseoProviders(true);
  const start = useStartPaseo(task.display_id);
  const openAgent = useOpenPaseoAgent();
  const [prompt, setPrompt] = useState(() =>
    renderLaunchTextFromPreferences(task, taskUrl(task.prefix, task.display_id)),
  );
  const [picked, setPicked] = useState<PaseoChoices | null>(null);
  const [outcome, setOutcome] = useState<Outcome | null>(null);

  const providers = providersQuery.data;
  // Until the user changes a select, the remembered choice (or the first
  // offer) shows. Computing it here avoids syncing state from the query.
  const saved = getPreferences();
  const choices =
    picked ??
    (providers
      ? pickChoices(providers, {
          provider: saved.paseoProvider,
          model: saved.paseoModel,
          thinking: saved.paseoThinking,
          mode: saved.paseoMode,
        })
      : null);
  const provider = providers?.find((p) => p.id === choices?.provider);
  const models = provider?.models ?? [];
  const model = models.find((m) => m.id === choices?.model);
  const thinkingOptions = model?.thinking ?? [];
  const modeOptions = provider?.modes ?? [];

  const pending = start.isPending;
  const contentRef = useRef<HTMLDivElement>(null);
  // The focused control is disabled while pending, which drops focus to the
  // body and lets list shortcuts (j/k/Enter) act behind the dialog. Parking
  // focus on the dialog keeps them suppressed.
  useEffect(() => {
    if (pending) contentRef.current?.focus();
  }, [pending]);
  const canStart =
    choices !== null && (providers?.length ?? 0) > 0 && prompt.trim() !== "" && !pending;

  function changeProvider(id: string) {
    if (providers === undefined) return;
    setPicked(pickChoices(providers, { provider: id, model: null, thinking: null, mode: null }));
  }

  function changeModel(id: string) {
    if (providers === undefined || choices === null) return;
    setPicked(
      pickChoices(providers, {
        provider: choices.provider,
        model: id,
        thinking: null,
        mode: choices.mode,
      }),
    );
  }

  function submit() {
    if (!canStart) return;
    // Empty values are left out so the server uses Paseo's defaults.
    const input: PaseoStartInput = {
      prompt,
      ...(choices.provider !== "" && { provider: choices.provider }),
      ...(choices.model !== "" && { model: choices.model }),
      ...(choices.thinking !== "" && { thinking: choices.thinking }),
      // Always sent: without --mode Paseo starts in "Always Ask", not in the
      // default mode that provider ls reports.
      ...(choices.mode !== "" && { mode: choices.mode }),
    };
    setPreferences({
      paseoProvider: choices.provider || null,
      paseoModel: choices.model || null,
      paseoThinking: choices.thinking || null,
      paseoMode: choices.mode || null,
    });
    setOutcome(null);
    start.mutate(input, {
      onSuccess: (result) => setOutcome({ kind: "started", agentId: result.agent_id }),
      onError: (error) => setOutcome(failure(error)),
    });
  }

  function onSubmit(formEvent: FormEvent<HTMLFormElement>) {
    formEvent.preventDefault();
    submit();
  }

  function onKeyDown(keyEvent: KeyboardEvent<HTMLFormElement>) {
    if (keyEvent.key === "Enter" && (keyEvent.metaKey || keyEvent.ctrlKey)) {
      keyEvent.preventDefault();
      submit();
    }
  }

  // A warning only: the owner may start on purpose to have the agent
  // work the questions out.
  const openQuestions = findBlanks(task.body ?? "").length;
  const providerError = providersQuery.error;
  const done = outcome?.kind === "started" || outcome?.kind === "unrecorded" ? outcome : null;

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
          <Dialog.Title className={styles.title}>Start {task.display_id} in Paseo</Dialog.Title>
          <p className={styles.repo}>
            <code>{repoPath}</code> (new worktree)
          </p>
          {done ? (
            <div className={styles.result}>
              {done.kind === "started" ? (
                <p role="status">
                  Started agent <code>{done.agentId}</code>
                </p>
              ) : (
                <p role="alert">Agent {done.agentId} started, but the task was not updated</p>
              )}
              <div className={styles.actions}>
                {!phone && (
                  <button
                    type="button"
                    className={styles.secondary}
                    disabled={openAgent.isPending}
                    onClick={() => openAgent.mutate(done.agentId)}
                  >
                    Open in Paseo Desktop
                  </button>
                )}
                <Dialog.Close className={styles.primary}>Close</Dialog.Close>
              </div>
            </div>
          ) : (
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
              {providerError ? (
                <p role="alert" className={styles.error}>
                  {providerError instanceof ApiError ? providerError.detail : providerError.message}
                </p>
              ) : choices === null ? (
                <p className={styles.muted}>Loading providers...</p>
              ) : providers?.length === 0 ? (
                <p role="alert" className={styles.error}>
                  No Paseo providers are available
                </p>
              ) : (
                <div className={styles.selects}>
                  <label className={styles.field}>
                    Provider
                    <select
                      className={styles.control}
                      value={choices.provider}
                      disabled={pending}
                      onChange={(changeEvent) => changeProvider(changeEvent.target.value)}
                    >
                      {providers?.map((p) => (
                        <option key={p.id} value={p.id}>
                          {p.label}
                        </option>
                      ))}
                    </select>
                  </label>
                  <label className={styles.field}>
                    Model
                    <select
                      className={styles.control}
                      value={choices.model}
                      disabled={pending}
                      onChange={(changeEvent) => changeModel(changeEvent.target.value)}
                    >
                      {models.map((m) => (
                        <option key={m.id} value={m.id}>
                          {m.label}
                        </option>
                      ))}
                    </select>
                  </label>
                  {thinkingOptions.length > 0 && (
                    <label className={styles.field}>
                      Thinking
                      <select
                        className={styles.control}
                        value={choices.thinking}
                        disabled={pending}
                        onChange={(changeEvent) =>
                          setPicked({ ...choices, thinking: changeEvent.target.value })
                        }
                      >
                        {thinkingOptions.map((option) => (
                          <option key={option} value={option}>
                            {option}
                          </option>
                        ))}
                      </select>
                    </label>
                  )}
                  {modeOptions.length > 0 && (
                    <label className={styles.field}>
                      Mode
                      <select
                        className={styles.control}
                        value={choices.mode}
                        disabled={pending}
                        onChange={(changeEvent) =>
                          setPicked({ ...choices, mode: changeEvent.target.value })
                        }
                      >
                        {modeOptions.map((option) => (
                          <option key={option.id} value={option.id}>
                            {option.label}
                          </option>
                        ))}
                      </select>
                    </label>
                  )}
                </div>
              )}
              {openQuestions > 0 && (
                <p className={styles.warning}>
                  {openQuestions === 1
                    ? "1 open question remains in the description."
                    : `${openQuestions} open questions remain in the description.`}
                </p>
              )}
              {outcome?.kind === "error" && (
                <p role="alert" className={styles.error}>
                  {outcome.message}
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
          )}
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
