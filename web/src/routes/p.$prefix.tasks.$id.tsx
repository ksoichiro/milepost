import { createFileRoute, stripSearchParams } from "@tanstack/react-router";
import { taskListSearchDefaults, validateTaskListSearch } from "../features/tasks/search";

// The detail renders beside the list, so it reads the same list search params.
export const Route = createFileRoute("/p/$prefix/tasks/$id")({
  validateSearch: validateTaskListSearch,
  search: { middlewares: [stripSearchParams(taskListSearchDefaults)] },
  component: TaskDetailPage,
});

function TaskDetailPage() {
  const { prefix, id } = Route.useParams();
  const { group, q, done } = Route.useSearch();
  return (
    <section>
      <h1>Task {id}</h1>
      <p>project {prefix}</p>
      <p>{`group=${group} q=${q} done=${String(done)}`}</p>
    </section>
  );
}
