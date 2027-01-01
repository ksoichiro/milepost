import * as Dialog from "@radix-ui/react-dialog";
import { useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { FolderInput } from "lucide-react";
import { useState, type FormEvent } from "react";
import { DialogContent } from "../../components/DialogContent";
import { api, ApiError, expectData } from "../../api/client";
import { queryKeys, useProjects } from "../../api/queries";
import type { TaskDetail } from "../../api/types";
import { ButtonIcon } from "../../components/ButtonIcon";
import { Select } from "../../components/Select";
import { toast } from "../../components/Toast";
import styles from "./MoveProjectDialog.module.css";
import { describeChanges, moveBlocker } from "./moveProject";

type Props = {
  task: TaskDetail;
  open: boolean;
  onOpenChange(open: boolean): void;
};

export function MoveProjectDialog({ task, open, onOpenChange }: Props) {
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const projects = useProjects();
  const targets = (projects.data ?? []).filter(
    (p) => p.archived_at === null && p.prefix !== task.prefix,
  );
  const [target, setTarget] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [pending, setPending] = useState(false);
  const blocker = moveBlocker(task);
  const chosen = target !== "" ? target : (targets[0]?.prefix ?? "");

  async function move(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (chosen === "") return;
    setPending(true);
    setError(null);
    try {
      const res = expectData(
        await api.POST("/api/v1/tasks/{id}/project", {
          params: { path: { id: task.display_id } },
          body: { project: chosen },
        }),
      );
      void queryClient.invalidateQueries({ queryKey: queryKeys.tasksPrefix(task.prefix) });
      void queryClient.invalidateQueries({ queryKey: queryKeys.tasksPrefix(res.task.prefix) });
      void queryClient.invalidateQueries({ queryKey: queryKeys.projects });
      queryClient.removeQueries({ queryKey: queryKeys.task(task.display_id) });
      onOpenChange(false);
      const changes = res.changes ?? [];
      toast.info(
        `Moved ${res.old_display_id} to ${res.task.display_id}` +
          (changes.length > 0 ? `. ${describeChanges(changes)}` : ""),
        { sticky: changes.length > 0 },
      );
      await navigate({
        to: "/p/$prefix/tasks/$id",
        params: { prefix: res.task.prefix, id: res.task.display_id },
      });
    } catch (err) {
      setError(err instanceof ApiError ? err.detail : "Could not reach the server.");
    } finally {
      setPending(false);
    }
  }

  return (
    <Dialog.Root open={open} onOpenChange={onOpenChange}>
      <Dialog.Portal>
        <Dialog.Overlay className={styles.overlay} />
        <DialogContent className={styles.dialog}>
          <Dialog.Title className={styles.title}>
            Move {task.display_id} to another project
          </Dialog.Title>
          <Dialog.Description className={styles.description}>
            The task gets a new ID there. The old ID keeps working. Type, status and labels are
            matched by name, and the milestone is cleared.
          </Dialog.Description>
          <form className={styles.form} onSubmit={move}>
            {blocker !== null ? (
              <p className={styles.error} role="alert">
                {blocker}
              </p>
            ) : targets.length === 0 ? (
              <p className={styles.description}>There is no other project to move it to.</p>
            ) : (
              <label className={styles.field}>
                Project
                <Select
                  className={styles.fill}
                  value={chosen}
                  onChange={setTarget}
                  options={targets.map((p) => ({
                    value: p.prefix,
                    label: `${p.prefix} · ${p.name}`,
                  }))}
                />
              </label>
            )}
            {error !== null && (
              <p className={styles.error} role="alert">
                {error}
              </p>
            )}
            <div className={styles.actions}>
              <Dialog.Close className={styles.secondary} type="button">
                Cancel
              </Dialog.Close>
              <button
                className={styles.primary}
                type="submit"
                disabled={pending || blocker !== null || chosen === ""}
              >
                <ButtonIcon icon={FolderInput} />
                Move
              </button>
            </div>
          </form>
        </DialogContent>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
