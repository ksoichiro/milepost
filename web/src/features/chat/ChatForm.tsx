import { Link } from "@tanstack/react-router";
import { ArrowLeft, Send } from "lucide-react";
import { useState, type FormEvent, type KeyboardEvent } from "react";
import { useUploadPendingImage } from "../../api/mutations";
import { useProjects } from "../../api/queries";
import { useDraft } from "../../lib/drafts";
import { useViewport } from "../../lib/useViewport";
import {
  BACKENDS,
  BACKEND_CHOICES,
  backendLabel,
  choiceLabel,
  type Backend,
} from "../agent/choices";
import styles from "./chat.module.css";
import { useChatStart } from "./useChatStart";
import { ButtonIcon } from "../../components/ButtonIcon";
import { AttachButton, AttachmentErrors, AttachmentList } from "../agent/Attachments";
import { useImageAttachments } from "../agent/useImageAttachments";

// The new-chat form: one question, and the Backend, Model and Effort tucked under
// Options since most questions take the defaults.
export function ChatForm({
  prefix,
  task,
  initialPrompt,
  onStarted,
  heading,
}: {
  // Absent for a help chat: a question about fuda itself, which belongs to no
  // project and takes no images.
  prefix?: string;
  task?: { id: string; title: string };
  initialPrompt?: string;
  onStarted?: (sessionId: string) => void;
  heading?: string;
}) {
  const phone = useViewport() === "phone";
  // A question about a task starts from the given prompt and is not kept as a
  // draft: the saved draft belongs to the project's own new-chat form.
  const [savedPrompt, setSavedPrompt, clearSavedPrompt] = useDraft("chat", prefix ?? "help");
  const [taskPrompt, setTaskPrompt] = useState(initialPrompt ?? "");
  const prompt = task ? taskPrompt : savedPrompt;
  const setPrompt = task ? setTaskPrompt : setSavedPrompt;
  const {
    backend,
    setBackend,
    choices,
    setChoices,
    blocked,
    noRepository,
    pending,
    error,
    submit,
  } = useChatStart(prefix, {
    task: task?.id,
    onSent: task ? undefined : clearSavedPrompt,
    onStarted,
  });
  // Name the project so the owner sees what the question is about. Until the
  // project list arrives the heading stays generic instead of showing the prefix.
  const projectName = useProjects().data?.find((candidate) => candidate.prefix === prefix)?.name;
  const help = prefix === undefined;
  const title =
    heading ??
    (help
      ? "Ask about fuda"
      : task
        ? "Ask about this task"
        : projectName
          ? `Ask about ${projectName} project`
          : "Ask about this project");
  const disabled = pending || blocked !== null || noRepository;
  const upload = useUploadPendingImage(prefix ?? "");
  const attached = useImageAttachments((file) => upload.mutateAsync(file));
  // A failed or unfinished image blocks sending, so the question never starts
  // without an image the owner meant to include.
  const canSend = prompt.trim() !== "" && !attached.uploading && !attached.failed;

  function onSubmit(formEvent: FormEvent<HTMLFormElement>) {
    formEvent.preventDefault();
    if (canSend) submit(prompt, attached.imageIds);
  }

  function onKeyDown(event: KeyboardEvent<HTMLFormElement>) {
    // The Enter that confirms an IME conversion must not send.
    if (event.nativeEvent.isComposing || event.keyCode === 229) return;
    if (event.key === "Enter" && (event.metaKey || event.ctrlKey)) {
      event.preventDefault();
      if (canSend) submit(prompt, attached.imageIds);
    }
  }

  return (
    <section className={styles.form} aria-label={title}>
      <div className={styles.formHeader}>
        {phone && !task && prefix === undefined && (
          <Link to="/help" className={styles.back} aria-label="Back to chats">
            <ArrowLeft size={16} aria-hidden />
          </Link>
        )}
        {phone && !task && prefix !== undefined && (
          <Link
            to="/p/$prefix/ask"
            params={{ prefix }}
            className={styles.back}
            aria-label="Back to chats"
          >
            <ArrowLeft size={16} aria-hidden />
          </Link>
        )}
        <h2 className={styles.formHeading}>{title}</h2>
      </div>
      {task && (
        <p className={styles.hint}>
          Ask questions about this task. The agent reads the task and the repository and can comment
          on and update the task. It does not start work. Reading and editing tasks needs no
          approval. Deleting a task, comment or milestone asks for approval first, unless your
          Claude Code settings allow it.
        </p>
      )}
      {help && (
        <p className={styles.hint}>
          Ask how to install, configure, deploy and use fuda. The answers come from the
          documentation embedded in this version of fuda. This chat cannot see your projects or
          tasks, and cannot change anything.
        </p>
      )}
      {prefix !== undefined && noRepository && (
        <p className={styles.hint}>
          Set the repository path in Settings to ask about the repository.{" "}
          <Link to="/p/$prefix/settings" params={{ prefix }}>
            Settings
          </Link>
        </p>
      )}
      {blocked !== null && <p className={styles.hint}>{blocked}</p>}
      <form
        className={styles.formBody}
        onSubmit={onSubmit}
        onKeyDown={onKeyDown}
        onDragOver={attached.onDragOver}
        onDrop={attached.onDrop}
      >
        <textarea
          className={styles.prompt}
          aria-label="Question"
          placeholder={
            help ? "Ask about fuda, for example how to set the port" : "Ask about this project"
          }
          rows={8}
          value={prompt}
          disabled={disabled}
          onChange={(changeEvent) => setPrompt(changeEvent.target.value)}
          onPaste={attached.onPaste}
        />
        <AttachmentList attached={attached} />
        <AttachmentErrors attached={attached} />
        <details className={styles.options}>
          <summary>Options</summary>
          <div className={styles.selects}>
            <label className={styles.field}>
              Backend
              <select
                className={styles.control}
                value={backend}
                disabled={disabled}
                onChange={(changeEvent) => setBackend(changeEvent.target.value as Backend)}
              >
                {BACKENDS.map((value) => (
                  <option key={value} value={value}>
                    {backendLabel(value)}
                  </option>
                ))}
              </select>
            </label>
            <label className={styles.field}>
              Model
              <select
                className={styles.control}
                value={choices.model}
                disabled={disabled}
                onChange={(changeEvent) =>
                  setChoices({ ...choices, model: changeEvent.target.value })
                }
              >
                {BACKEND_CHOICES[backend].models.map((value) => (
                  <option key={value} value={value}>
                    {choiceLabel(value)}
                  </option>
                ))}
              </select>
            </label>
            <label className={styles.field}>
              Effort
              <select
                className={styles.control}
                value={choices.effort}
                disabled={disabled}
                onChange={(changeEvent) =>
                  setChoices({ ...choices, effort: changeEvent.target.value })
                }
              >
                {BACKEND_CHOICES[backend].efforts.map((value) => (
                  <option key={value} value={value}>
                    {choiceLabel(value)}
                  </option>
                ))}
              </select>
            </label>
          </div>
        </details>
        {error !== null && (
          <p role="alert" className={styles.error}>
            {error}
          </p>
        )}
        <div className={styles.actions}>
          {!help && (
            <AttachButton attached={attached} className={styles.attach} disabled={disabled} />
          )}
          {pending && (
            // claude takes up to 30 seconds to come up; the request waits for it.
            <span className={styles.starting} role="status">
              <span className={styles.spinner} aria-hidden="true" />
              Starting…
            </span>
          )}
          <button className={styles.primary} type="submit" disabled={disabled || !canSend}>
            <ButtonIcon icon={Send} />
            Send
          </button>
        </div>
      </form>
    </section>
  );
}
