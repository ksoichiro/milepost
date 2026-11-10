import { useNavigate } from "@tanstack/react-router";
import { useCreateTask } from "../../api/mutations";
import type { Project } from "../../api/types";
import { toast } from "../../components/Toast";
import { NewTaskSheet } from "../tasks/NewTaskSheet";

// "Add to inbox" from the palette: the quick-add sheet over whatever page is
// open, so the owner drops a task without switching to the inbox. The task
// gets the inbox's default status. A URL alone is a fine title: sorting
// expands it later.
export function AddToInboxSheet({ inbox, onClose }: { inbox: Project; onClose(): void }) {
  const create = useCreateTask(inbox.prefix);
  const navigate = useNavigate();

  async function submit(title: string) {
    let created;
    try {
      created = await create.mutateAsync({ title });
    } catch {
      // Reported by the mutation, with a retry.
      return;
    }
    onClose();
    // null: queued while offline, which the mutation already says.
    if (created) {
      const { prefix, display_id: id } = created;
      toast.info(`Added ${id} to ${inbox.name}`, {
        action: {
          label: "Open",
          onClick: () => void navigate({ to: "/p/$prefix/tasks/$id", params: { prefix, id } }),
        },
      });
    }
  }

  return <NewTaskSheet groupLabel={inbox.name} onSubmit={submit} onCancel={onClose} />;
}
