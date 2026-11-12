import type { ReactNode } from "react";
import { useViewport } from "../../lib/useViewport";
import styles from "./chat.module.css";
import { ChatForm } from "./ChatForm";
import { ChatListPane } from "./ChatListPane";

// Two panes on wider screens: the chats, and the open chat or the new-chat
// form. A phone shows one at a time: the list, the form (?new) or the chat.
export function AskScreen({
  prefix,
  sessionId,
  composing,
  chat,
}: {
  // Absent for the help chats, which belong to no project.
  prefix?: string;
  sessionId: string | undefined;
  composing: boolean;
  chat: ReactNode;
}) {
  const phone = useViewport() === "phone";
  const showList = !phone || (sessionId === undefined && !composing);
  const showMain = !phone || sessionId !== undefined || composing;
  return (
    <div className={styles.screen}>
      {showList && <ChatListPane prefix={prefix} selected={sessionId} />}
      {showMain && (
        <div className={styles.main}>
          {sessionId !== undefined ? chat : <ChatForm prefix={prefix} />}
        </div>
      )}
    </div>
  );
}
