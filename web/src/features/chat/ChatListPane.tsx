import * as DropdownMenu from "@radix-ui/react-dropdown-menu";
import { Link, useNavigate } from "@tanstack/react-router";
import { MessageSquarePlus, MoreHorizontal, Plus } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { useDeleteChat, useRenameChat, useSetChatDone } from "../../api/mutations";
import { useChatList, useChatSearch } from "../../api/queries";
import type { AgentChat } from "../../api/types";
import { Skeleton } from "../../components/Skeleton";
import { useOnline } from "../../lib/online";
import { relativeTime } from "../../lib/relativeTime";
import { useViewport } from "../../lib/useViewport";
import { AgentBadge } from "../agent/AgentBadge";
import styles from "./chat.module.css";
import { byRecentActivity } from "./byRecentActivity";
import { ChatTitleInput } from "./ChatToolbar";
import { deleteChatConfirmed } from "./confirmDelete";

function RowMenu({
  chat,
  disabled,
  onRename,
  onToggleDone,
  onDelete,
}: {
  chat: AgentChat;
  disabled: boolean;
  onRename(): void;
  onToggleDone(): void;
  onDelete(): void;
}) {
  // Closing the menu hands focus back to its button, which would blur (and so
  // save) the title field Rename just opened.
  const renaming = useRef(false);
  return (
    <DropdownMenu.Root>
      <DropdownMenu.Trigger
        className={styles.rowMenu}
        aria-label={`Actions for ${chat.title}`}
        disabled={disabled}
      >
        <MoreHorizontal size={14} aria-hidden />
      </DropdownMenu.Trigger>
      <DropdownMenu.Portal>
        <DropdownMenu.Content
          className={styles.menu}
          align="end"
          sideOffset={4}
          onCloseAutoFocus={(event) => {
            if (!renaming.current) return;
            renaming.current = false;
            event.preventDefault();
          }}
        >
          <DropdownMenu.Item
            className={styles.menuItem}
            onSelect={() => {
              renaming.current = true;
              onRename();
            }}
          >
            Rename
          </DropdownMenu.Item>
          <DropdownMenu.Item className={styles.menuItem} onSelect={onToggleDone}>
            {chat.done ? "Reopen" : "Mark done"}
          </DropdownMenu.Item>
          <DropdownMenu.Item className={styles.menuItem} onSelect={onDelete}>
            Delete
          </DropdownMenu.Item>
        </DropdownMenu.Content>
      </DropdownMenu.Portal>
    </DropdownMenu.Root>
  );
}

function RowLink({
  prefix,
  chat,
  selected,
}: {
  prefix: string | undefined;
  chat: AgentChat;
  selected: boolean;
}) {
  const content = (
    <>
      <span className={styles.rowTitle}>{chat.title}</span>
      <span className={styles.rowMeta}>
        <AgentBadge state={chat.badge} variant="icon" />
        <time dateTime={chat.updated_at} title={chat.updated_at}>
          {relativeTime(chat.updated_at)}
        </time>
      </span>
    </>
  );
  const current = selected ? ("page" as const) : undefined;
  if (prefix === undefined) {
    return (
      <Link
        to="/help/$sessionId"
        params={{ sessionId: chat.id }}
        className={styles.rowLink}
        aria-current={current}
      >
        {content}
      </Link>
    );
  }
  return (
    <Link
      to="/p/$prefix/ask/$sessionId"
      params={{ prefix, sessionId: chat.id }}
      className={styles.rowLink}
      aria-current={current}
    >
      {content}
    </Link>
  );
}

// The project's chats, the most recently active first (the order the server
// sends; sorted here too so a refetch never reshuffles what is on screen).
// No prefix lists the help chats, which belong to no project.
export function ChatListPane({ prefix, selected }: { prefix?: string; selected?: string }) {
  const chats = useChatList(prefix);
  const online = useOnline();
  const phone = useViewport() === "phone";
  const navigate = useNavigate();
  const rename = useRenameChat();
  const remove = useDeleteChat();
  const setDone = useSetChatDone();
  const [renamingId, setRenamingId] = useState<string | null>(null);
  const [term, setTerm] = useState("");
  // The conversation text is searched on the server, so the request waits for
  // a pause in typing. Title and task ID match at once, offline too.
  const [sent, setSent] = useState("");
  const q = term.trim();
  useEffect(() => {
    const timer = setTimeout(() => setSent(q), 250);
    return () => clearTimeout(timer);
  }, [q]);
  const bodyMatches = useChatSearch(prefix, online && sent === q ? sent : "");
  const all = byRecentActivity(chats.data ?? []);
  const needle = q.toLowerCase();
  const inBody = new Set(bodyMatches.data?.map((chat) => chat.id));
  const sorted =
    needle === ""
      ? all
      : all.filter(
          (chat) =>
            chat.title.toLowerCase().includes(needle) ||
            (chat.task ?? "").toLowerCase().includes(needle) ||
            inBody.has(chat.id),
        );

  function onDelete(chat: AgentChat) {
    if (!deleteChatConfirmed(chat.title)) return;
    remove.mutate(
      { prefix, sessionId: chat.id },
      {
        onSuccess: () => {
          if (chat.id !== selected) return;
          if (prefix === undefined) void navigate({ to: "/help" });
          else void navigate({ to: "/p/$prefix/ask", params: { prefix } });
        },
      },
    );
  }

  function newChat() {
    void (prefix === undefined
      ? navigate({ to: "/help", search: { new: true } })
      : navigate({ to: "/p/$prefix/ask", params: { prefix }, search: { new: true } }));
  }

  return (
    <div className={styles.listPane}>
      <div className={styles.header}>
        <h1 className={styles.heading}>{prefix === undefined ? "Ask about milepost" : "Ask"}</h1>
        {!phone && (
          <button type="button" className={styles.add} onClick={newChat}>
            <Plus size={14} aria-hidden="true" />
            New chat
          </button>
        )}
      </div>
      {chats.data !== undefined && chats.data.length > 0 && (
        <input
          type="search"
          className={styles.search}
          aria-label="Search chats"
          placeholder="Search chats"
          value={term}
          onChange={(event) => setTerm(event.target.value)}
        />
      )}
      {chats.data === undefined ? (
        chats.isPending ? (
          <Skeleton rows={3} />
        ) : (
          <p role="alert" className={styles.hint}>
            Could not load chats.
          </p>
        )
      ) : sorted.length === 0 ? (
        <p className={styles.hint}>{all.length === 0 ? "No chats yet." : "No chats match."}</p>
      ) : (
        <ul className={styles.list} aria-label="Chats">
          {sorted.map((chat) => (
            <li key={chat.id} className={styles.row}>
              {renamingId === chat.id ? (
                <ChatTitleInput
                  initial={chat.title}
                  onSave={(title) => rename.mutate({ prefix, sessionId: chat.id, title })}
                  onDone={() => setRenamingId(null)}
                />
              ) : (
                <RowLink prefix={prefix} chat={chat} selected={chat.id === selected} />
              )}
              {prefix !== undefined && chat.task !== undefined && chat.task !== "" && (
                <Link
                  to="/p/$prefix/tasks/$id"
                  params={{ prefix, id: chat.task }}
                  search={{ tab: "ask", session: chat.id }}
                  className={styles.rowTask}
                  title={`Open ${chat.task}'s Ask tab`}
                >
                  {chat.task}
                </Link>
              )}
              <RowMenu
                chat={chat}
                disabled={!online}
                onRename={() => setRenamingId(chat.id)}
                onToggleDone={() =>
                  setDone.mutate({ prefix, sessionId: chat.id, done: !chat.done })
                }
                onDelete={() => onDelete(chat)}
              />
            </li>
          ))}
        </ul>
      )}
      {phone && (
        <button
          type="button"
          className={styles.fab}
          // Toast.module.css moves toasts above it.
          data-fab=""
          aria-label="New chat"
          onClick={newChat}
        >
          <MessageSquarePlus size={22} aria-hidden />
        </button>
      )}
    </div>
  );
}
