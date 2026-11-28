import { useCallback } from "react";
import { useUpdateTask } from "../../api/mutations";
import type { Task, UpdateTaskInput } from "../../api/types";
import { toast } from "../../components/Toast";
import { planUndo } from "./undoPatch";

// Module level so that the list and the detail share it: only the last change
// stays undoable, because an older Undo would overwrite the newer change.
let lastToast: number | null = null;

// Shows the Undo toast and closes the previous one, so that only the latest
// change (single or bulk) stays undoable.
export function showUndoToast(message: string, onUndo: () => void): void {
  if (lastToast !== null) toast.dismiss(lastToast);
  lastToast = toast.info(message, { action: { label: "Undo", onClick: onUndo } });
}

// Sends a patch and, once the server has taken it, offers an Undo toast for
// the field changes in it.
export function useUndoableUpdate(prefix: string) {
  const { mutate, mutateAsync } = useUpdateTask(prefix);
  return useCallback(
    (task: Task, patch: UpdateTaskInput) => {
      const plan = planUndo(task, patch);
      const id = task.display_id;
      if (!plan) {
        mutate({ id, patch });
        return;
      }
      // mutateAsync, not a per-call onSuccess: those callbacks only run for the
      // latest mutate call and while the component is mounted. A failure is
      // already toasted by the mutation itself.
      mutateAsync({ id, patch }).then(
        (saved) => {
          // null: the write went to the offline queue, which has its own toast.
          if (saved === null) return;
          // expected_updated_at stops the write when the task changed
          // elsewhere in the meantime; the error toast tells the user.
          showUndoToast(plan.message, () =>
            mutate({ id, patch: { ...plan.patch, expected_updated_at: saved.updated_at } }),
          );
        },
        () => {},
      );
    },
    [mutate, mutateAsync],
  );
}
