import * as Dialog from "@radix-ui/react-dialog";
import { useState, type FormEvent } from "react";
import { DialogContent } from "../../components/DialogContent";
import { useCreateTask } from "../../api/mutations.tasks";
import { usePreventionDraft } from "../../api/queries";
import type { components } from "../../api/schema";
import { toast } from "../../components/Toast";
import { MarkdownEditor } from "../markdown-editor/MarkdownEditor";
import styles from "./PreventionTaskDialog.module.css";

type Draft = components["schemas"]["PreventionDraft"];

type Props = {
  prefix: string;
  sha: string;
  note: string;
  onClose(): void;
  onCreated(): void;
};

// The new task form for a problem found in a merge, filled in with the draft
// the server builds. Nothing is created until the owner saves, so the review
// can go on without leaving the Merged view.
export function PreventionTaskDialog({ prefix, sha, note, onClose, onCreated }: Props) {
  const draft = usePreventionDraft(prefix, sha, note);
  return (
    <Dialog.Root open onOpenChange={(open) => !open && onClose()}>
      <Dialog.Portal>
        <Dialog.Overlay className={styles.overlay} />
        <DialogContent className={styles.dialog}>
          <Dialog.Title className={styles.title}>Create prevention task</Dialog.Title>
          <Dialog.Description className={styles.description}>
            Edit the draft and save it as a new task in {prefix}.
          </Dialog.Description>
          {draft.data ? (
            <DraftForm prefix={prefix} draft={draft.data} onClose={onClose} onCreated={onCreated} />
          ) : draft.isError ? (
            <>
              <p className={styles.error} role="alert">
                Could not build the draft.
              </p>
              <div className={styles.actions}>
                <Dialog.Close className={styles.secondary}>Close</Dialog.Close>
              </div>
            </>
          ) : (
            <p className={styles.description}>Loading the draft…</p>
          )}
        </DialogContent>
      </Dialog.Portal>
    </Dialog.Root>
  );
}

function DraftForm({
  prefix,
  draft,
  onClose,
  onCreated,
}: {
  prefix: string;
  draft: Draft;
  onClose(): void;
  onCreated(): void;
}) {
  const create = useCreateTask(prefix);
  const [title, setTitle] = useState(draft.title);
  const [body, setBody] = useState(draft.body);
  const related = draft.related_to ?? [];

  function save(event?: FormEvent<HTMLFormElement>) {
    event?.preventDefault();
    if (title.trim() === "" || create.isPending) return;
    // A failure is toasted by the mutation and the form stays open.
    create.mutate(
      { title: title.trim(), body, related_to: related },
      {
        onSuccess: (task) => {
          // null: queued offline, which the mutation already toasted.
          if (task) toast.info(`Created ${task.display_id}`);
          onCreated();
        },
      },
    );
  }

  return (
    <form className={styles.form} onSubmit={save}>
      <label className={styles.field}>
        Title
        <input value={title} onChange={(event) => setTitle(event.target.value)} required />
      </label>
      <div className={styles.field}>
        <span>Description</span>
        <MarkdownEditor
          className={styles.editor}
          label="Description"
          value={body}
          onChange={setBody}
          onSubmit={() => save()}
          onEscape={onClose}
        />
      </div>
      <p className={styles.related}>
        Related: {related.length > 0 ? related.join(", ") : "none (the merge has no task)"}
      </p>
      <div className={styles.actions}>
        <Dialog.Close className={styles.secondary} type="button">
          Cancel
        </Dialog.Close>
        <button
          className={styles.primary}
          type="submit"
          disabled={create.isPending || title.trim() === ""}
        >
          Save
        </button>
      </div>
    </form>
  );
}
