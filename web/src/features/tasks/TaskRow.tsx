import { Check, Clock, GripVertical, Sparkles, TriangleAlert } from "lucide-react";
import type { KeyboardEvent, ReactNode } from "react";
import type { StatusCategory, Task } from "../../api/types";
import type { Side } from "../../components/dnd/side";
import { AgentBadge } from "../agent/AgentBadge";
import { LabelChip } from "../labels/LabelChip";
import { formatResumeTime } from "../../lib/resumeTime";
import { checkMark, prWords } from "../pull-requests/prStatus";
import { PRStatusIcon } from "../pull-requests/PRStatusIcon";
import prStyles from "../pull-requests/PRStatus.module.css";
import { relativeTime } from "../../lib/relativeTime";
import { useViewport } from "../../lib/useViewport";
import { FieldPopover, type PopoverField, type PopoverLookups } from "./FieldPopover";
import { isFinished } from "./grouping";
import { InlineTitle } from "./InlineTitle";
import { bodyLength, richness } from "./richness";
import styles from "./TaskRow.module.css";
import { TaskId } from "../../components/TaskId";

export function RichnessBar({ body }: { body: string | null | undefined }) {
  const level = richness(body);
  const length = bodyLength(body);
  return (
    <span
      className={styles.richness}
      data-level={level}
      title={`${length} characters`}
      aria-label={`Body ${length} characters`}
    >
      {[1, 2, 3].map((segment) => (
        <span key={segment} className={styles.segment} data-lit={segment <= level || undefined} />
      ))}
    </span>
  );
}

// The look follows the fixed category, never the status name, so renamed or
// added statuses keep their meaning.
export function StatusDot({ name, category }: { name: string; category: StatusCategory }) {
  return (
    <span className={styles.dot} data-category={category} title={name} aria-label={name}>
      {/* Finished work is not just dimmed: the disc carries a check. */}
      {category === "done" && <Check size={9} strokeWidth={3.5} aria-hidden="true" />}
    </span>
  );
}

const MAX_PR_BADGES = 3;

export type RowEdit = PopoverField | "title";

// What dnd-kit hands out for a draggable element. The row only spreads it, so
// it stays unaware of the library.
export type DragHandle = {
  // Drop target, and also the drag source when gripRef is absent.
  ref: (el: HTMLElement | null) => void;
  listeners: Record<string, unknown> | undefined;
  // Present on a coarse pointer: the grip is the drag source.
  gripRef?: (el: HTMLElement | null) => void;
};

type Props = {
  task: Task;
  // A refine run in flight on this task, if any.
  refine?: "running" | "waiting" | undefined;
  selected: boolean;
  focusable: boolean;
  editing: RowEdit | null;
  lookups: PopoverLookups;
  onSelect(id: string): void;
  onOpen(id: string): void;
  onEdit(id: string, edit: RowEdit | null): void;
  onPick(task: Task, field: PopoverField, value: string | null): void;
  onRename(task: Task, title: string): void;
  // Ticked for a bulk edit. Without onCheck the row has no checkbox.
  checked?: boolean;
  // Shown on every row once one is ticked, else only on hover (always on a
  // touch screen, which has no hover).
  checkVisible?: boolean;
  onCheck?(id: string, range: boolean): void;
  dragHandle?: DragHandle;
  dragging?: boolean;
  dropSide?: Side | null;
  // Controls a list adds to the row, such as the inbox's sort state.
  extra?: ReactNode;
};

function ResumeTime({ at }: { at: string }) {
  const date = new Date(at);
  return (
    <span className={styles.resumeTime} title={date.toLocaleString()}>
      ⏱ {formatResumeTime(date, new Date())}
    </span>
  );
}

export function TaskRow({
  task,
  refine,
  selected,
  focusable,
  editing,
  lookups,
  onSelect,
  onOpen,
  onEdit,
  onPick,
  onRename,
  checked = false,
  checkVisible = false,
  onCheck,
  dragHandle,
  dragging,
  dropSide,
  extra,
}: Props) {
  // Phones get two lines per row; the markup is the same and CSS reorders it.
  const stacked = useViewport() === "phone";

  function onKeyDown(event: KeyboardEvent<HTMLDivElement>) {
    // Enter inside the title input or on a chip belongs to that control.
    if (event.target !== event.currentTarget) return;
    if (event.key === "Enter") {
      event.preventDefault();
      onOpen(task.id);
    }
  }

  // A chip is both the anchor of its popover and the click target that opens
  // it. The click must not also select and navigate through the row.
  function chip(field: PopoverField, content: ReactNode, className: string, label: string) {
    return (
      <FieldPopover
        field={field}
        task={task}
        lookups={lookups}
        open={editing === field}
        onOpenChange={(open) => onEdit(task.id, open ? field : null)}
        onPick={(value) => onPick(task, field, value)}
      >
        <button
          type="button"
          className={className}
          aria-label={label}
          tabIndex={-1}
          onClick={(event) => {
            event.stopPropagation();
            onEdit(task.id, editing === field ? null : field);
          }}
          onDoubleClick={(event) => event.stopPropagation()}
        >
          {content}
        </button>
      </FieldPopover>
    );
  }

  // The badges are flex: none, so an unbounded list squeezes the title to
  // nothing. The server sends them oldest first; keep the newest.
  const prBadges = task.pr_badges ?? [];
  const hiddenPRs = prBadges.slice(0, Math.max(0, prBadges.length - MAX_PR_BADGES));
  const shownPRs = prBadges.slice(hiddenPRs.length);

  const listeners = editing === null ? dragHandle?.listeners : undefined;
  const gripRef = dragHandle?.gripRef;

  return (
    <div
      // Pointer-only drag: dnd-kit's attributes (role=button, aria-pressed,
      // keyboard instructions) would break the listbox option semantics, so
      // only the listeners are spread. While the title is edited they are
      // left off so selecting text in the input does not start a drag.
      {...(gripRef ? undefined : listeners)}
      ref={dragHandle?.ref}
      role="option"
      aria-selected={selected}
      tabIndex={focusable ? 0 : -1}
      className={styles.row}
      data-task-id={task.id}
      data-finished={isFinished(task) || undefined}
      // Only the urgent priorities get a stripe, so the list stays calm.
      data-stripe={
        task.priority === "P0" || task.priority === "P1" || task.priority === "P2"
          ? task.priority
          : undefined
      }
      data-layout={stacked ? "stacked" : undefined}
      data-draggable={dragHandle ? "true" : undefined}
      data-dragging={dragging || undefined}
      data-drop-side={dropSide ?? undefined}
      data-checked={checked || undefined}
      onClick={(event) => {
        // Shift+click extends the checked rows instead of opening the row.
        if (event.shiftKey && onCheck) onCheck(task.id, true);
        else onSelect(task.id);
      }}
      onDoubleClick={() => onOpen(task.id)}
      onKeyDown={onKeyDown}
    >
      <TaskId id={task.display_id} className={styles.id} />
      {onCheck && (
        // After the ID in the markup so the ID stays the row's first child;
        // CSS puts the box first.
        <input
          type="checkbox"
          className={styles.check}
          data-visible={checkVisible || undefined}
          aria-label={`Select ${task.display_id}`}
          checked={checked}
          // The click handler toggles, so the row's click and drag do not.
          onChange={() => {}}
          onClick={(event) => {
            event.stopPropagation();
            onCheck(task.id, event.shiftKey);
          }}
          onDoubleClick={(event) => event.stopPropagation()}
          onPointerDown={(event) => event.stopPropagation()}
        />
      )}
      {gripRef && (
        // After the ID in the markup so the ID stays the row's first child;
        // CSS puts the grip first. A tap on it must not reach the row, which
        // opens the detail on a phone.
        <span
          ref={gripRef}
          className={styles.grip}
          aria-hidden="true"
          {...listeners}
          data-drag-handle="true"
          onClick={(event) => event.stopPropagation()}
          onDoubleClick={(event) => event.stopPropagation()}
          // A long press would open the browser's menu.
          onContextMenu={(event) => event.preventDefault()}
        >
          <GripVertical size={16} aria-hidden="true" />
        </span>
      )}
      <RichnessBar body={task.body} />
      {chip(
        "status",
        <StatusDot name={task.status_name} category={task.status_category} />,
        styles.dotButton ?? "",
        `Status ${task.status_name}`,
      )}
      <InlineTitle
        title={task.title}
        editing={editing === "title"}
        {...{ className: editing === "title" ? styles.titleInput : styles.title }}
        onStart={() => onEdit(task.id, "title")}
        onSave={(title) => {
          onEdit(task.id, null);
          onRename(task, title);
        }}
        onCancel={() => onEdit(task.id, null)}
      />
      {(task.labels ?? []).length > 0 && (
        <span className={styles.labels}>
          {(task.labels ?? []).map((label) => (
            <LabelChip key={label.id} prefix={task.prefix} label={label} />
          ))}
        </span>
      )}
      {task.refine_pending ? (
        <span
          className={styles.refinePending}
          title="Refine waiting for review"
          aria-label="Refine waiting for review"
          role="img"
        >
          <Sparkles size={14} aria-hidden="true" />
        </span>
      ) : // The pending marker wins over running: refine_pending is one boolean
      // for both a proposal waiting for Apply and an applied result
      // waiting for review, and either is what the owner has to act on.
      // A run in flight (or the next one queued) beats the failure mark: the
      // retry is already under way, so the old failure is no longer what
      // the owner can act on. The server clears refine_failed once the
      // retry's row exists, this only covers the moments before the refetch.
      refine === undefined ? (
        task.refine_failed && (
          <span
            className={styles.refineFailed}
            title="Refine failed"
            aria-label="Refine failed"
            role="img"
          >
            <TriangleAlert size={14} aria-hidden="true" />
          </span>
        )
      ) : (
        <span
          className={styles.refinePending}
          data-refine={refine}
          title={`Refine ${refine}`}
          aria-label={`Refine ${refine}`}
          role="img"
        >
          {refine === "running" ? (
            <Sparkles size={14} aria-hidden="true" />
          ) : (
            <Clock size={14} aria-hidden="true" />
          )}
        </span>
      )}
      {extra}
      {task.agent_state != null && (
        <span className={styles.agentBadge}>
          <AgentBadge state={task.agent_state} variant="icon" />
          {task.agent_resume_at != null && <ResumeTime at={task.agent_resume_at} />}
        </span>
      )}
      {hiddenPRs.length > 0 && (
        <span
          className={styles.prMore}
          title={`Hidden pull requests: ${hiddenPRs.map((pr) => `#${pr.number}`).join(", ")}`}
        >
          +{hiddenPRs.length}
        </span>
      )}
      {shownPRs.map((pr) => {
        const mark = checkMark(pr);
        const words = prWords(pr, { glyphs: false });
        // The row has no room for the time, so the title carries it: a status
        // past its watch must still say how old it is.
        const checked = pr.checked_at ? ` · checked ${relativeTime(pr.checked_at)}` : "";
        return (
          <a
            key={pr.url}
            className={styles.prBadge}
            href={pr.url}
            target="_blank"
            rel="noreferrer"
            title={words === "" ? `#${pr.number}` : `#${pr.number} ${words}${checked}`}
            // Opening the pull request must not also select or open the task.
            onClick={(event) => event.stopPropagation()}
            onDoubleClick={(event) => event.stopPropagation()}
          >
            <PRStatusIcon pr={pr} size={13} />#{pr.number}
            {mark !== null && (
              <span className={prStyles.mark} data-mark={mark}>
                {mark}
              </span>
            )}
          </a>
        );
      })}
      {task.parent_display_id !== null && (
        <span className={styles.parent} title={`Parent ${task.parent_display_id}`}>
          {task.parent_display_id}
        </span>
      )}
      {chip(
        "priority",
        task.priority ?? "·",
        styles.priority ?? "",
        `Priority ${task.priority ?? "none"}`,
      )}
      {chip("type", task.type_name, styles.chip ?? "", `Type ${task.type_name}`)}
      {chip(
        "milestone",
        task.milestone_name ?? "·",
        task.milestone_name === null ? (styles.milestoneEmpty ?? "") : (styles.chip ?? ""),
        `Milestone ${task.milestone_name ?? "none"}`,
      )}
    </div>
  );
}
