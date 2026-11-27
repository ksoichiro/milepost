import { Fragment, useState } from "react";
import { useNavigate } from "@tanstack/react-router";
import { useDeleteMergedReview, usePutMergedReview } from "../../api/mutations";
import { useMerged } from "../../api/queries";
import type { components } from "../../api/schema";
import { DatePicker } from "../../components/DatePicker";
import { Skeleton } from "../../components/Skeleton";
import { copyText } from "../../lib/clipboard";
import { useViewport } from "../../lib/useViewport";
import { Route } from "../../routes/p.$prefix.branches";
import { PreventionTaskDialog } from "./PreventionTaskDialog";
import { TaskLink } from "./TaskLink";
import styles from "./BranchesScreen.module.css";

type MergedItem = components["schemas"]["MergedItem"];

function dateOffset(date: string, days: number): string {
  const value = new Date(`${date}T12:00:00Z`);
  value.setUTCDate(value.getUTCDate() + days);
  return value.toISOString().slice(0, 10);
}

export function MergedView({ prefix }: { prefix: string }) {
  const search = Route.useSearch();
  const navigate = useNavigate({ from: "/p/$prefix/branches" });
  const query = useMerged(prefix, search.from, search.to);
  const phone = useViewport() === "phone";
  const setRange = (from: string, to: string) =>
    void navigate({ search: (old) => ({ ...old, from, to }) });
  const defaultRange = useMerged(prefix);
  const chooseShortcut = async (fromOffset: number, toOffset: number) => {
    const result = await defaultRange.refetch();
    if (!result.isSuccess) return;
    const today = dateOffset(result.data.to, 1);
    setRange(dateOffset(today, fromOffset), dateOffset(today, toOffset));
  };
  // The row whose note panel is open stays listed while "Hide reviewed" is on,
  // so that marking it "Problem" does not take the panel away.
  const [noteOpen, setNoteOpen] = useState<string>();
  const data = query.data;
  const items = (data?.items ?? []).filter(
    (item) => !search.hide_reviewed || !item.review || item.sha === noteOpen,
  );
  return (
    <>
      <p className={styles.hint}>
        Changes merged into main in the chosen period, riskiest first. Mark each one OK, or Problem
        with a note. A Problem can become a prevention task or copy a revert command (fuda never
        reverts). Marking does not change any task.
      </p>
      <div className={styles.controls}>
        <button
          className={styles.button}
          disabled={defaultRange.isFetching}
          onClick={() => void chooseShortcut(0, 0)}
        >
          Today
        </button>
        <button
          className={styles.button}
          disabled={defaultRange.isFetching}
          onClick={() => void chooseShortcut(-1, -1)}
        >
          Yesterday
        </button>
        <button
          className={styles.button}
          disabled={defaultRange.isFetching}
          onClick={() => void chooseShortcut(-6, 0)}
        >
          Last 7 days
        </button>
        <DatePicker
          aria-label="Pick date"
          placeholder="Pick date"
          value={data && data.from === data.to ? data.from : ""}
          openTo={data?.to}
          onChange={(day) => {
            if (day) setRange(day, day);
          }}
        />
        <label title="Hide the changes you already marked OK or Problem">
          <input
            type="checkbox"
            checked={!!search.hide_reviewed}
            onChange={(e) =>
              void navigate({
                search: (old) => ({ ...old, hide_reviewed: e.target.checked ? 1 : undefined }),
              })
            }
          />{" "}
          Hide reviewed
        </label>
      </div>
      {data === undefined ? (
        query.isPending ? (
          <Skeleton rows={4} />
        ) : (
          <p role="alert">Could not load merged changes.</p>
        )
      ) : (
        <>
          <p className={styles.hint}>{data.repo_path || "No repo path"}</p>
          {data.error && (
            <p role="status" className={styles.error}>
              {data.error}
            </p>
          )}
          {items.length === 0 ? (
            <p className={styles.empty}>No merged changes.</p>
          ) : (
            <ul className={styles.list} aria-label="Merged changes">
              {items.map((item, index) => {
                const date = item.merged_at.slice(0, 10);
                const heading =
                  data.from !== data.to &&
                  (index === 0 || items[index - 1]?.merged_at.slice(0, 10) !== date);
                return (
                  <Fragment key={item.sha}>
                    {heading && (
                      <li className={styles.dateHeading}>
                        <h2>{date}</h2>
                      </li>
                    )}
                    <MergedRow
                      prefix={prefix}
                      item={item}
                      phone={phone}
                      noteOpen={noteOpen === item.sha}
                      setNoteOpen={(open) => setNoteOpen(open ? item.sha : undefined)}
                    />
                  </Fragment>
                );
              })}
            </ul>
          )}
        </>
      )}
    </>
  );
}

function MergedRow({
  prefix,
  item,
  phone,
  noteOpen,
  setNoteOpen,
}: {
  prefix: string;
  item: MergedItem;
  phone: boolean;
  noteOpen: boolean;
  setNoteOpen: (open: boolean) => void;
}) {
  const put = usePutMergedReview(prefix);
  const remove = useDeleteMergedReview(prefix);
  const busy = put.isPending || remove.isPending;
  // The note the prevention task form was opened with; unset while it is closed.
  const [draftNote, setDraftNote] = useState<string>();
  const verdict = item.review?.verdict;
  const savedNote = item.review?.note ?? "";
  // A failed write is toasted by the mutation; the row just stays as it was.
  const mark = (next: "ok" | "problem", note = savedNote, then?: () => void) =>
    put.mutate({ sha: item.sha, verdict: next, note }, { onSuccess: then });
  return (
    <li
      className={styles.row}
      data-phone={phone || undefined}
      data-reviewed={item.review ? true : undefined}
    >
      <div className={styles.head}>
        <time dateTime={item.merged_at}>{item.merged_at.slice(11, 16)}</time>
        {(item.tasks ?? []).length === 0 ? (
          <span>No task</span>
        ) : (
          item.tasks?.map((task) => (
            <span key={task.record_id}>
              <TaskLink prefix={prefix} id={task.display_id} /> {task.title}
            </span>
          ))
        )}
        <span className={styles.name}>
          {item.branch || (item.pull_requests?.[0] ? `#${item.pull_requests[0].number}` : "")}
        </span>
      </div>
      <div className={styles.meta}>
        <span>
          {item.diff.files} files +{item.diff.additions} -{item.diff.deletions}
        </span>
        {item.kinds?.map((kind) => (
          <span key={kind} className={styles.badge} data-kind={kind}>
            {kind}
          </span>
        ))}
      </div>
      <div className={styles.reviewActions}>
        <button
          className={styles.button}
          aria-pressed={verdict === "ok"}
          disabled={busy}
          onClick={() => {
            setNoteOpen(false);
            if (verdict !== "ok") mark("ok");
          }}
        >
          OK
        </button>
        <button
          className={styles.button}
          aria-pressed={verdict === "problem"}
          aria-expanded={noteOpen}
          disabled={busy}
          onClick={() => {
            if (verdict === "problem") setNoteOpen(!noteOpen);
            else mark("problem", savedNote, () => setNoteOpen(true));
          }}
        >
          Problem
        </button>
        {item.review && (
          <button
            className={styles.button}
            title="Remove the OK or Problem mark from this change"
            disabled={busy}
            onClick={() => {
              setNoteOpen(false);
              remove.mutate(item.sha);
            }}
          >
            Clear mark
          </button>
        )}
        {savedNote && !noteOpen && <span className={styles.reviewNote}>{savedNote}</span>}
      </div>
      {noteOpen && (
        <NotePanel
          initial={savedNote}
          busy={busy}
          onClose={() => setNoteOpen(false)}
          onSave={(note) => mark("problem", note, () => setNoteOpen(false))}
          onCreateTask={(note) => {
            // The note goes into the draft and is kept on the mark as well.
            if (note !== savedNote) mark("problem", note);
            setDraftNote(note);
          }}
          onCopyRevert={() => void copyText(item.revert_command)}
        />
      )}
      {draftNote !== undefined && (
        <PreventionTaskDialog
          prefix={prefix}
          sha={item.sha}
          note={draftNote}
          onClose={() => setDraftNote(undefined)}
          onCreated={() => {
            setDraftNote(undefined);
            setNoteOpen(false);
          }}
        />
      )}
    </li>
  );
}

function NotePanel({
  initial,
  busy,
  onClose,
  onSave,
  onCreateTask,
  onCopyRevert,
}: {
  initial: string;
  busy: boolean;
  onClose: () => void;
  onSave: (note: string) => void;
  onCreateTask: (note: string) => void;
  onCopyRevert: () => void;
}) {
  const [note, setNote] = useState(initial);
  return (
    <div
      className={styles.notePanel}
      onKeyDown={(event) => {
        if (event.key === "Escape") {
          event.stopPropagation();
          onClose();
        }
      }}
    >
      <textarea
        aria-label="Note"
        placeholder="What went wrong"
        rows={3}
        // The panel opens on a click of "Problem": the note is the next thing to type.
        autoFocus
        value={note}
        onChange={(event) => setNote(event.target.value)}
      />
      <div className={styles.reviewActions}>
        <button className={styles.button} onClick={() => onCreateTask(note)}>
          Create prevention task
        </button>
        <button className={styles.button} onClick={onCopyRevert}>
          Copy revert command
        </button>
        <button
          className={styles.button}
          title="Save the Problem mark and note without creating a task"
          disabled={busy}
          onClick={() => onSave(note)}
        >
          Mark only
        </button>
      </div>
    </div>
  );
}
