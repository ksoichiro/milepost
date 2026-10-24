import { createFileRoute } from "@tanstack/react-router";
import { TaskDetail } from "../features/task-detail/TaskDetail";

export const Route = createFileRoute("/p/$prefix/_tasks/tasks/$id")({
  component: TaskDetailRoute,
});

function TaskDetailRoute() {
  const { prefix, id } = Route.useParams();
  // Keyed so moving to another task starts its editors from that task.
  return <TaskDetail key={id.toUpperCase()} id={id} prefix={prefix} />;
}
