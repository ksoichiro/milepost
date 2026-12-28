import { useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { useCallback, useState } from "react";
import { queryKeys, useAgentSession, useProjects, useTaskChats } from "../../api/queries";
import type { AgentChat, TaskDetail } from "../../api/types";
import { Skeleton } from "../../components/Skeleton";
import { Conversation } from "../agent/Conversation";
import toolbarStyles from "../agent/AgentToolbar.module.css";
import { ChatForm } from "../chat/ChatForm";
import { ChatToolbar } from "../chat/ChatToolbar";
import styles from "./AskTab.module.css";
import { formatDateTime } from "../../lib/dateTime";
import { Select } from "../../components/Select";
import { ButtonIcon } from "../../components/ButtonIcon";
import { MessageSquarePlus } from "lucide-react";
import { repoPathText } from "../../lib/repoPath";

function startedAt(chat: AgentChat): string {
  return formatDateTime(new Date(chat.created_at));
}

function ChatView({
  prefix,
  sessionId,
  chats,
  onSelect,
  onNew,
  onDeleted,
}: {
  prefix: string;
  sessionId: string;
  chats: AgentChat[];
  onSelect(id: string): void;
  onNew(): void;
  onDeleted(): void;
}) {
  const session = useAgentSession(sessionId);
  const qc = useQueryClient();
  const refreshList = useCallback(() => {
    void qc.invalidateQueries({ queryKey: queryKeys.agentAttention });
    void qc.invalidateQueries({ queryKey: queryKeys.projectChats(prefix) });
  }, [qc, prefix]);
  const data = session.data;
  if (data === undefined) {
    return session.isPending ? (
      <Skeleton rows={4} />
    ) : (
      <p role="alert" className={styles.message}>
        This chat could not be loaded.
      </p>
    );
  }
  const newestFirst = [...chats].sort((a, b) => b.created_at.localeCompare(a.created_at));
  return (
    <>
      <div className={styles.bar}>
        {newestFirst.length > 1 && (
          <Select
            compact
            className={toolbarStyles.select}
            aria-label="Chat"
            value={sessionId}
            onChange={onSelect}
            options={newestFirst.map((chat) => ({
              value: chat.id,
              label: `${startedAt(chat)} ${chat.title}`,
            }))}
          />
        )}
        <button type="button" className={toolbarStyles.button} onClick={onNew}>
          <ButtonIcon icon={MessageSquarePlus} />
          New chat
        </button>
      </div>
      <Conversation
        key={sessionId}
        initial={data}
        toolbar={(live, question) => (
          <ChatToolbar
            prefix={prefix}
            session={live}
            title={data.title}
            done={data.done}
            question={question}
            back={false}
            onDeleted={onDeleted}
          />
        )}
        onStateChange={refreshList}
      />
    </>
  );
}

// `requested` is a chat ID from the URL's shared `session` parameter; it is
// honored only when it is one of this task's chats, since the Agent tab uses
// the same parameter for task sessions.
export function AskTab({
  prefix,
  task,
  requested,
  prompt,
}: {
  prefix: string;
  task: TaskDetail;
  requested?: string;
  prompt?: string;
}) {
  const chatsQuery = useTaskChats(prefix, task.display_id);
  const project = useProjects().data?.find((candidate) => candidate.prefix === prefix);
  // Until the projects arrive the banner keeps the usual text.
  const noRepository = project !== undefined && repoPathText(project) === "";
  const chats = chatsQuery.data ?? [];
  const [picked, setPicked] = useState<string | undefined>(undefined);
  // A given prompt (the Ask buttons) means the owner wants to write a new
  // question, even when the task already has chats.
  const [creating, setCreating] = useState(prompt !== undefined);
  const [seenRequest, setSeenRequest] = useState(requested);
  if (seenRequest !== requested) {
    setSeenRequest(requested);
    // Our own navigation (choose) sets picked to the new URL value; keep it,
    // since the chat list may not contain a just-started chat yet.
    if (picked !== requested) setPicked(undefined);
    setCreating(false);
  }
  const navigate = useNavigate();
  // The URL keeps the choice so a reload or a shared link opens the same chat.
  function choose(id: string) {
    setPicked(id);
    void navigate({
      to: ".",
      search: (prev: Record<string, unknown>) => ({ ...prev, session: id }),
      replace: true,
      resetScroll: false,
    });
  }
  const newest = [...chats].sort((a, b) => b.created_at.localeCompare(a.created_at))[0];
  const asked = chats.find((chat) => chat.id === requested)?.id;
  const shownId = picked ?? asked ?? newest?.id;

  const taskRef = { id: task.display_id, title: task.title };
  const form = (
    <ChatForm
      key="form"
      prefix={prefix}
      task={taskRef}
      initialPrompt={prompt ?? `About ${task.display_id} (${task.title}): `}
      onStarted={(id) => {
        choose(id);
        setCreating(false);
      }}
    />
  );

  let body;
  if (creating) {
    body = (
      <>
        {chats.length > 0 && (
          <div className={styles.bar}>
            <button
              type="button"
              className={toolbarStyles.button}
              onClick={() => setCreating(false)}
            >
              Back to chat
            </button>
          </div>
        )}
        {form}
      </>
    );
  } else if (shownId !== undefined) {
    body = (
      <ChatView
        prefix={prefix}
        sessionId={shownId}
        chats={chats}
        onSelect={choose}
        onNew={() => setCreating(true)}
        onDeleted={() => {
          setPicked(undefined);
          setCreating(true);
        }}
      />
    );
  } else if (chatsQuery.isPending) body = <Skeleton rows={3} />;
  else body = form;

  return (
    <section className={styles.tab} aria-label="Ask" data-task-id={task.display_id}>
      <p className={styles.banner}>
        {noRepository
          ? "Ask: the agent reads this task and does not start work."
          : "Ask: the agent reads this task and the repository and does not start work."}
      </p>
      {body}
    </section>
  );
}
