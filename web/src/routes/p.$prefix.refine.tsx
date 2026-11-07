import { createFileRoute } from "@tanstack/react-router";
import { RefineAnalysisScreen } from "../features/refine-analysis/RefineAnalysisScreen";

export const Route = createFileRoute("/p/$prefix/refine")({
  component: RefinePage,
});

function RefinePage() {
  const { prefix } = Route.useParams();
  return <RefineAnalysisScreen prefix={prefix} />;
}
