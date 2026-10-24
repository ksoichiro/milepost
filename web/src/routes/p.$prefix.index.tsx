import { createFileRoute, stripSearchParams } from "@tanstack/react-router";
import { taskListSearchDefaults, validateTaskListSearch } from "../features/tasks/search";

export const Route = createFileRoute("/p/$prefix/")({
  validateSearch: validateTaskListSearch,
  // Defaults stay out of the URL so plain links and shared URLs stay short.
  search: { middlewares: [stripSearchParams(taskListSearchDefaults)] },
  component: TaskListPage,
});

function TaskListPage() {
  const { prefix } = Route.useParams();
  const { group, q, done } = Route.useSearch();
  return (
    <section>
      <h1>Tasks</h1>
      <p>project {prefix}</p>
      <p>{`group=${group} q=${q} done=${String(done)}`}</p>
    </section>
  );
}
