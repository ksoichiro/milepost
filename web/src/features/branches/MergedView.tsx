import { Fragment, useEffect, useRef, useState } from "react";
import { useNavigate } from "@tanstack/react-router";
import { useDeleteMergedReview, usePutMergedReview } from "../../api/mutations";
import { useMerged } from "../../api/queries";
import type { components } from "../../api/schema";
import { DatePicker } from "../../components/DatePicker";
import { Skeleton } from "../../components/Skeleton";
import { copyText } from "../../lib/clipboard";
import { useShortcuts } from "../../lib/useShortcuts";
import { useViewport } from "../../lib/useViewport";
import { Route } from "../../routes/p.$prefix.branches";
import { shortSha } from "./branchText";
import { PreventionTaskDialog } from "./PreventionTaskDialog";
import { TaskLink } from "./TaskLink";
import styles from "./BranchesScreen.module.css";

type MergedItem = components["schemas"]["MergedItem"];

// Why a merge needs a review, one phrase per reason the server gives.
const REVIEW_REASON_TEXT: Record<string, string> = {
  auto_merged: "auto-merged, no review before the merge",
  outside_finish: "merged outside Merge and finish",
  no_task: "no task",
  instruction: "changes agent instructions",
};

// A merge you made with Merge or Merge and finish was looked at before it went
// in, so only a merge without a mark and without that path is left to review.
const needsReview = (item: MergedItem) => !item.review && !item.owner_merged;

function dateOffset(date: string, days: number): string {
  const value = new Date(`${date}T12:00:00Z`);
  value.setUTCDate(value.getUTCDate() + days);
  return value.toISOString().slice(0, 10);
}

export function MergedView({ prefix }: { prefix: string }) {
  const search = Route.useSearch();
  const navigate = useNavigate({ from: "/p/$prefix/branches" });
  const query = useMerged(prefix, search.from, search.to, search.sha);
  const phone = useViewport() === "phone";
  const setRange = (from: string, to: string) =>
    void navigate({ search: (old) => ({ ...old, from, to }) });
  const defaultRange = useMerged(prefix);
  const chooseShortcut = async (fromOffset: number, toOffset: number) => {
    const result = await defaultRange.refetch();
    if (!result.isSuccess) return;
    // The default range ends today.
    const today = result.data.to;
    setRange(dateOffset(today, fromOffset), dateOffset(today, toOffset));
  };
  // The row whose note panel is open stays listed while "Hide reviewed" is on,
  // so that marking it "Problem" does not take the panel away. So does the row
  // a link pointed at (`sha`): the link exists to correct a mark.
  const [noteOpen, setNoteOpen] = useState<string>();
  const data = query.data;
  // On unless the URL says `hide_reviewed=0`: the view exists to mark rows, so
  // it opens on what is left to do.
  const hideReviewed = search.hide_reviewed !== 0;
  const items = (data?.items ?? []).filter(
    (item) =>
      (!hideReviewed || !item.review || item.sha === noteOpen || item.sha === search.sha) &&
      (!!search.show_owner_merged ||
        !item.owner_merged ||
        item.sha === noteOpen ||
        item.sha === search.sha) &&
      (!search.auto_merged || item.auto_merged),
  );
  // The selected row takes the keys. Until one is chosen (or when it left the
  // list) the first row is selected, so a key press always has a target.
  const [selectedSha, setSelectedSha] = useState<string | undefined>(search.sha);
  const selected = items.find((item) => item.sha === selectedSha) ?? items[0];
  // The first load picks the first unreviewed row, so the review starts where
  // work is left. It is stored, not derived, so that marking that row (which
  // makes it reviewed) does not move the selection.
  const firstUnreviewed = (data?.items ?? []).find(needsReview);
  if (selectedSha === undefined && firstUnreviewed) setSelectedSha(firstUnreviewed.sha);
  // Counted over the whole range, not the filtered list, so it equals the
  // badge when the range is the badge's period.
  const unreviewed = (data?.items ?? []).filter(needsReview).length;
  const selectedIndex = selected ? items.indexOf(selected) : -1;
  const moveBy = (delta: number) => {
    const target = items[Math.min(items.length - 1, Math.max(0, selectedIndex + delta))];
    if (target) setSelectedSha(target.sha);
  };
  // After a mark the next unreviewed row below takes over, else the first one
  // above, else the row stays. With "Hide reviewed" the marked row is gone, and
  // the row below it is the one that moves up into its place.
  const advanceFrom = (sha: string) => {
    const from = items.findIndex((item) => item.sha === sha);
    if (from < 0) return;
    const next =
      items.slice(from + 1).find(needsReview) ?? items.slice(0, from).reverse().find(needsReview);
    setSelectedSha(next?.sha ?? sha);
  };
  useShortcuts([
    { keys: "j", when: "global", handler: () => moveBy(1) },
    { keys: "arrowdown", when: "global", handler: () => moveBy(1) },
    { keys: "k", when: "global", handler: () => moveBy(-1) },
    { keys: "arrowup", when: "global", handler: () => moveBy(-1) },
  ]);
  return (
    <>
      <p className={styles.hint}>
        Changes merged into main in the chosen period, riskiest first. Each row says why it needs a
        look: merges you made with Merge or Merge and finish are left out. Mark each one OK, or
        Problem with a note. A Problem can become a prevention task or copy a revert command
        (milepost never reverts). Marking does not change any task.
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
            checked={hideReviewed}
            onChange={(e) =>
              void navigate({
                search: (old) => ({ ...old, hide_reviewed: e.target.checked ? undefined : 0 }),
              })
            }
          />{" "}
          Hide reviewed
        </label>
        <label title="Also list the changes you merged with Merge or Merge and finish">
          <input
            type="checkbox"
            checked={!!search.show_owner_merged}
            onChange={(e) =>
              void navigate({
                search: (old) => ({ ...old, show_owner_merged: e.target.checked ? 1 : undefined }),
              })
            }
          />{" "}
          Show owner-merged
        </label>
        <label title="Show only the changes the gated auto-merge made">
          <input
            type="checkbox"
            checked={!!search.auto_merged}
            onChange={(e) =>
              void navigate({
                search: (old) => ({ ...old, auto_merged: e.target.checked ? 1 : undefined }),
              })
            }
          />{" "}
          Auto-merged only
        </label>
        {data && (
          <span title="Merges in the shown days that need a review and that you have not marked OK or Problem">
            Unreviewed {unreviewed}
          </span>
        )}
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
            (!data.error || (data.items?.length ?? 0) > 0) && (
              <p className={styles.empty}>
                {hideReviewed && (data.items?.length ?? 0) > 0
                  ? "No changes left to review."
                  : "No merged changes."}
              </p>
            )
          ) : (
            <ul className={styles.list} role="listbox" aria-label="Merged changes">
              {items.map((item, index) => {
                const date = item.merged_at.slice(0, 10);
                const heading =
                  data.from !== data.to &&
                  (index === 0 || items[index - 1]?.merged_at.slice(0, 10) !== date);
                return (
                  <Fragment key={item.sha}>
                    {heading && (
                      <li className={styles.dateHeading} role="presentation">
                        <h2>{date}</h2>
                      </li>
                    )}
                    <MergedRow
                      prefix={prefix}
                      item={item}
                      phone={phone}
                      selected={item === selected}
                      onSelect={() => setSelectedSha(item.sha)}
                      onMarked={() => advanceFrom(item.sha)}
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
  selected,
  onSelect,
  onMarked,
  noteOpen,
  setNoteOpen,
}: {
  prefix: string;
  item: MergedItem;
  phone: boolean;
  selected: boolean;
  onSelect: () => void;
  // The row is done: it was marked OK, or its Problem panel was closed.
  onMarked: () => void;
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
  const ref = useRef<HTMLLIElement>(null);
  useEffect(() => {
    if (selected) ref.current?.scrollIntoView?.({ block: "nearest" });
  }, [selected]);
  const markOk = () => {
    setNoteOpen(false);
    if (verdict === "ok") onMarked();
    else mark("ok", savedNote, onMarked);
  };
  const markProblem = () => {
    if (verdict === "problem") setNoteOpen(!noteOpen);
    else mark("problem", savedNote, () => setNoteOpen(true));
  };
  // The panel is the last step of a Problem, so closing it moves on.
  const closeNote = () => {
    setNoteOpen(false);
    onMarked();
  };
  return (
    <li
      ref={ref}
      className={styles.row}
      role="option"
      aria-selected={selected}
      tabIndex={selected ? 0 : -1}
      data-highlighted={selected ? "true" : undefined}
      data-phone={phone || undefined}
      data-reviewed={item.review ? true : undefined}
      onClick={onSelect}
    >
      {selected && (
        <RowShortcuts
          busy={busy}
          onOk={markOk}
          onProblem={markProblem}
          onToggleNote={() => {
            if (noteOpen) closeNote();
            else if (verdict === "problem") setNoteOpen(true);
          }}
        />
      )}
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
        <button
          type="button"
          className={`${styles.sha} ${styles.shaButton}`}
          aria-label={`Copy commit hash ${shortSha(item.sha)}`}
          title="Copy the full commit hash"
          onClick={(event) => {
            event.stopPropagation();
            void copyText(item.sha);
          }}
        >
          {shortSha(item.sha)}
        </button>
        <span className={styles.subject}>{item.subject}</span>
      </div>
      <div className={styles.meta}>
        <span>
          {item.diff.files} files +{item.diff.additions} -{item.diff.deletions}
        </span>
        {item.auto_merged && (
          <span
            className={styles.badge}
            data-kind="auto-merged"
            title="Merged by the gated auto-merge, without your review"
          >
            auto-merged
          </span>
        )}
        {item.owner_merged && (
          <span
            className={styles.badge}
            data-kind="owner-merged"
            title="You merged this with Merge or Merge and finish, so it needs no review"
          >
            owner-merged
          </span>
        )}
        {item.kinds?.map((kind) => (
          <span key={kind} className={styles.badge} data-kind={kind}>
            {kind}
          </span>
        ))}
      </div>
      {(item.review_reasons ?? []).length > 0 && (
        <div className={styles.meta}>
          <span className={styles.hint}>
            Check: {(item.review_reasons ?? []).map((r) => REVIEW_REASON_TEXT[r] ?? r).join(", ")}
            {item.instruction_files?.length ? ` (${item.instruction_files.join(", ")})` : ""}
          </span>
        </div>
      )}
      <div className={styles.reviewActions}>
        <button
          className={styles.button}
          aria-pressed={verdict === "ok"}
          disabled={busy}
          onClick={markOk}
        >
          OK
        </button>
        <button
          className={styles.button}
          aria-pressed={verdict === "problem"}
          aria-expanded={noteOpen}
          disabled={busy}
          onClick={markProblem}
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
          onClose={closeNote}
          onSave={(note) => mark("problem", note, closeNote)}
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
            closeNote();
          }}
        />
      )}
    </li>
  );
}

// Mounted only on the selected row, so the keys act on it and the scope leaves
// the stack when the selection moves. Typing in the note or the date picker
// suppresses them, as everywhere else.
function RowShortcuts({
  busy,
  onOk,
  onProblem,
  onToggleNote,
}: {
  busy: boolean;
  onOk: () => void;
  onProblem: () => void;
  onToggleNote: () => void;
}) {
  useShortcuts([
    { keys: "o", when: "global", handler: () => !busy && onOk() },
    { keys: "p", when: "global", handler: () => !busy && onProblem() },
    { keys: "enter", when: "global", handler: () => !busy && onToggleNote() },
  ]);
  return null;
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
