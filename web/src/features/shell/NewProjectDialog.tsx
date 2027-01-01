import * as Dialog from "@radix-ui/react-dialog";
import { useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { useState, type FormEvent } from "react";
import { DialogContent } from "../../components/DialogContent";
import { api, ApiError, expectData } from "../../api/client";
import { queryKeys } from "../../api/queries";
import styles from "./NewProjectDialog.module.css";
import { ButtonIcon } from "../../components/ButtonIcon";
import { Plus } from "lucide-react";

type Props = {
  open: boolean;
  // Absent on the "/" screen, where there is nothing to go back to.
  onOpenChange?: (open: boolean) => void;
};

export function NewProjectDialog({ open, onOpenChange }: Props) {
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const [prefix, setPrefix] = useState("");
  const [name, setName] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [pending, setPending] = useState(false);

  async function create(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    setPending(true);
    setError(null);
    try {
      const project = expectData(
        await api.POST("/api/v1/projects", {
          body: { prefix: prefix.trim().toUpperCase(), name: name.trim() },
        }),
      );
      await queryClient.invalidateQueries({ queryKey: queryKeys.projects });
      onOpenChange?.(false);
      await navigate({ to: "/p/$prefix", params: { prefix: project.prefix } });
    } catch (err) {
      setError(err instanceof ApiError ? err.detail : "Could not reach the server.");
    } finally {
      setPending(false);
    }
  }

  return (
    <Dialog.Root open={open} {...(onOpenChange && { onOpenChange })}>
      <Dialog.Portal>
        <Dialog.Overlay className={styles.overlay} />
        <DialogContent
          className={styles.dialog}
          {...(!onOpenChange && {
            onEscapeKeyDown: (event: KeyboardEvent) => event.preventDefault(),
            onPointerDownOutside: (event: Event) => event.preventDefault(),
          })}
        >
          <Dialog.Title className={styles.title}>Create a project</Dialog.Title>
          <Dialog.Description className={styles.description}>
            The prefix starts every task ID, for example MOD-1. To have milepost create or clone the
            project's repository, open Settings after creating it and use Create repository.
          </Dialog.Description>
          <form className={styles.form} onSubmit={create}>
            <label className={styles.field}>
              Prefix
              <input
                value={prefix}
                onChange={(event) => setPrefix(event.target.value.toUpperCase())}
                pattern="[A-Z][A-Z0-9]{1,9}"
                title="2 to 10 letters or digits, starting with a letter"
                autoCapitalize="characters"
                required
              />
            </label>
            <label className={styles.field}>
              Name
              <input value={name} onChange={(event) => setName(event.target.value)} required />
            </label>
            {error !== null && (
              <p className={styles.error} role="alert">
                {error}
              </p>
            )}
            <div className={styles.actions}>
              {onOpenChange && (
                <Dialog.Close className={styles.secondary} type="button">
                  Cancel
                </Dialog.Close>
              )}
              <button className={styles.primary} type="submit" disabled={pending}>
                <ButtonIcon icon={Plus} />
                Create
              </button>
            </div>
          </form>
        </DialogContent>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
