import { createFileRoute } from "@tanstack/react-router";
import { ChatPage } from "../features/chat/ChatPage";

export const Route = createFileRoute("/help/$sessionId")({
  component: HelpChatRoute,
});

function HelpChatRoute() {
  const { sessionId } = Route.useParams();
  // Keyed so another chat starts its stream and its toolbar afresh.
  return <ChatPage key={sessionId} sessionId={sessionId} />;
}
