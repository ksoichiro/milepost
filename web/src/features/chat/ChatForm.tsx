import { Link } from "@tanstack/react-router";
import { ArrowLeft, Lightbulb, Send } from "lucide-react";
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
import { DIRECTIONS, ideasPrompt, type DirectionId } from "./suggestIdeas";
import { Select } from "../../components/Select";
import { ButtonIcon } from "../../components/ButtonIcon";
import { AttachButton, AttachmentErrors, AttachmentList } from "../agent/Attachments";
import { useImageAttachments } from "../agent/useImageAttachments";
import { MicButton, SpeechError } from "../agent/MicButton";
import { useSpeechInput } from "../agent/useSpeechInput";

// The new-chat form: one question, and the Backend, Model and Effort tucked under
// Options since most questions take the defaults.
export function ChatForm({
  prefix,
  task,
  initialPrompt,
  onStarted,
  heading,
  suggest,
}: {
  // Absent for a help chat: a question about milepost itself, which belongs to no
  // project and takes no images.
  prefix?: string;
  task?: { id: string; title: string };
  initialPrompt?: string;
  onStarted?: (sessionId: string) => void;
  heading?: string;
  // Opens the direction picker of "Suggest ideas" at once (the palette command).
  suggest?: boolean;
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
      ? "Ask about milepost"
      : task
        ? "Ask about this task"
        : projectName
          ? `Ask about ${projectName} project`
          : "Ask about this project");
  const disabled = pending || blocked !== null;
  const upload = useUploadPendingImage(prefix ?? "");
  const attached = useImageAttachments((file) => upload.mutateAsync(file));
  const speech = useSpeechInput(prompt, setPrompt, disabled);
  // A failed or unfinished image blocks sending, so the question never starts
  // without an image the owner meant to include.
  const canSend = prompt.trim() !== "" && !attached.uploading && !attached.failed;
  // A project-wide question only: a help chat has no project and a task's chat
  // is about that task.
  const canSuggest = !help && !task;
  const [picking, setPicking] = useState(suggest === true);

  function suggestIdeas(direction: DirectionId) {
    submit(ideasPrompt(direction), [], true);
  }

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
          Ask questions about this task. The agent reads the task
          {noRepository ? "" : " and the repository"} and can comment on and update the task. It
          does not start work. Reading and editing tasks needs no approval. Deleting a task, comment
          or milestone asks for approval first, unless your Claude Code settings allow it.
        </p>
      )}
      {help && (
        <p className={styles.hint}>
          Ask how to install, configure, deploy and use milepost. The answers come from the
          documentation embedded in this version of milepost. This chat cannot see your projects or
          tasks, and cannot change anything.
        </p>
      )}
      {prefix !== undefined && noRepository && (
        <p className={styles.hint}>
          This project has no repository. The agent reads and writes its tasks only.
        </p>
      )}
      {task && noRepository && (
        <p className={styles.hint}>
          Ask the agent to turn this task into a new project when you are ready: it names it with
          you, creates the project with a local repository, moves this task there and registers one
          task that builds a first version.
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
            help ? "Ask about milepost, for example how to set the port" : "Ask about this project"
          }
          rows={8}
          value={prompt}
          disabled={disabled}
          onChange={(changeEvent) => setPrompt(changeEvent.target.value)}
          onPaste={attached.onPaste}
        />
        <AttachmentList attached={attached} />
        <AttachmentErrors attached={attached} />
        <SpeechError speech={speech} />
        <details className={styles.options}>
          <summary>Options</summary>
          <div className={styles.selects}>
            <label className={styles.field}>
              Backend
              <Select
                className={styles.fill}
                value={backend}
                disabled={disabled}
                onChange={(value) => setBackend(value as Backend)}
                options={BACKENDS.map((value) => ({ value, label: backendLabel(value) }))}
              />
            </label>
            <label className={styles.field}>
              Model
              <Select
                className={styles.fill}
                value={choices.model}
                disabled={disabled}
                onChange={(value) => setChoices({ ...choices, model: value })}
                options={BACKEND_CHOICES[backend].models.map((value) => ({
                  value,
                  label: choiceLabel(value),
                }))}
              />
            </label>
            <label className={styles.field}>
              Effort
              <Select
                className={styles.fill}
                value={choices.effort}
                disabled={disabled}
                onChange={(value) => setChoices({ ...choices, effort: value })}
                options={BACKEND_CHOICES[backend].efforts.map((value) => ({
                  value,
                  label: choiceLabel(value),
                }))}
              />
            </label>
          </div>
        </details>
        {error !== null && (
          <p role="alert" className={styles.error}>
            {error}
          </p>
        )}
        {canSuggest && picking && (
          <div className={styles.directions} role="group" aria-label="Direction">
            {DIRECTIONS.map((direction) => (
              <button
                key={direction.id}
                type="button"
                className={styles.direction}
                disabled={disabled}
                onClick={() => suggestIdeas(direction.id)}
              >
                {direction.label}
              </button>
            ))}
          </div>
        )}
        <div className={styles.actions}>
          <div className={styles.leading}>
            {!help && (
              <AttachButton attached={attached} className={styles.attach} disabled={disabled} />
            )}
            <MicButton speech={speech} className={styles.attach} disabled={disabled} />
          </div>
          {pending && (
            // claude takes up to 30 seconds to come up; the request waits for it.
            <span className={styles.starting} role="status">
              <span className={styles.spinner} aria-hidden="true" />
              Starting…
            </span>
          )}
          {canSuggest && (
            <button
              className={styles.attach}
              type="button"
              aria-expanded={picking}
              disabled={disabled}
              onClick={() => setPicking(!picking)}
            >
              <ButtonIcon icon={Lightbulb} />
              Suggest ideas
            </button>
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
