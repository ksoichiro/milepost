import { createFileRoute, redirect, stripSearchParams } from "@tanstack/react-router";
import { useCallback } from "react";
import { TaskListPage } from "../features/tasks/TaskListPage";
import {
  taskListSearchDefaults,
  validateTaskListSearch,
  type TaskListSearch,
} from "../features/tasks/search";
import { withRememberedListState } from "../lib/lastVisited";

// The detail renders beside the list, so it reads the same list search params
// and fills them from the remembered state the same way (see the list route).
export const Route = createFileRoute("/p/$prefix/tasks/$id")({
  validateSearch: validateTaskListSearch,
  search: { middlewares: [stripSearchParams(taskListSearchDefaults)] },
  beforeLoad: ({ cause, params, search, location }) => {
    if (cause !== "enter") return;
    const filled = withRememberedListState(params.prefix, search, location.searchStr);
    if (filled !== null) {
      throw redirect({ to: "/p/$prefix/tasks/$id", params, search: filled, replace: true });
    }
  },
  component: TaskDetailRoute,
});

function TaskDetailRoute() {
  const { prefix, id } = Route.useParams();
  const search = Route.useSearch();
  const navigate = Route.useNavigate();
  const onSearchChange = useCallback(
    (patch: Partial<TaskListSearch>) =>
      void navigate({ search: (prev) => ({ ...prev, ...patch }), replace: true }),
    [navigate],
  );
  return (
    <TaskListPage
      prefix={prefix}
      search={search}
      onSearchChange={onSearchChange}
      openId={id}
      detail={
        // Stands in for the detail pane until it is built.
        <section aria-label={`Task ${id}`}>
          <h2>{id}</h2>
        </section>
      }
    />
  );
}
