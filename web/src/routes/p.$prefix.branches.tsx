import { createFileRoute } from "@tanstack/react-router";
import { BranchesScreen } from "../features/branches/BranchesScreen";

type BranchesSearch = { branch?: string };

// `branch` marks one row, so the task detail can point at its own branch.
export const Route = createFileRoute("/p/$prefix/branches")({
  validateSearch: (search: Record<string, unknown>): BranchesSearch =>
    typeof search.branch === "string" && search.branch !== "" ? { branch: search.branch } : {},
  component: BranchesPage,
});

function BranchesPage() {
  const { prefix } = Route.useParams();
  const { branch } = Route.useSearch();
  return <BranchesScreen prefix={prefix} highlight={branch} />;
}
