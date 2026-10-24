import { createFileRoute } from "@tanstack/react-router";

// The list itself is rendered by the layout; this route only marks "no task
// open".
export const Route = createFileRoute("/p/$prefix/_tasks/")({
  component: () => null,
});
