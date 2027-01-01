import * as Dialog from "@radix-ui/react-dialog";
import { useQueryClient } from "@tanstack/react-query";
import { useEffect, useState, type FormEvent } from "react";
import { DialogContent } from "./DialogContent";
import { authEvents } from "../api/client";
import { setPreferences } from "../lib/preferences";
import styles from "./TokenPrompt.module.css";

export function TokenPrompt() {
  const queryClient = useQueryClient();
  const [open, setOpen] = useState(false);
  const [token, setToken] = useState("");

  useEffect(() => {
    const onAuthRequired = () => setOpen(true);
    authEvents.addEventListener("authRequired", onAuthRequired);
    return () => authEvents.removeEventListener("authRequired", onAuthRequired);
  }, []);

  function save(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    setPreferences({ token: token.trim() || null });
    setToken("");
    setOpen(false);
    // Everything that failed with 401 is retried with the new token. A wrong
    // token fails again and reopens this prompt.
    void queryClient.invalidateQueries();
  }

  return (
    <Dialog.Root open={open} onOpenChange={setOpen}>
      <Dialog.Portal>
        <Dialog.Overlay className={styles.overlay} />
        <DialogContent className={styles.dialog}>
          <Dialog.Title className={styles.title}>Access token required</Dialog.Title>
          <Dialog.Description className={styles.description}>
            This server requires a bearer token. It is stored in this browser only.
          </Dialog.Description>
          <form className={styles.form} onSubmit={save}>
            <label className={styles.field}>
              Access token
              <input
                type="password"
                autoComplete="current-password"
                value={token}
                onChange={(event) => setToken(event.target.value)}
                required
              />
            </label>
            <div className={styles.actions}>
              <button className={styles.primary} type="submit">
                Save
              </button>
            </div>
          </form>
        </DialogContent>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
