import * as Dialog from "@radix-ui/react-dialog";
import { MessageSquare, Play, Send, X } from "lucide-react";
import { useState } from "react";
import { useSendAgentMessage } from "../../api/mutations";
import { useAgentStatus } from "../../api/queries";
import { ButtonIcon } from "../../components/ButtonIcon";
import { DialogContent } from "../../components/DialogContent";
import { toast } from "../../components/Toast";
import { isOnline, useOnline } from "../../lib/online";
import { lineId } from "../agent/diffLines";
import {
  commentsMessage,
  removeComment,
  removeSent,
  sortComments,
  useLineComments,
  writtenText,
  type LineComment,
} from "./lineComments";
import styles from "./Comments.module.css";

// Sends the comments as one message. They stay until the server took it, so a
// failed send can be tried again.
function useSendComments(sessionId: string) {
  const send = useSendAgentMessage(sessionId);
  async function submit(comments: LineComment[]): Promise<boolean> {
    if (comments.length === 0 || send.isPending || !isOnline()) return false;
    try {
      await send.mutateAsync({ text: commentsMessage(comments), imageIds: [] });
    } catch {
      // Shown next to the button.
      return false;
    }
    removeSent(sessionId, comments);
    toast.info(
      comments.length === 1
        ? "Sent 1 comment to the agent."
        : `Sent ${comments.length} comments to the agent.`,
    );
    return true;
  }
  return { submit, pending: send.isPending, error: send.error };
}

function CommentList({
  sessionId,
  comments,
  sending,
  finished,
  onShow,
  onSent,
}: {
  sessionId: string;
  comments: LineComment[];
  sending: ReturnType<typeof useSendComments>;
  finished: boolean;
  // Undefined for a comment whose file is not on the screen.
  onShow: (comment: LineComment) => (() => void) | undefined;
  onSent?: () => void;
}) {
  const online = useOnline();
  const status = useAgentStatus().data;
  const { submit, pending, error } = sending;
  return (
    <>
      <ul className={styles.list} aria-label="Comments not sent yet">
        {comments.map((comment) => {
          const name = `${comment.path}, ${comment.side === "old" ? "old line" : "line"} ${comment.line}`;
          const show = onShow(comment);
          return (
            <li key={`${comment.path}:${lineId(comment)}`} className={styles.item}>
              <div className={styles.itemHead}>
                {show === undefined ? (
                  <span className={styles.place}>{name}</span>
                ) : (
                  <button type="button" className={styles.place} onClick={show}>
                    {name}
                  </button>
                )}
                <button
                  type="button"
                  className={styles.button}
                  aria-label={`Delete the comment on ${name}`}
                  disabled={pending}
                  onClick={() => removeComment(sessionId, comment)}
                >
                  Delete
                </button>
              </div>
              <code className={styles.quote}>{comment.text}</code>
              <p className={styles.text}>{writtenText(comment)}</p>
            </li>
          );
        })}
      </ul>
      {pending && (
        <p className={styles.waiting} role="status">
          Waiting for the agent…
        </p>
      )}
      {error !== null && (
        <p className={styles.error} role="alert">
          {error.message}
        </p>
      )}
      {status?.available === false ? (
        <p className={styles.waiting} role="note">
          {status.reason}
        </p>
      ) : (
        <div className={styles.actions}>
          <button
            type="button"
            className={styles.button}
            data-primary
            disabled={pending || !online || comments.length === 0}
            title={online ? undefined : "offline"}
            onClick={() => {
              void submit(comments).then((sent) => {
                if (sent) onSent?.();
              });
            }}
          >
            <ButtonIcon icon={finished ? Play : Send} />
            {finished ? "Continue with the comments" : "Send to agent"}
          </button>
        </div>
      )}
    </>
  );
}

// The button that says how many comments wait, and the list it opens. Nothing
// is sent before the owner saw the list.
export function CommentsButton({
  sessionId,
  paths,
  className,
  onShow,
}: {
  sessionId: string;
  // The files on the screen, in their order.
  paths: string[];
  className: string | undefined;
  onShow: (comment: LineComment) => void;
}) {
  const comments = sortComments(useLineComments(sessionId), paths);
  const sending = useSendComments(sessionId);
  const [open, setOpen] = useState(false);
  if (comments.length === 0 && !open) return null;
  return (
    <Dialog.Root open={open} onOpenChange={setOpen}>
      <Dialog.Trigger className={className} aria-label={`Comments (${comments.length})`}>
        <MessageSquare size={14} aria-hidden />
        <span className={styles.word}>Comments</span> {comments.length}
      </Dialog.Trigger>
      <Dialog.Portal>
        <Dialog.Overlay className={styles.overlay} />
        <DialogContent className={styles.panel} aria-describedby={undefined}>
          <div className={styles.panelHead}>
            <Dialog.Title className={styles.title}>Comments for the agent</Dialog.Title>
            <Dialog.Close className={styles.button} aria-label="Close">
              <X size={16} aria-hidden />
            </Dialog.Close>
          </div>
          {comments.length === 0 && <p className={styles.waiting}>No comments.</p>}
          <CommentList
            sessionId={sessionId}
            comments={comments}
            sending={sending}
            finished={false}
            onShow={(comment) =>
              paths.includes(comment.path)
                ? () => {
                    setOpen(false);
                    onShow(comment);
                  }
                : undefined
            }
            onSent={() => setOpen(false)}
          />
        </DialogContent>
      </Dialog.Portal>
    </Dialog.Root>
  );
}

// What was not sent before the session finished. There are no files to show
// any more, but the text is not lost, and sending it continues the session.
export function LeftComments({ sessionId }: { sessionId: string }) {
  const comments = sortComments(useLineComments(sessionId), []);
  const sending = useSendComments(sessionId);
  if (comments.length === 0) return null;
  return (
    <section className={styles.left} aria-labelledby="left-comments">
      <h2 id="left-comments" className={styles.title}>
        Comments not sent yet
      </h2>
      <CommentList
        sessionId={sessionId}
        comments={comments}
        sending={sending}
        finished
        onShow={() => undefined}
      />
    </section>
  );
}
