import { createFileRoute } from "@tanstack/react-router";
import { BranchesScreen } from "../features/branches/BranchesScreen";

type BranchesSearch = {
  branch?: string;
  view?: "graph" | "merged";
  from?: string;
  to?: string;
  hide_reviewed?: 0;
  auto_merged?: number;
  sha?: string;
};

// `branch` marks one row, so the task detail can point at its own branch.
// `sha` picks one merge in the Merged view (and its day when no range is given).
// `view=graph` shows the commit graph instead of the list.
export const Route = createFileRoute("/p/$prefix/branches")({
  validateSearch: (search: Record<string, unknown>): BranchesSearch => ({
    ...(typeof search.branch === "string" && search.branch !== "" ? { branch: search.branch } : {}),
    ...(search.view === "graph" || search.view === "merged" ? { view: search.view } : {}),
    ...(typeof search.from === "string" ? { from: search.from } : {}),
    ...(typeof search.to === "string" ? { to: search.to } : {}),
    // Hiding is the default, so only an explicit 0 (switched off) is kept.
    ...(search.hide_reviewed === 0 || search.hide_reviewed === "0" ? { hide_reviewed: 0 } : {}),
    ...(typeof search.sha === "string" && search.sha !== "" ? { sha: search.sha } : {}),
    ...(search.auto_merged === 1 || search.auto_merged === "1" ? { auto_merged: 1 } : {}),
  }),
  component: BranchesPage,
});

function BranchesPage() {
  const { prefix } = Route.useParams();
  const { branch, view } = Route.useSearch();
  return <BranchesScreen prefix={prefix} highlight={branch} view={view ?? "list"} />;
}
