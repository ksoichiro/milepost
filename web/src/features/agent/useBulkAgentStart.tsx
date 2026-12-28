import { useState, type ReactNode } from "react";
import { useAgentStatus, useProjects } from "../../api/queries";
import type { Task } from "../../api/types";
import { toast } from "../../components/Toast";
import { useOnline } from "../../lib/online";
import { BulkStartDialog } from "./BulkStartDialog";
import { PROJECT_LOADING, agentStartBlockReason } from "./useAgentStart";
import { repoPathText } from "../../lib/repoPath";

// The bar button and Shift+A of a list with two or more rows ticked. It has the
// block reasons of a start on one task, except the ones about that task's own
// sessions: those come back as a conflict for the task and are named.
export function useBulkAgentStart(prefix: string, tasks: Task[], untick: (ids: string[]) => void) {
  const status = useAgentStatus();
  const projects = useProjects();
  const online = useOnline();
  // The dialog keeps the tasks it was opened for, so a change of the ticks or
  // a refetch behind it does not retarget it.
  const [target, setTarget] = useState<Task[] | null>(null);
  const project = projects.data?.find((candidate) => candidate.prefix === prefix);

  function request() {
    if (tasks.length < 2) return;
    const reason = project
      ? agentStartBlockReason(status.data, project, online)
      : projects.isPending
        ? PROJECT_LOADING
        : null;
    if (reason !== null) {
      toast.info(reason);
      return;
    }
    if (!project) return;
    setTarget(tasks);
  }

  const repoPath = project ? repoPathText(project) : "";
  const dialog: ReactNode =
    target && project && repoPath !== "" ? (
      <BulkStartDialog
        tasks={target}
        prefix={prefix}
        repoPath={repoPath}
        launchTemplate={project.launch_template}
        refineLanguage={project.refine_language}
        workKinds={project.work_kinds ?? []}
        onClose={() => setTarget(null)}
        onDone={untick}
      />
    ) : null;

  return { request, dialog };
}
