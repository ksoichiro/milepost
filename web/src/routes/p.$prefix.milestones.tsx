import { createFileRoute } from "@tanstack/react-router";

export const Route = createFileRoute("/p/$prefix/milestones")({
  component: MilestonesPage,
});

function MilestonesPage() {
  const { prefix } = Route.useParams();
  return (
    <section>
      <h1>Milestones</h1>
      <p>project {prefix}</p>
    </section>
  );
}
