import * as Dialog from "@radix-ui/react-dialog";
import { useState, type FormEvent } from "react";
import { DialogContent } from "../../components/DialogContent";
import styles from "./NewTaskSheet.module.css";

type Props = {
  groupLabel: string;
  onSubmit(title: string): Promise<void>;
  onCancel(): void;
};

// The phone form of the new-task row: a bottom sheet with the one input.
export function NewTaskSheet({ groupLabel, onSubmit, onCancel }: Props) {
  const [title, setTitle] = useState("");
  const [pending, setPending] = useState(false);

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const trimmed = title.trim();
    if (trimmed === "" || pending) return;
    setPending(true);
    try {
      await onSubmit(trimmed);
    } finally {
      setPending(false);
    }
  }

  return (
    <Dialog.Root open onOpenChange={(open) => !open && onCancel()}>
      <Dialog.Portal>
        <Dialog.Overlay className={styles.overlay} />
        <DialogContent className={styles.sheet} aria-describedby={undefined}>
          <Dialog.Title className={styles.title}>New task in {groupLabel}</Dialog.Title>
          <form onSubmit={submit}>
            <input
              className={styles.input}
              aria-label="Title"
              value={title}
              onChange={(event) => setTitle(event.target.value)}
              autoFocus
            />
          </form>
        </DialogContent>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
