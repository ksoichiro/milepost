import * as Dialog from "@radix-ui/react-dialog";
import { useState, type SubmitEvent } from "react";
import { DialogContent } from "../../components/DialogContent";
import { useSetAutoStartOverride } from "../../api/mutations";
import { getPreferences } from "../../lib/preferences";
import { HoursInput } from "../preferences/AutoStartOverride";
import { hoursLabel, parseHours } from "../preferences/overrideHours";
import styles from "../shell/NewProjectDialog.module.css";

type Props = {
  // null keeps the dialog closed.
  mode: "on" | "off" | null;
  onClose(): void;
};

const explanation = {
  on: "Agents start on Todo tasks until then, whatever the windows say. The setting is cleared by itself afterwards.",
  off: "No new agent is started until then, also inside a window. Running sessions go on. The setting is cleared by itself afterwards.",
} as const;

export function AutoStartOverrideDialog({ mode, onClose }: Props) {
  return (
    <Dialog.Root open={mode !== null} onOpenChange={(next) => !next && onClose()}>
      <Dialog.Portal>
        <Dialog.Overlay className={styles.overlay} />
        <DialogContent className={styles.dialog}>
          {mode !== null && <Body key={mode} mode={mode} onClose={onClose} />}
        </DialogContent>
      </Dialog.Portal>
    </Dialog.Root>
  );
}

function Body({ mode, onClose }: { mode: "on" | "off"; onClose(): void }) {
  const [text, setText] = useState(() => String(getPreferences().autoStartOverrideHours));
  const set = useSetAutoStartOverride();
  const hours = parseHours(text);

  function submit(event: SubmitEvent<HTMLFormElement>) {
    event.preventDefault();
    if (hours === null) return;
    set.mutate({ mode, hours }, { onSuccess: onClose });
  }

  return (
    <>
      <Dialog.Title className={styles.title}>
        {mode === "on" ? "Turn on agent auto start" : "Turn off agent auto start"}
      </Dialog.Title>
      <Dialog.Description className={styles.description}>{explanation[mode]}</Dialog.Description>
      <form className={styles.form} onSubmit={submit} noValidate>
        <label className={styles.field} htmlFor="auto-start-override-hours">
          Hours (1 to 24)
          <HoursInput id="auto-start-override-hours" value={text} onChange={setText} />
        </label>
        {set.error && (
          <p className={styles.error} role="alert">
            {set.error.message}
          </p>
        )}
        <div className={styles.actions}>
          <Dialog.Close className={styles.secondary} type="button">
            Cancel
          </Dialog.Close>
          <button
            className={styles.primary}
            type="submit"
            disabled={hours === null || set.isPending}
          >
            {`Turn ${mode} for ${hours === null ? "N hours" : hoursLabel(hours)}`}
          </button>
        </div>
      </form>
    </>
  );
}
