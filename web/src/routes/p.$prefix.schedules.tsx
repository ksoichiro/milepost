import { createFileRoute } from "@tanstack/react-router";
import { SchedulesScreen } from "../features/schedules/SchedulesScreen";

export const Route = createFileRoute("/p/$prefix/schedules")({
  component: SchedulesPage,
});

function SchedulesPage() {
  const { prefix } = Route.useParams();
  return <SchedulesScreen prefix={prefix} />;
}
