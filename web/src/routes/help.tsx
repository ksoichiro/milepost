import { createFileRoute, Outlet, useParams } from "@tanstack/react-router";
import { AskScreen } from "../features/chat/AskScreen";

type HelpSearch = { new?: boolean };

// Questions about milepost itself. Like the project's Ask, a layout so the list
// stays mounted while chats open and close beside it, but it belongs to no
// project: it is reached from Preferences and the command palette.
export const Route = createFileRoute("/help")({
  validateSearch: (search: Record<string, unknown>): HelpSearch =>
    search.new === true ? { new: true } : {},
  component: HelpRoute,
});

function HelpRoute() {
  const { sessionId } = useParams({ strict: false });
  const search = Route.useSearch();
  return (
    <AskScreen
      prefix={undefined}
      sessionId={sessionId}
      composing={search.new === true}
      chat={<Outlet />}
    />
  );
}
