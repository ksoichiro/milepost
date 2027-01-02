import * as Dialog from "@radix-ui/react-dialog";
import { Check, Copy } from "lucide-react";
import { useState, type FormEvent } from "react";
import { DialogContent } from "../../components/DialogContent";
import { errorMessage, useCreateRunner, useRenewRunnerCode } from "../../api/mutations";
import type { Runner, RunnerEnrollment } from "../../api/types";
import { toast } from "../../components/Toast";
import { appUrl } from "../../lib/base";
import { copyText } from "../../lib/clipboard";
import { useViewport } from "../../lib/useViewport";
import dialog from "../agent/StartDialog.module.css";
import { runnerStatusText, sinceText } from "../runners/runnerText";
import own from "./RunnersSection.module.css";

function Command({ label, text }: { label: string; text: string }) {
  return (
    <div className={own.command}>
      <code>{text}</code>
      <button
        type="button"
        className={own.small}
        aria-label={`Copy ${label}`}
        title="Copy"
        onClick={() =>
          void copyText(text).then((copied) => {
            if (copied) toast.info("Copied");
            else toast.error("Could not copy");
          })
        }
      >
        <Copy size={14} aria-hidden />
      </button>
    </div>
  );
}

// Registers a runner and shows what to type on the other machine. With a name
// in renew it only makes a new code for a runner that never connected.
export function AddRunnerDialog({
  renew,
  runners,
  onClose,
}: {
  renew: string;
  runners: Runner[];
  onClose(): void;
}) {
  const phone = useViewport() === "phone";
  const create = useCreateRunner();
  const code = useRenewRunnerCode();
  const [name, setName] = useState(renew);
  const [made, setMade] = useState<RunnerEnrollment | null>(null);
  const pending = create.isPending || code.isPending;
  const failure = create.error ?? code.error;
  // The list is polled, so the dialog says when the other machine is there.
  const status = runners.find((runner) => runner.id === made?.runner.id);
  const connected = status !== undefined && status.status !== "not_connected";

  function submit(event: FormEvent) {
    event.preventDefault();
    if (renew === "") create.mutate(name.trim(), { onSuccess: setMade });
    else code.mutate(renew, { onSuccess: setMade });
  }

  return (
    <Dialog.Root open onOpenChange={(open) => !open && !pending && onClose()}>
      <Dialog.Portal>
        <Dialog.Overlay className={dialog.overlay} />
        <DialogContent
          className={phone ? dialog.sheet : dialog.dialog}
          aria-describedby={undefined}
          // The code is shown once, so a stray click must not lose it.
          onInteractOutside={(event) => made !== null && event.preventDefault()}
        >
          <Dialog.Title className={dialog.title}>
            {made !== null
              ? `Connect ${made.runner.name}`
              : renew === ""
                ? "Add runner"
                : `New code for ${renew}`}
          </Dialog.Title>
          {made === null ? (
            <form className={dialog.form} onSubmit={submit}>
              {renew === "" ? (
                <label className={dialog.field}>
                  Name
                  <input
                    className={dialog.control}
                    value={name}
                    placeholder="studio"
                    autoComplete="off"
                    autoCapitalize="none"
                    spellCheck={false}
                    disabled={pending}
                    onChange={(event) => setName(event.target.value)}
                  />
                  <span className={dialog.muted}>
                    How this machine is called here. Letters, digits, dots, dashes and underscores.
                  </span>
                </label>
              ) : (
                <p className={dialog.muted}>The earlier code stops working.</p>
              )}
              {failure !== null && (
                <p role="alert" className={dialog.error}>
                  {errorMessage(failure)}
                </p>
              )}
              <div className={dialog.actions}>
                <Dialog.Close className={dialog.secondary} type="button" disabled={pending}>
                  Cancel
                </Dialog.Close>
                <button
                  className={dialog.primary}
                  type="submit"
                  disabled={pending || name.trim() === ""}
                >
                  {renew === "" ? "Create" : "New code"}
                </button>
              </div>
            </form>
          ) : (
            <div className={dialog.form}>
              <ol className={own.steps}>
                <li className={own.step}>
                  <p>Install milepost on that machine, then register it:</p>
                  <Command
                    label="the register command"
                    text={`milepost runner register --url ${appUrl("")}`}
                  />
                </li>
                <li className={own.step}>
                  <p>
                    Type this code when it asks. It works once, until {sinceText(made.expires_at)}:
                  </p>
                  <Command label="the code" text={made.code} />
                </li>
                <li className={own.step}>
                  <p>Start the runner and keep it running:</p>
                  <Command label="the run command" text="milepost runner run" />
                </li>
              </ol>
              <p role="status" className={own.status} data-status={status?.status}>
                {connected ? (
                  <>
                    <Check size={14} aria-hidden /> {runnerStatusText(status)}. Choose it in the
                    Settings of a project next.
                  </>
                ) : (
                  "Not connected yet"
                )}
              </p>
              <div className={dialog.actions}>
                <button type="button" className={dialog.primary} onClick={onClose}>
                  {connected ? "Done" : "Close"}
                </button>
              </div>
            </div>
          )}
        </DialogContent>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
