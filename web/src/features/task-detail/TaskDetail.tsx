import { getRouteApi, useNavigate } from "@tanstack/react-router";
import { useEffect, useId, useRef, useState } from "react";
import { useUpdateTask } from "../../api/mutations";
import { useInbox, useLookups, useTask, useTaskChats } from "../../api/queries";
import type { UpdateTaskInput } from "../../api/types";
import { Skeleton } from "../../components/Skeleton";
import { AgentBadge } from "../agent/AgentBadge";
import { AgentTab } from "../agent/AgentTab";
import { FileTab } from "../agent/FileTab";
import type { DetailTab } from "../tasks/search";
import { useUndoableUpdate } from "../tasks/useUndoableUpdate";
import { copyTaskId } from "../../lib/launchText";
import { useAgentStart } from "../agent/useAgentStart";
import { useFinishJobWatch } from "../agent/useFinishJobWatch";
import { usePreferences, setPreferences } from "../../lib/preferences";
import { useShortcuts } from "../../lib/useShortcuts";
import { rememberTask } from "../../lib/recentTasks";
import { useViewport } from "../../lib/useViewport";
import { SortPanel } from "../inbox/SortPanel";
import { Activity } from "./Activity";
import { AskTab } from "./AskTab";
import { askPrompt } from "./askPrompt";
import { Children } from "./Children";
import { CommentBox } from "./CommentBox";
import { Branches } from "./Branches";
import { PullRequests } from "./PullRequests";
import { Related } from "./Related";
import { ScheduleNotice } from "./ScheduleNotice";
import { TaskBody } from "./TaskBody";
import { MoveProjectDialog } from "./MoveProjectDialog";
import { TaskHeader } from "./TaskHeader";
import { TaskSelectors } from "./TaskSelectors";
import styles from "./TaskDetail.module.css";

// The tab lives in the list layout's search so the page can widen its pane.
const tasksRoute = getRouteApi("/p/$prefix/_tasks");

// Nothing tells an open detail that another client or an agent changed its task,
// such as by starting a session on it.
const detailPollMs = 10_000;

export function TaskDetail({ id, prefix }: { id: string; prefix: string }) {
  const navigate = useNavigate();
  const tabId = useId();
  const taskQuery = useTask(id, detailPollMs);
  const lookups = useLookups(prefix);
  const inbox = useInbox();
  const updateUndoable = useUndoableUpdate(prefix);
  // Autosave reports its own failures (see useAutosave).
  const autosaveTask = useUpdateTask(prefix, { quiet: true });
  const task = taskQuery.data;
  const rememberedId = task?.display_id;
  const rememberedPrefix = task?.prefix;
  // Feeds "Recent tasks" in the palette. Keyed on the loaded task, so a task
  // that does not exist is never remembered.
  useEffect(() => {
    if (rememberedId !== undefined && rememberedPrefix !== undefined) {
      rememberTask(rememberedId, rememberedPrefix);
    }
  }, [rememberedId, rememberedPrefix]);
  // The description's autosave flush, for Apply to save a pending edit first.
  const flushBody = useRef<(() => Promise<boolean>) | null>(null);
  const agent = useAgentStart(prefix, task);
  // Keyed like the Agent tab and the finish dialog, whatever case the URL has.
  useFinishJobWatch(task?.display_id ?? "");
  // Shares its query with the Ask tab; the tab label shows a chat that needs you.
  const chats = useTaskChats(prefix, task?.display_id ?? "", task !== undefined);
  const askNeedsYou = (chats.data ?? []).some(
    (chat) => chat.badge === "needs_you" || chat.badge === "your_turn",
  );
  const { tab: requestedTab, session, file } = tasksRoute.useSearch();
  const hasSessions = (task?.agent_sessions ?? []).length > 0;
  // A session started elsewhere arrives with a poll. Once the owner is using
  // the Detail tab, it must not take a half-written comment off the screen.
  const [detailInUse, setDetailInUse] = useState<string | undefined>(undefined);
  const keepDetail = task !== undefined && detailInUse === task.display_id;
  // Without ?tab, a task with an unfinished session opens on Agent: that is
  // where approvals and the next instruction go. The URL is left alone, and
  // an explicit tab=detail (a hand-picked tab, a shared link) wins.
  // A File tab needs a file and the session it is read from; a link that lacks
  // either (or a task whose sessions are gone) falls back to the default.
  const fileOpen = file !== undefined && session !== undefined && hasSessions;
  const tab: DetailTab =
    (requestedTab === "file" && !fileOpen ? undefined : requestedTab) ??
    (task?.agent_state != null && !keepDetail ? "agent" : "detail");

  // The Ask form's starting text when it was opened from a button. It lives
  // here, not in the URL, so a shared or reloaded ?tab=ask shows the plain
  // form; leaving the tab drops it so it is used once.
  const [prefill, setPrefill] = useState<string | undefined>(undefined);
  // Compared with the tab last rendered: the prefill is set a render before
  // the URL moves to the Ask tab, so "not on Ask" alone would drop it too soon.
  const [seenTab, setSeenTab] = useState(tab);
  if (tab !== seenTab) {
    setSeenTab(tab);
    if (tab !== "ask") setPrefill(undefined);
  }

  const [labelsOpen, setLabelsOpen] = useState(false);
  const [moveOpen, setMoveOpen] = useState(false);
  const selectorsShown =
    task !== undefined && !(hasSessions && tab === "agent") && tab !== "file" && tab !== "ask";

  function selectTab(next: DetailTab | undefined) {
    void navigate({
      to: ".",
      // The File tab exists only while a file is open, so leaving it closes it.
      search: (prev: Record<string, unknown>) => ({
        ...prev,
        tab: next,
        ...(next !== "file" && { file: undefined }),
      }),
      replace: true,
      resetScroll: false,
    });
  }

  // A task without sessions has no Agent tab, so a stale ?tab=agent (a shared
  // link, or j/k onto such a task) falls back to Detail and the pane narrows.
  // The tab is dropped rather than set to detail, which would pin it.
  useEffect(() => {
    if (task !== undefined && !hasSessions && requestedTab === "agent") selectTab(undefined);
    // selectTab only closes over navigate.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [task === undefined, hasSessions, requestedTab]);

  // An old ID of a task that moved to another project resolves on the
  // server; the address bar then shows the ID the task has now.
  const currentId = task?.display_id;
  const currentPrefix = task?.prefix;
  useEffect(() => {
    if (currentId === undefined || currentPrefix === undefined) return;
    if (currentId === id.toUpperCase()) return;
    void navigate({
      to: "/p/$prefix/tasks/$id",
      params: { prefix: currentPrefix, id: currentId },
      search: true,
      replace: true,
    });
    // navigate is stable; only a different resolved ID matters.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [currentId, currentPrefix, id]);

  // j/k and Escape come from the list scope, which lets its keys through (see
  // TaskListPage); only the detail's own keys live here. "global" because
  // opening the detail by URL mounts it before the list pushes its scope, so
  // it can sit below the list's and would otherwise never fire.
  const viewport = useViewport();
  const { detailFullscreen } = usePreferences();
  // Below 1024px the detail is already a page of its own.
  const canFullscreen = viewport === "desktop";
  const toggleFullscreen = () => setPreferences({ detailFullscreen: !detailFullscreen });
  useShortcuts([
    { keys: "y", when: "global", handler: () => task && copyTaskId(task) },
    { keys: "f", when: "global", handler: () => canFullscreen && toggleFullscreen() },
    {
      keys: "a",
      when: "global",
      handler: () => hasSessions && selectTab(tab === "agent" ? "detail" : "agent"),
    },
    { keys: "q", when: "global", handler: () => selectTab(tab === "ask" ? "detail" : "ask") },
    {
      keys: "l",
      when: "global",
      // The picker sits with the selectors, which only the Detail tab shows.
      handler: () => selectorsShown && setLabelsOpen(true),
    },
    { keys: "shift+a", when: "global", handler: agent.request },
  ]);

  function openFile(path: string, sessionId: string) {
    void navigate({
      to: ".",
      search: (prev: Record<string, unknown>) => ({
        ...prev,
        tab: "file",
        file: path,
        session: sessionId,
      }),
      replace: true,
      resetScroll: false,
    });
  }

  function ask(objection?: { label: string; reason: string }, question?: string) {
    if (task === undefined) return;
    setPrefill(askPrompt(task, objection, question));
    selectTab("ask");
  }

  if (task === undefined) {
    return (
      <section className={styles.detail} aria-label={`Task ${id}`}>
        {taskQuery.isError ? (
          <p className={styles.message}>Could not load {id}.</p>
        ) : (
          <Skeleton rows={4} />
        )}
      </section>
    );
  }

  const save = (patch: UpdateTaskInput) =>
    autosaveTask.mutateAsync({ id: task.display_id, patch }).then(() => undefined);

  const tabs: DetailTab[] = hasSessions
    ? fileOpen
      ? ["detail", "agent", "file", "ask"]
      : ["detail", "agent", "ask"]
    : ["detail", "ask"];
  const activeTab = tabs.includes(tab) ? tab : "detail";

  return (
    <section
      className={
        (hasSessions && tab === "agent") || tab === "file" || tab === "ask"
          ? `${styles.detail} ${styles.fill}`
          : styles.detail
      }
      aria-label={`Task ${id}`}
      onFocus={() => {
        if (activeTab === "detail") setDetailInUse(task.display_id);
      }}
    >
      <div className={styles.stickyHeader}>
        <TaskHeader
          task={task}
          agentReason={agent.reason}
          onStartAgent={agent.request}
          onSaveTitle={(title) => save({ title })}
          onSaveSummary={(summary) => save({ summary })}
          onMoveProject={() => setMoveOpen(true)}
          fullscreen={detailFullscreen}
          onToggleFullscreen={canFullscreen ? toggleFullscreen : undefined}
          onClose={() =>
            // The list puts its own scroll back (see TaskListPage).
            void navigate({
              to: "/p/$prefix",
              params: { prefix },
              search: true,
              resetScroll: false,
            })
          }
        />
        <div className={styles.tabs} role="tablist" aria-label="Task view">
          {tabs.map((name, index) => (
            <button
              key={name}
              type="button"
              role="tab"
              id={`${tabId}-${name}`}
              aria-controls={`${tabId}-${name}-panel`}
              aria-selected={activeTab === name}
              tabIndex={activeTab === name ? 0 : -1}
              className={styles.tab}
              onClick={() => selectTab(name)}
              onKeyDown={(event) => {
                let next: number;
                switch (event.key) {
                  case "ArrowRight":
                    next = (index + 1) % tabs.length;
                    break;
                  case "ArrowLeft":
                    next = (index + tabs.length - 1) % tabs.length;
                    break;
                  case "Home":
                    next = 0;
                    break;
                  case "End":
                    next = tabs.length - 1;
                    break;
                  default:
                    return;
                }
                event.preventDefault();
                const nextName = tabs[next]!;
                selectTab(nextName);
                document.getElementById(`${tabId}-${nextName}`)?.focus();
              }}
            >
              {name === "detail"
                ? "Detail"
                : name === "agent"
                  ? "Agent"
                  : name === "file"
                    ? "File"
                    : "Ask"}
              {name === "ask" && askNeedsYou && <AgentBadge state="needs_you" />}
            </button>
          ))}
        </div>
        {activeTab === "detail" && lookups.isPending && <Skeleton rows={1} />}
        {activeTab === "detail" && !lookups.isPending && (
          <TaskSelectors
            task={task}
            lookups={{
              statuses: lookups.statuses ?? [],
              types: lookups.types ?? [],
              milestones: lookups.milestones ?? [],
            }}
            labels={lookups.labels ?? []}
            labelsOpen={labelsOpen}
            onLabelsOpenChange={setLabelsOpen}
            onPatch={(patch) => updateUndoable(task, patch)}
          />
        )}
      </div>
      <div
        id={`${tabId}-${activeTab}-panel`}
        role="tabpanel"
        aria-labelledby={`${tabId}-${activeTab}`}
        className={activeTab === "detail" ? styles.detailPanel : styles.fillPanel}
      >
        {hasSessions && tab === "agent" ? (
          <AgentTab
            taskId={task.display_id}
            prefix={prefix}
            requested={session}
            onOpenFile={openFile}
          />
        ) : tab === "file" && fileOpen ? (
          <FileTab
            key={`${session}:${file}`}
            sessionId={session}
            path={file}
            onClose={() => selectTab("agent")}
            changes={{ prefix, taskId: task.display_id, sessionId: session }}
          />
        ) : tab === "ask" ? (
          <AskTab
            key={prefill ?? ""}
            prefix={prefix}
            task={task}
            requested={session}
            prompt={prefill}
          />
        ) : (
          <>
            <ScheduleNotice task={task} />
            <TaskBody
              task={task}
              onSave={(body) => save(body === "" ? { clear_body: true } : { body })}
              onSaveImages={(imageIds) => save({ image_ids: imageIds })}
              onAsk={(question) => ask(undefined, question)}
              flushRef={flushBody}
            />
            <Children task={task} />
            <Related task={task} />
            <PullRequests task={task} />
            <Branches task={task} />
            {inbox !== undefined && inbox.prefix === task.prefix && (
              <SortPanel inbox={inbox.prefix} task={task} />
            )}
            <section className={styles.activity} aria-label="Activity">
              <h3 className={styles.heading}>Activity</h3>
              <Activity
                comments={task.comments ?? []}
                activity={task.activity ?? []}
                refinements={task.refinements ?? []}
                task={task}
                onAsk={ask}
                beforeApply={() => flushBody.current?.() ?? Promise.resolve(true)}
              />
              <CommentBox id={task.display_id} />
            </section>
          </>
        )}
      </div>
      {agent.dialog}
      {moveOpen && <MoveProjectDialog task={task} open onOpenChange={setMoveOpen} />}
    </section>
  );
}
