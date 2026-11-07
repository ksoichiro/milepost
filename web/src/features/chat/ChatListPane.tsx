import * as DropdownMenu from "@radix-ui/react-dropdown-menu";
import { Link, useNavigate } from "@tanstack/react-router";
import { MoreHorizontal, Plus } from "lucide-react";
import { useRef, useState } from "react";
import { useDeleteChat, useRenameChat, useSetChatDone } from "../../api/mutations";
import { useProjectChats } from "../../api/queries";
import type { AgentChat } from "../../api/types";
import { Skeleton } from "../../components/Skeleton";
import { useOnline } from "../../lib/online";
import { relativeTime } from "../../lib/relativeTime";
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

// The project's chats, the most recently active first (the order the server
// sends; sorted here too so a refetch never reshuffles what is on screen).
export function ChatListPane({ prefix, selected }: { prefix: string; selected?: string }) {
  const chats = useProjectChats(prefix);
  const online = useOnline();
  const navigate = useNavigate();
  const rename = useRenameChat();
  const remove = useDeleteChat();
  const setDone = useSetChatDone();
  const [renamingId, setRenamingId] = useState<string | null>(null);
  const sorted = byRecentActivity(chats.data ?? []);

  function onDelete(chat: AgentChat) {
    if (!deleteChatConfirmed(chat.title)) return;
    remove.mutate(
      { prefix, sessionId: chat.id },
      {
        onSuccess: () => {
          if (chat.id === selected) void navigate({ to: "/p/$prefix/ask", params: { prefix } });
        },
      },
    );
  }

  return (
    <div className={styles.listPane}>
      <div className={styles.header}>
        <h1 className={styles.heading}>Ask</h1>
        <button
          type="button"
          className={styles.add}
          onClick={() =>
            void navigate({ to: "/p/$prefix/ask", params: { prefix }, search: { new: true } })
          }
        >
          <Plus size={14} aria-hidden="true" />
          New chat
        </button>
      </div>
      {chats.data === undefined ? (
        chats.isPending ? (
          <Skeleton rows={3} />
        ) : (
          <p role="alert" className={styles.hint}>
            Could not load chats.
          </p>
        )
      ) : sorted.length === 0 ? (
        <p className={styles.hint}>No chats yet.</p>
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
                <Link
                  to="/p/$prefix/ask/$sessionId"
                  params={{ prefix, sessionId: chat.id }}
                  className={styles.rowLink}
                  aria-current={chat.id === selected ? "page" : undefined}
                >
                  <span className={styles.rowTitle}>{chat.title}</span>
                  <span className={styles.rowMeta}>
                    <AgentBadge state={chat.badge} />
                    <time dateTime={chat.updated_at} title={chat.updated_at}>
                      {relativeTime(chat.updated_at)}
                    </time>
                  </span>
                </Link>
              )}
              {chat.task !== undefined && chat.task !== "" && (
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
    </div>
  );
}
