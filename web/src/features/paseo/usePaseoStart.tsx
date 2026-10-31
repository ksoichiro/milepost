import { useState, type ReactNode } from "react";
import { useProjects, usePaseoStatus } from "../../api/queries";
import type { StatusCategory } from "../../api/types";
import { toast } from "../../components/Toast";
import { useOnline } from "../../lib/online";
import { StartPaseoDialog } from "./StartPaseoDialog";
import { confirmStart, startBlockReason } from "./startability";

type StartableTask = {
  display_id: string;
  title: string;
  body: string | null;
  status_category: StatusCategory;
};

// Shared by the detail (button and Shift+S) and the list (Shift+S): one place
// decides whether a task can be started and owns the dialog.
export function usePaseoStart(prefix: string, task: StartableTask | undefined) {
  const status = usePaseoStatus();
  const projects = useProjects();
  const online = useOnline();
  // The dialog keeps the task it was opened for, so moving the list selection
  // while it is open does not retarget it.
  const [target, setTarget] = useState<Omit<StartableTask, "status_category"> | null>(null);

  const project = projects.data?.find((candidate) => candidate.prefix === prefix);
  const reason = task && project ? startBlockReason(status.data, project, task, online) : null;

  function request() {
    if (!task || !project) return;
    if (reason !== null) {
      toast.info(reason);
      return;
    }
    if (!confirmStart(task)) return;
    setTarget({ display_id: task.display_id, title: task.title, body: task.body });
  }

  const dialog: ReactNode =
    target && project?.repo_path ? (
      <StartPaseoDialog
        task={{ ...target, prefix }}
        repoPath={project.repo_path}
        onClose={() => setTarget(null)}
      />
    ) : null;

  return { reason, request, dialog };
}
