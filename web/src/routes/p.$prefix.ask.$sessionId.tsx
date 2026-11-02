import { createFileRoute } from "@tanstack/react-router";
import { ChatPage } from "../features/chat/ChatPage";

export const Route = createFileRoute("/p/$prefix/ask/$sessionId")({
  component: ChatRoute,
});

function ChatRoute() {
  const { prefix, sessionId } = Route.useParams();
  // Keyed so another chat starts its stream and its toolbar afresh.
  return <ChatPage key={sessionId} prefix={prefix} sessionId={sessionId} />;
}
