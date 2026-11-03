import { createFileRoute } from "@tanstack/react-router";
import { LabelsScreen } from "../features/labels/LabelsScreen";

export const Route = createFileRoute("/p/$prefix/labels")({
  component: LabelsPage,
});

function LabelsPage() {
  const { prefix } = Route.useParams();
  return <LabelsScreen prefix={prefix} />;
}
