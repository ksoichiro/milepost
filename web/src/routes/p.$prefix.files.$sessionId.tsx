import { createFileRoute } from "@tanstack/react-router";
import { FilesScreen } from "../features/files/FilesScreen";

// `file` names a path of the session's worktree, changed or not. `task` is the
// display ID of the session's task, for the way back.
type FilesSearch = { file?: string; task?: string };

export const Route = createFileRoute("/p/$prefix/files/$sessionId")({
  validateSearch: (search: Record<string, unknown>): FilesSearch => ({
    ...(typeof search.file === "string" && search.file !== "" ? { file: search.file } : {}),
    ...(typeof search.task === "string" && search.task !== "" ? { task: search.task } : {}),
  }),
  component: FilesRoute,
});

function FilesRoute() {
  const { prefix, sessionId } = Route.useParams();
  const { file, task } = Route.useSearch();
  return (
    <FilesScreen key={sessionId} prefix={prefix} sessionId={sessionId} taskId={task} file={file} />
  );
}
