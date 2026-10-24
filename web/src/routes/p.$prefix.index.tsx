import { createFileRoute, redirect, stripSearchParams } from "@tanstack/react-router";
import { useCallback } from "react";
import { TaskListPage } from "../features/tasks/TaskListPage";
import {
  taskListSearchDefaults,
  validateTaskListSearch,
  type TaskListSearch,
} from "../features/tasks/search";
import { withRememberedListState } from "../lib/lastVisited";

export const Route = createFileRoute("/p/$prefix/")({
  validateSearch: validateTaskListSearch,
  // Defaults stay out of the URL so plain links and shared URLs stay short.
  search: { middlewares: [stripSearchParams(taskListSearchDefaults)] },
  // The remembered group and done apply when the list is entered without
  // them (the rail link, a bookmark). Only on entry: once on the list, an
  // omitted value is the default the user just picked, which the page has
  // already remembered.
  beforeLoad: ({ cause, params, search, location }) => {
    if (cause !== "enter") return;
    const filled = withRememberedListState(params.prefix, search, location.searchStr);
    if (filled !== null) {
      throw redirect({ to: "/p/$prefix", params, search: filled, replace: true });
    }
  },
  component: TaskListRoute,
});

function TaskListRoute() {
  const { prefix } = Route.useParams();
  const search = Route.useSearch();
  const navigate = Route.useNavigate();
  // Stable so the filter's debounce is not restarted by every render.
  const onSearchChange = useCallback(
    (patch: Partial<TaskListSearch>) =>
      void navigate({ search: (prev) => ({ ...prev, ...patch }), replace: true }),
    [navigate],
  );
  return <TaskListPage prefix={prefix} search={search} onSearchChange={onSearchChange} />;
}
