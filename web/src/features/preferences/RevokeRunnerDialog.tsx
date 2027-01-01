import * as Dialog from "@radix-ui/react-dialog";
import { DialogContent } from "../../components/DialogContent";
import { errorMessage, useRevokeRunner } from "../../api/mutations";
import type { Runner } from "../../api/types";
import { useViewport } from "../../lib/useViewport";
import dialog from "../agent/StartDialog.module.css";

export function RevokeRunnerDialog({ runner, onClose }: { runner: Runner; onClose(): void }) {
  const phone = useViewport() === "phone";
  const revoke = useRevokeRunner();
  const sessions = runner.sessions ?? [];
  return (
    <Dialog.Root open onOpenChange={(open) => !open && !revoke.isPending && onClose()}>
      <Dialog.Portal>
        <Dialog.Overlay className={dialog.overlay} />
        <DialogContent className={phone ? dialog.sheet : dialog.dialog}>
          <Dialog.Title className={dialog.title}>Revoke {runner.name}?</Dialog.Title>
          <Dialog.Description className={dialog.muted}>
            It can no longer connect and leaves every project. To use the machine again, add it as a
            new runner. Files on that machine are not deleted.
          </Dialog.Description>
          {sessions.length > 0 && (
            <div className={dialog.field}>
              <span>
                {sessions.length === 1 ? "1 session ends:" : `${sessions.length} sessions end:`}
              </span>
              <ul className={dialog.taskList} aria-label="Sessions that end">
                {sessions.map((session) => (
                  <li key={session.session_id}>
                    {session.kind === "chat" ? "Ask" : session.display_id} {session.title}
                  </li>
                ))}
              </ul>
              {!runner.online && (
                <span className={dialog.warning}>
                  {runner.name} cannot be reached now. An agent that still works there stops when
                  the machine comes back.
                </span>
              )}
            </div>
          )}
          {revoke.error !== null && (
            <p role="alert" className={dialog.error}>
              {errorMessage(revoke.error)}
            </p>
          )}
          <div className={dialog.actions}>
            <Dialog.Close className={dialog.secondary} type="button" disabled={revoke.isPending}>
              Cancel
            </Dialog.Close>
            <button
              type="button"
              className={dialog.primary}
              disabled={revoke.isPending}
              onClick={() => revoke.mutate(runner.name, { onSuccess: onClose })}
            >
              Revoke
            </button>
          </div>
        </DialogContent>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
