import { createFileRoute, Outlet, useParams } from "@tanstack/react-router";
import { AskScreen } from "../features/chat/AskScreen";

type AskSearch = { new?: boolean; suggest?: boolean };

// A layout, so the chat list stays mounted while chats open and close beside
// it. `new` asks a phone for the form instead of the list; wider screens show
// the form whenever no chat is open.
export const Route = createFileRoute("/p/$prefix/ask")({
  validateSearch: (search: Record<string, unknown>): AskSearch =>
    search.new === true ? { new: true, ...(search.suggest === true && { suggest: true }) } : {},
  component: AskRoute,
});

function AskRoute() {
  const { prefix } = Route.useParams();
  // The layout's own params stop at the prefix; the child's is only visible
  // through a non-strict read.
  const { sessionId } = useParams({ strict: false });
  const search = Route.useSearch();
  return (
    <AskScreen
      prefix={prefix}
      sessionId={sessionId}
      composing={search.new === true}
      suggest={search.suggest === true}
      chat={<Outlet />}
    />
  );
}
