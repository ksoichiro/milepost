import {
  createFileRoute,
  Outlet,
  redirect,
  stripSearchParams,
  useParams,
} from "@tanstack/react-router";
import { useCallback } from "react";
import { TaskListPage } from "../features/tasks/TaskListPage";
import {
  taskListSearchDefaults,
  validateTaskListSearch,
  type TaskListSearch,
} from "../features/tasks/search";
import { withRememberedListState } from "../lib/lastVisited";

// The project the list last loaded, to tell a project switch from a change
// of search on the same list.
let listPrefix: string | undefined;

// A pathless layout, so the list is mounted once and stays mounted while the
// detail opens and closes beside it. That keeps selection, open popovers and
// inline edits alive across navigation. The children inherit its search.
export const Route = createFileRoute("/p/$prefix/_tasks")({
  validateSearch: validateTaskListSearch,
  // Defaults stay out of the URL so plain links and shared URLs stay short.
  search: { middlewares: [stripSearchParams(taskListSearchDefaults)] },
  // The remembered group and done apply when the list is entered without
  // them (the rail link, a bookmark). Only on entry: once on the list, an
  // omitted value is the default the user just picked, which the page has
  // already remembered. Switching projects keeps this route matched, so the
  // router reports "stay": a prefix other than the last one counts as entry.
  beforeLoad: ({ cause, params, search, location }) => {
    if (cause === "preload") return;
    const entered = cause === "enter" || params.prefix !== listPrefix;
    listPrefix = params.prefix;
    if (!entered) return;
    const filled = withRememberedListState(params.prefix, search, location.searchStr);
    if (filled !== null) {
      throw redirect({ to: location.pathname, search: filled, replace: true });
    }
  },
  component: TaskListRoute,
});

function TaskListRoute() {
  const { prefix } = Route.useParams();
  // The layout's own params stop at the prefix; the child's id is only
  // visible through a non-strict read.
  const { id } = useParams({ strict: false });
  const search = Route.useSearch();
  const navigate = Route.useNavigate();
  // Stable so the filter's debounce is not restarted by every render.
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
      {...(id !== undefined && { openId: id, detail: <Outlet /> })}
    />
  );
}
