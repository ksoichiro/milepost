import { createFileRoute } from "@tanstack/react-router";

export const Route = createFileRoute("/p/$prefix/_tasks/tasks/$id")({
  component: TaskDetailRoute,
});

function TaskDetailRoute() {
  const { id } = Route.useParams();
  return (
    // Stands in for the detail pane until it is built.
    <section aria-label={`Task ${id}`}>
      <h2>{id}</h2>
    </section>
  );
}
