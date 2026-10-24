import { createFileRoute } from "@tanstack/react-router";
import { MilestonesScreen } from "../features/milestones/MilestonesScreen";

export const Route = createFileRoute("/p/$prefix/milestones")({
  component: MilestonesPage,
});

function MilestonesPage() {
  const { prefix } = Route.useParams();
  return <MilestonesScreen prefix={prefix} />;
}
