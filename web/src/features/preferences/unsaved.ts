import { useEffect, useId } from "react";

// A module-level set of the forms with unsaved edits. The route blocker and the
// beforeunload guard ask it at the moment of leaving, so nothing has to
// re-render when it changes.
const unsaved = new Set<string>();

export function hasUnsavedServerChanges(): boolean {
  return unsaved.size > 0;
}

// Reports one form's state. Unmounting (leaving the page) clears it, so a form
// that is gone never blocks a later visit.
export function useReportUnsaved(dirty: boolean): void {
  const id = useId();
  useEffect(() => {
    if (!dirty) return;
    unsaved.add(id);
    return () => {
      unsaved.delete(id);
    };
  }, [id, dirty]);
}
