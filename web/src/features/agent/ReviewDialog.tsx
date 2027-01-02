import * as Dialog from "@radix-ui/react-dialog";
import { useQuery } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { useState } from "react";
import { DialogContent } from "../../components/DialogContent";
import { api, expectData } from "../../api/client";
import { queryKeys } from "../../api/queries";
import { Select } from "../../components/Select";
import { useViewport } from "../../lib/useViewport";
import { useChatStart } from "../chat/useChatStart";
import { BACKENDS, BACKEND_CHOICES, backendLabel, choiceLabel, type Backend } from "./choices";
import styles from "./StartDialog.module.css";

export function ReviewDialog({
  taskId,
  sessionId,
  onClose,
}: {
  taskId: string;
  sessionId: string;
  onClose(): void;
}) {
  const prefix = taskId.split("-")[0];
  const navigate = useNavigate();
  const phone = useViewport() === "phone";
  const [edited, setEdited] = useState<string | null>(null);
  const promptQuery = useQuery({
    queryKey: queryKeys.reviewPrompt(taskId, sessionId),
    queryFn: async ({ signal }) =>
      expectData(
        await api.GET("/api/v1/tasks/{id}/agent-sessions/{sid}/review-prompt", {
          params: { path: { id: taskId, sid: sessionId } },
          signal,
        }),
      ).prompt,
  });
  const chat = useChatStart(prefix, {
    task: taskId,
    onStarted: (id) => {
      onClose();
      void navigate({
        to: ".",
        search: (prev: Record<string, unknown>) => ({
          ...prev,
          tab: "ask",
          session: id,
          file: undefined,
        }),
        replace: true,
        resetScroll: false,
      });
    },
  });
  const prompt = edited ?? promptQuery.data ?? "";
  const disabled = chat.pending || chat.blocked !== null;
  return (
    <Dialog.Root
      open
      onOpenChange={(open) => {
        if (!open && !chat.pending) onClose();
      }}
    >
      <Dialog.Portal>
        <Dialog.Overlay className={styles.overlay} />
        <DialogContent
          className={`${phone ? styles.sheet : styles.dialog} ${styles.reviewDialog}`}
          aria-describedby={undefined}
        >
          <Dialog.Title className={styles.title}>Review changes</Dialog.Title>
          <form
            className={styles.form}
            onSubmit={(event) => {
              event.preventDefault();
              chat.submit(prompt);
            }}
          >
            <label className={styles.field}>
              Prompt
              <textarea
                className={styles.control}
                rows={10}
                value={prompt}
                onChange={(event) => setEdited(event.target.value)}
                disabled={disabled}
              />
            </label>
            <div className={styles.selects}>
              <label className={styles.field}>
                Backend
                <Select
                  className={styles.fill}
                  value={chat.backend}
                  disabled={disabled}
                  onChange={(value) => chat.setBackend(value as Backend)}
                  options={BACKENDS.map((value) => ({ value, label: backendLabel(value) }))}
                />
              </label>
              <label className={styles.field}>
                Model
                <Select
                  className={styles.fill}
                  value={chat.choices.model}
                  disabled={disabled}
                  onChange={(model) => chat.setChoices({ ...chat.choices, model })}
                  options={BACKEND_CHOICES[chat.backend].models.map((value) => ({
                    value,
                    label: choiceLabel(value),
                  }))}
                />
              </label>
              <label className={styles.field}>
                Effort
                <Select
                  className={styles.fill}
                  value={chat.choices.effort}
                  disabled={disabled}
                  onChange={(effort) => chat.setChoices({ ...chat.choices, effort })}
                  options={BACKEND_CHOICES[chat.backend].efforts.map((value) => ({
                    value,
                    label: choiceLabel(value),
                  }))}
                />
              </label>
            </div>
            {chat.backend === "codex" && (
              <p>Codex chats run commands in a read-only sandbox without approvals.</p>
            )}
            {promptQuery.isError && <p role="alert">Could not load the review prompt.</p>}
            {chat.error && <p role="alert">{chat.error}</p>}
            {chat.blocked && <p>{chat.blocked}</p>}
            <div className={styles.actions}>
              <button
                className={styles.secondary}
                type="button"
                onClick={onClose}
                disabled={chat.pending}
              >
                Cancel
              </button>
              <button
                className={styles.primary}
                type="submit"
                disabled={disabled || !prompt.trim()}
              >
                Start review
              </button>
            </div>
          </form>
        </DialogContent>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
