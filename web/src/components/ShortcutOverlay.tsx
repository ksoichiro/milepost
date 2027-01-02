import * as Dialog from "@radix-ui/react-dialog";
import { X } from "lucide-react";
import { DialogContent } from "./DialogContent";
import styles from "./ShortcutOverlay.module.css";

// The keyboard map of the web design spec (4.7), including keys whose
// actions arrive in later tasks, so the overlay is the one place to learn
// them.
const rows: { keys: string[][]; action: string }[] = [
  { keys: [["j"], ["k"], ["↓"], ["↑"]], action: "Select next / previous row across groups." },
  {
    keys: [["Enter"]],
    action:
      "Open the detail for the selected row (or double click the row outside its title). With the detail open, j/k switch the detail to the newly selected task, and Enter again focuses its description.",
  },
  {
    keys: [["Esc"]],
    action:
      "Close popover, cancel inline edit, leave a detail field, else close detail, else blur filter.",
  },
  { keys: [["c"]], action: "New task at the top of the current group." },
  {
    keys: [["e"]],
    action: "Edit the selected row's title in place, or the detail's title when it is open.",
  },
  { keys: [["r"]], action: "With the detail open, focus its comment box." },
  {
    keys: [["p"], ["s"], ["t"], ["m"]],
    action: "Open the priority / status / type / milestone popover for the selected row.",
  },
  {
    keys: [["x"]],
    action:
      "Tick or untick the selected row for a bulk edit (Shift+click ticks a range). With two or more rows ticked, p / s / t / m / l change all of them (labels are added or removed, not replaced), and Esc clears the ticks.",
  },
  {
    keys: [["y"]],
    action: "Copy the selected task's display ID.",
  },
  {
    keys: [["f"]],
    action: "With the detail open on a wide screen, toggle full screen (hides the list).",
  },
  {
    keys: [
      ["Alt", "↑"],
      ["Alt", "↓"],
    ],
    action:
      "Move the selected task before / after its neighbor in the current group. Alt+Shift+↑ / Alt+Shift+↓ move to top / bottom.",
  },
  {
    keys: [["a"]],
    action:
      "With the detail open, switch between the Detail and Agent tabs (tasks with agent sessions).",
  },
  {
    keys: [["q"]],
    action: "With the detail open, switch between the Detail and Ask tabs (ask about the task).",
  },
  {
    keys: [["l"]],
    action: "With the detail open, open the label picker (toggle labels, or type a new one).",
  },
  {
    keys: [["Shift", "a"]],
    action: "Start an agent session on the selected task, or on every ticked task.",
  },
  { keys: [["Shift", "q"]], action: "Ask about the current project (a new chat)." },
  { keys: [["/"]], action: "Focus the filter field." },
  {
    keys: [
      ["Cmd", "K"],
      ["Ctrl", "K"],
    ],
    action: "Command palette. Typed text searches tasks; start with > to list commands only.",
  },
  {
    keys: [
      ["Cmd", "Shift", "K"],
      ["Ctrl", "Shift", "K"],
    ],
    action: "Command palette with > already typed: commands only.",
  },
  {
    keys: [
      ["Cmd", "B"],
      ["Ctrl", "B"],
    ],
    action: "Hide or show the left rail (wide screens).",
  },
  {
    keys: [
      ["g", "p"],
      ["g", "s"],
      ["g", "m"],
    ],
    action: "Group by priority / status / milestone.",
  },
  { keys: [["h"]], action: "Toggle “show finished”." },
  {
    keys: [["o"], ["p"], ["Enter"]],
    action:
      "In the Merged view, with j / k moving the row: mark it OK, mark it Problem (opens the note), or open / close the note. The next unreviewed row is selected after a mark.",
  },
  { keys: [["?"]], action: "Show the shortcut overlay." },
];

type Props = {
  open: boolean;
  onOpenChange(open: boolean): void;
};

export function ShortcutOverlay({ open, onOpenChange }: Props) {
  return (
    <Dialog.Root open={open} onOpenChange={onOpenChange}>
      <Dialog.Portal>
        <Dialog.Overlay className={styles.overlay} />
        <DialogContent className={styles.dialog} aria-describedby={undefined}>
          <div className={styles.header}>
            <Dialog.Title className={styles.title}>Keyboard shortcuts</Dialog.Title>
            <Dialog.Close className={styles.close} aria-label="Close">
              <X size={16} aria-hidden />
            </Dialog.Close>
          </div>
          <table className={styles.table}>
            <tbody>
              {rows.map((row) => (
                <tr key={row.action}>
                  <th scope="row" className={styles.keys}>
                    {row.keys.map((combo) => (
                      <span key={combo.join("+")} className={styles.combo}>
                        {combo.map((key) => (
                          <kbd key={key} className={styles.kbd}>
                            {key}
                          </kbd>
                        ))}
                      </span>
                    ))}
                  </th>
                  <td className={styles.action}>{row.action}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </DialogContent>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
