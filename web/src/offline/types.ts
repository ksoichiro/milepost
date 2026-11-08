import type { CreateTaskInput, MoveInput, Task, UpdateTaskInput } from "../api/types";

// pending: waits for the server. conflict: the task changed on the server
// since the edit was made. failed: the server refused the write. The last two
// wait for the owner (see the offline write queue design, section 6).
export type EntryState = "pending" | "conflict" | "failed";

type Common = {
  seq: number;
  prefix: string;
  queuedAt: string;
  state: EntryState;
  error?: string;
  // A request that failed at the network level may still have reached the
  // server. Creations and comments are looked up before they are sent again.
  maybeSent?: boolean;
};

export type UpdateEntry = Common & {
  kind: "update";
  taskId: string;
  patch: UpdateTaskInput;
  // The task's updated_at when the edit was made; the compare-and-set value.
  baseUpdatedAt: string | null;
  // The fields of the cached task that the edit changed, as the screen showed
  // them. Applied again over fetched rows (see overlay.ts).
  view: Partial<Task>;
};
export type MoveEntry = Common & {
  kind: "move";
  taskId: string;
  move: MoveInput;
  view: Partial<Task>;
};
export type CreateEntry = Common & { kind: "create"; input: CreateTaskInput };
export type CommentEntry = Common & { kind: "comment"; taskId: string; body: string };

export type Entry = UpdateEntry | MoveEntry | CreateEntry | CommentEntry;

type Distribute<T> = T extends Entry ? Omit<T, "seq" | "queuedAt" | "state"> : never;
export type NewEntry = Distribute<Entry>;
