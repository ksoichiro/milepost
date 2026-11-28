import { Link, useNavigate } from "@tanstack/react-router";
import { ArrowLeft, Trash2, Check, RotateCcw, Link as LinkIcon } from "lucide-react";
import { useEffect, useRef, useState, type KeyboardEvent } from "react";
import { useDeleteChat, useRenameChat, useSetChatDone } from "../../api/mutations";
import type { AgentSession } from "../../api/types";
import { TitleMarquee } from "../../components/TitleMarquee";
import { useTitleOverflow } from "../../lib/marquee";
import { copyText } from "../../lib/clipboard";
import { useOnline } from "../../lib/online";
import { sessionLink } from "../../lib/sessionLink";
import toolbarStyles from "../agent/AgentToolbar.module.css";
import { stateLabel } from "../agent/stateLabel";
import styles from "./chat.module.css";
import { deleteChatConfirmed } from "./confirmDelete";
import { ToolbarAction } from "../../components/ToolbarAction";

// Enter saves, Escape cancels, leaving the field saves. Shared by the toolbar
// and the list row.
export function ChatTitleInput({
  initial,
  onSave,
  onDone,
}: {
  initial: string;
  onSave(title: string): void;
  onDone(): void;
}) {
  const [value, setValue] = useState(initial);
  const ref = useRef<HTMLInputElement>(null);
  // Enter unmounts the field; a blur from that must not save a second time.
  const finished = useRef(false);

  useEffect(() => {
    ref.current?.focus();
    ref.current?.select();
  }, []);

  function finish(save: boolean) {
    if (finished.current) return;
    finished.current = true;
    const title = value.trim();
    if (save && title !== "" && title !== initial) onSave(title);
    onDone();
  }

  function onKeyDown(event: KeyboardEvent<HTMLInputElement>) {
    if (event.nativeEvent.isComposing || event.keyCode === 229) return;
    if (event.key === "Enter") {
      event.preventDefault();
      finish(true);
    } else if (event.key === "Escape") {
      event.preventDefault();
      event.stopPropagation();
      finish(false);
    }
  }

  return (
    <input
      ref={ref}
      className={styles.titleInput}
      aria-label="Chat title"
      value={value}
      onChange={(changeEvent) => setValue(changeEvent.target.value)}
      onKeyDown={onKeyDown}
      onBlur={() => finish(true)}
    />
  );
}

// A long title scrolls in a marquee. This mounts only while the title is not
// being renamed, so the measurement follows the button that is on screen.
function ChatTitleButton({
  title,
  disabled,
  onRename,
}: {
  title: string;
  disabled: boolean;
  onRename(): void;
}) {
  const button = useRef<HTMLButtonElement>(null);
  const shift = useTitleOverflow(button, title);
  const marquee = shift > 0;

  return (
    <span className={styles.titleWrap}>
      <button
        ref={button}
        type="button"
        className={marquee ? `${styles.title} ${styles.titleUnderMarquee}` : styles.title}
        title={disabled ? undefined : "Rename"}
        disabled={disabled}
        onClick={onRename}
      >
        {title}
      </button>
      {marquee && <TitleMarquee text={title} shift={shift} className={styles.marquee} />}
    </span>
  );
}

type Props = {
  // Absent for a help chat, which belongs to no project.
  prefix?: string;
  // The chat as fresh as the stream has it, for the state.
  session: AgentSession;
  // From the session query, which a rename refreshes; the stream's copy keeps
  // the title it connected with.
  title: string;
  // From the session query too: the stream's copy does not follow Mark done.
  done: boolean;
  question: boolean;
  // Phones show the chat full screen, so the toolbar leads back to the list.
  back: boolean;
  // Where Delete leads when not the chat list (the task's Ask tab stays put).
  onDeleted?: () => void;
};

// A chat has no worktree, preview or pull requests, so none of the task
// session's actions: only its title, its state and Delete.
export function ChatToolbar({ prefix, session, title, done, question, back, onDeleted }: Props) {
  const online = useOnline();
  const [editing, setEditing] = useState(false);
  const rename = useRenameChat();
  const remove = useDeleteChat();
  const setDone = useSetChatDone();
  const navigate = useNavigate();

  function onDelete() {
    if (!deleteChatConfirmed(title)) return;
    remove.mutate(
      { prefix, sessionId: session.id },
      {
        onSuccess: () => {
          if (onDeleted) onDeleted();
          else if (prefix === undefined) void navigate({ to: "/help" });
          else void navigate({ to: "/p/$prefix/ask", params: { prefix } });
        },
      },
    );
  }

  return (
    <div className={toolbarStyles.toolbar} role="toolbar" aria-label="Chat">
      {back &&
        (prefix === undefined ? (
          <Link to="/help" className={styles.back} aria-label="Back to chats">
            <ArrowLeft size={16} aria-hidden />
          </Link>
        ) : (
          <Link
            to="/p/$prefix/ask"
            params={{ prefix }}
            className={styles.back}
            aria-label="Back to chats"
          >
            <ArrowLeft size={16} aria-hidden />
          </Link>
        ))}
      {editing ? (
        <ChatTitleInput
          initial={title}
          onSave={(next) => rename.mutate({ prefix, sessionId: session.id, title: next })}
          onDone={() => setEditing(false)}
        />
      ) : (
        <ChatTitleButton title={title} disabled={!online} onRename={() => setEditing(true)} />
      )}
      <span className={toolbarStyles.state}>
        {done && session.state === "stopped"
          ? "Done"
          : stateLabel(session.state, question, session.attention)}
      </span>
      <span className={toolbarStyles.spacer} />
      <ToolbarAction label="Copy link">
        <button
          type="button"
          aria-label="Copy link"
          className={toolbarStyles.button}
          onClick={() =>
            void copyText(sessionLink(window.location, session.id, { prefix, tab: "ask" }))
          }
        >
          <LinkIcon size={14} aria-hidden />
        </button>
      </ToolbarAction>
      <ToolbarAction label={done ? "Reopen" : "Mark done"}>
        <button
          type="button"
          aria-label={done ? "Reopen" : "Mark done"}
          className={toolbarStyles.button}
          disabled={!online || setDone.isPending}
          onClick={() => setDone.mutate({ prefix, sessionId: session.id, done: !done })}
        >
          {done ? <RotateCcw size={14} aria-hidden /> : <Check size={14} aria-hidden />}
        </button>
      </ToolbarAction>
      <ToolbarAction label="Delete">
        <button
          type="button"
          aria-label="Delete"
          className={toolbarStyles.button}
          disabled={!online || remove.isPending}
          onClick={onDelete}
        >
          <Trash2 size={14} aria-hidden />
        </button>
      </ToolbarAction>
    </div>
  );
}
