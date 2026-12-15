import { useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { useCallback } from "react";
import { queryKeys, useAgentSession } from "../../api/queries";
import { Skeleton } from "../../components/Skeleton";
import { useViewport } from "../../lib/useViewport";
import { Conversation } from "../agent/Conversation";
import styles from "./chat.module.css";
import { ChatToolbar } from "./ChatToolbar";

// One chat: the Agent tab's conversation under the chat's own toolbar.
// No prefix means a help chat.
export function ChatPage({ prefix, sessionId }: { prefix?: string; sessionId: string }) {
  const phone = useViewport() === "phone";
  const session = useAgentSession(sessionId);
  const qc = useQueryClient();
  // The list's badge polls only while a chat works; a turn that ends or an
  // approval that comes up refreshes it at once.
  const refreshList = useCallback(() => {
    void qc.invalidateQueries({ queryKey: queryKeys.agentAttention });
    void qc.invalidateQueries({
      queryKey: prefix === undefined ? queryKeys.helpChats : queryKeys.projectChats(prefix),
    });
  }, [qc, prefix]);

  const data = session.data;
  if (data === undefined) {
    return (
      <section className={styles.chat} aria-label="Chat">
        {session.isPending ? (
          <Skeleton rows={4} />
        ) : (
          <p role="alert" className={styles.hint}>
            This chat could not be loaded.{" "}
            {prefix === undefined ? (
              <Link to="/help">Back to chats</Link>
            ) : (
              <Link to="/p/$prefix/ask" params={{ prefix }}>
                Back to chats
              </Link>
            )}
          </p>
        )}
      </section>
    );
  }

  return (
    <section className={styles.chat} aria-label="Chat">
      <Conversation
        initial={data}
        toolbar={(live, question) => (
          <ChatToolbar
            prefix={prefix}
            session={live}
            title={data.title}
            done={data.done}
            question={question}
            back={phone}
          />
        )}
        onStateChange={refreshList}
      />
    </section>
  );
}
