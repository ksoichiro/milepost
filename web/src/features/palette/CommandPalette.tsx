import * as Dialog from "@radix-ui/react-dialog";
import { useNavigate, useParams } from "@tanstack/react-router";
import { useEffect, useState, type KeyboardEvent } from "react";
import { useQueries, useQuery, useQueryClient } from "@tanstack/react-query";
import { DialogContent } from "../../components/DialogContent";
import { useClearAutoStartOverride, useStartAISearch } from "../../api/mutations";
import {
  queryKeys,
  taskQueryOptions,
  useAgentStatus,
  useInbox,
  useProjectChats,
  useSavedFilters,
  useProjects,
  useSearch,
  useSettings,
  useTerminalsAvailable,
} from "../../api/queries";
import { useOnline } from "../../lib/online";
import { ApiError } from "../../api/client";
import { forgetTask, recentTasks } from "../../lib/recentTasks";
import { requestReview } from "../agent/reviewRequest";
import type { Project, SearchHit } from "../../api/types";
import { toast } from "../../components/Toast";
import { getPreferences, setPreferences } from "../../lib/preferences";
import { byRecentActivity } from "../chat/byRecentActivity";
import { NewProjectDialog } from "../shell/NewProjectDialog";
import { AddToInboxSheet } from "./AddToInboxSheet";
import { AutoStartOverrideDialog } from "./AutoStartOverrideDialog";
import { openTerminal } from "../terminal/terminalState";
import { requestCreate } from "../tasks/createRequest";
import styles from "./CommandPalette.module.css";
import { commandsFor, nextTheme, type Command } from "./commands";
import { splitHighlights } from "./highlight";
import {
  closePalette,
  commandPrefix,
  paletteInitialText,
  setShortcutOverlayOpen,
  usePaletteOpen,
} from "./paletteState";
import { TaskId } from "../../components/TaskId";

const typingPauseMs = 150;
const displayIdPattern = /^[A-Za-z][A-Za-z0-9]{1,9}-[1-9][0-9]*$/;

type Item =
  | { kind: "hit"; id: string; hit: SearchHit }
  | { kind: "recent"; id: string; hit: SearchHit }
  | { kind: "command"; id: string; command: Command }
  | { kind: "project"; id: string; project: Project };

function Highlighted({ text }: { text: string }) {
  return splitHighlights(text).map((segment, index) =>
    segment.hit ? <mark key={index}>{segment.text}</mark> : segment.text,
  );
}

function PaletteBody({
  onNewProject,
  onAutoStartOverride,
  onAddToInbox,
}: {
  onNewProject(): void;
  onAutoStartOverride(mode: "on" | "off"): void;
  onAddToInbox(): void;
}) {
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const overrideActive = useSettings().data?.agent_auto_start_status.override != null;
  const clearOverride = useClearAutoStartOverride();
  const { prefix, id: taskId } = useParams({ strict: false });
  const task = useQuery({ ...taskQueryOptions(taskId ?? ""), enabled: taskId !== undefined }).data;
  const online = useOnline();
  const terminals = useTerminalsAvailable();
  const agentStatus = useAgentStatus().data;
  const latestSession = [...(task?.agent_sessions ?? [])].sort((a, b) =>
    b.created_at.localeCompare(a.created_at),
  )[0];
  const canReview =
    online &&
    agentStatus?.available !== false &&
    latestSession !== undefined &&
    latestSession.state !== "finished";
  const projects = (useProjects().data ?? []).filter((project) => project.archived_at === null);
  const hasInbox = useInbox() !== undefined;
  // Sorted as the Ask page's list sorts them, so "most recent" means the same there.
  const chats = byRecentActivity(useProjectChats(prefix ?? "", prefix !== undefined).data ?? []);
  const savedFilters = useSavedFilters().data ?? [];
  const startAISearch = useStartAISearch(prefix ?? "");
  // Read once: the body mounts each time the palette opens.
  const [text, setText] = useState(paletteInitialText);
  const [debounced, setDebounced] = useState("");
  const [active, setActive] = useState(0);
  // Arrow keys count as a choice; until one is pressed, Enter on a display ID
  // means that ID and not whatever hit happens to be first.
  const [moved, setMoved] = useState(false);
  const [pickingProject, setPickingProject] = useState(false);

  useEffect(() => {
    const timer = setTimeout(() => setDebounced(text.trim()), typingPauseMs);
    return () => clearTimeout(timer);
  }, [text]);

  // Read when the palette opens (the body mounts with it). Each entry is
  // fetched so its title and status are current; one the server no longer has
  // is dropped from the history.
  const [recent] = useState(recentTasks);
  const recentQueries = useQueries({
    queries: recent.map((entry) => taskQueryOptions(entry.displayId)),
  });
  const recentHits: SearchHit[] = [];
  recentQueries.forEach((query, index) => {
    if (query.data !== undefined) recentHits.push({ task: query.data, snippet: "" });
    else if (query.error instanceof ApiError && query.error.status === 404) {
      forgetTask(recent[index]?.displayId ?? "");
    }
  });

  const typed = text.trim();
  // Typed text searches tasks only, so a command name does not drown in hits
  // of tasks that mention it. The prefix lists commands only, filtered by the
  // text after it. An empty input browses both.
  const commandMode = !pickingProject && typed.startsWith(commandPrefix);
  const commandText = commandMode ? typed.slice(commandPrefix.length).trim() : "";
  const searching = typed !== "" && !pickingProject && !commandMode;
  const search = useSearch(searching ? debounced : "");
  // Hits belong to the debounced query, so until the search has caught up
  // with the input stale hits are not shown and Enter waits, instead of
  // opening the hit of an earlier query.
  const settling = searching && (typed !== debounced || search.isFetching);
  const hits = !searching || settling ? [] : (search.data ?? []);

  const items: Item[] = [];
  if (pickingProject) {
    const needle = text.trim().toLowerCase();
    for (const project of projects) {
      if (`${project.prefix} ${project.name}`.toLowerCase().includes(needle)) {
        items.push({ kind: "project", id: `project-${project.id}`, project });
      }
    }
  } else {
    if (typed === "") {
      for (const hit of recentHits) {
        items.push({ kind: "recent", id: `recent-${hit.task.id}`, hit });
      }
    }
    for (const hit of hits) items.push({ kind: "hit", id: `hit-${hit.task.id}`, hit });
    const listedCommands = searching
      ? []
      : commandsFor(
          prefix,
          commandText,
          overrideActive,
          chats,
          hasInbox,
          canReview,
          savedFilters,
          projects.find((project) => project.prefix === prefix)?.merged_review_enabled ?? true,
          // Read from the cache, not queried: the updater query polls, and the
          // palette must not start that on every screen. Unknown counts as present.
          queryClient.getQueryData<{ configured: boolean }>(queryKeys.updater)?.configured ?? true,
          terminals,
        );
    for (const command of listedCommands) {
      // Commands of one kind (chats, sections) share an id, so the key needs the
      // varying part too: equal keys make React show the same row twice.
      const id = `${command.id}${command.sessionId === undefined ? "" : `-${command.sessionId}`}${
        command.section === undefined ? "" : `-${command.section}`
      }`;
      const key = command.query === undefined ? id : `${id}-${command.label}`;
      items.push({ kind: "command", id: `command-${key}`, command });
    }
  }
  const current = Math.min(active, Math.max(items.length - 1, 0));

  function go(to: () => Promise<void>) {
    closePalette();
    void to();
  }

  function openList(listPrefix: string) {
    go(() => navigate({ to: "/p/$prefix", params: { prefix: listPrefix } }));
  }

  function openTask(displayId: string, taskPrefix: string) {
    go(() =>
      navigate({ to: "/p/$prefix/tasks/$id", params: { prefix: taskPrefix, id: displayId } }),
    );
  }

  function runCommand(command: Command) {
    if (command.id === "switch-project") {
      setPickingProject(true);
      setText("");
      setActive(0);
    } else if (command.id === "new-project") {
      closePalette();
      onNewProject();
    } else if (command.id === "add-to-inbox") {
      closePalette();
      onAddToInbox();
    } else if (command.id === "toggle-theme") {
      setPreferences({ theme: nextTheme(getPreferences().theme) });
      closePalette();
    } else if (command.id === "shortcuts") {
      closePalette();
      setShortcutOverlayOpen(true);
    } else if (command.id === "auto-start-on" || command.id === "auto-start-off") {
      closePalette();
      onAutoStartOverride(command.id === "auto-start-on" ? "on" : "off");
    } else if (command.id === "auto-start-clear") {
      // Closes at once like the other commands, so a refusal can only be
      // reported by a toast: there is no form left to show it in. A promise
      // catch, because mutate's own onError is skipped once this component
      // unmounts with the palette.
      clearOverride.mutateAsync().catch((error: Error) => toast.error(error.message));
      closePalette();
    } else if (command.id === "disk") {
      go(() => navigate({ to: "/disk" }));
    } else if (command.id === "preferences") {
      go(() => navigate({ to: "/preferences" }));
    } else if (command.id === "preferences-section") {
      go(() => navigate({ to: "/preferences", hash: command.section }));
    } else if (command.id === "help") {
      go(() => navigate({ to: "/help", search: { new: true } }));
    } else if (prefix === undefined) {
      // The remaining commands are scoped and are not offered without a project.
      closePalette();
    } else if (command.id === "terminal") {
      closePalette();
      openTerminal({ project: prefix });
    } else if (command.id === "new-task") {
      requestCreate();
      openList(prefix);
    } else if (command.id === "review" && taskId !== undefined && latestSession !== undefined) {
      requestReview(task?.display_id ?? taskId, latestSession.id);
      go(() =>
        navigate({
          to: "/p/$prefix/tasks/$id",
          params: { prefix, id: taskId },
          search: (prev: Record<string, unknown>) => ({
            ...prev,
            tab: "agent",
            session: latestSession?.id,
            file: undefined,
          }),
          replace: true,
        }),
      );
    } else if (command.id === "ask") {
      go(() => navigate({ to: "/p/$prefix/ask", params: { prefix }, search: { new: true } }));
    } else if (command.id === "suggest-ideas") {
      go(() =>
        navigate({
          to: "/p/$prefix/ask",
          params: { prefix },
          search: { new: true, suggest: true },
        }),
      );
    } else if (command.id === "open-chat" && command.sessionId !== undefined) {
      const sessionId = command.sessionId;
      go(() => navigate({ to: "/p/$prefix/ask/$sessionId", params: { prefix, sessionId } }));
    } else if (command.id === "saved-filter" && command.savedFilterId !== undefined) {
      // A saved AI search runs the AI again. mutateAsync, because the palette
      // unmounts on close and mutate's own onSuccess would be skipped. A
      // failure is toasted by the hook.
      closePalette();
      startAISearch
        .mutateAsync({ text: command.aiText ?? "", saved_filter_id: command.savedFilterId })
        .then((started) =>
          navigate({
            to: "/p/$prefix",
            params: { prefix },
            search: (prev) => ({ ...prev, ai: started.id }),
          }),
        )
        .catch(() => {});
    } else if (command.id === "saved-filter" && command.query !== undefined) {
      const q = command.query;
      go(() =>
        navigate({ to: "/p/$prefix", params: { prefix }, search: (prev) => ({ ...prev, q }) }),
      );
    } else if (command.id === "milestones") {
      go(() => navigate({ to: "/p/$prefix/milestones", params: { prefix } }));
    } else if (command.id === "labels") {
      go(() => navigate({ to: "/p/$prefix/labels", params: { prefix } }));
    } else if (command.id === "branches") {
      go(() => navigate({ to: "/p/$prefix/branches", params: { prefix } }));
    } else if (command.id === "merged") {
      go(() =>
        navigate({ to: "/p/$prefix/branches", params: { prefix }, search: { view: "merged" } }),
      );
    } else if (command.id === "settings") {
      go(() => navigate({ to: "/p/$prefix/settings", params: { prefix } }));
    }
  }

  function activate(item: Item | undefined, listOnly: boolean) {
    if (!item) return;
    if (item.kind === "hit" || item.kind === "recent") {
      if (listOnly) openList(item.hit.task.prefix);
      else openTask(item.hit.task.display_id, item.hit.task.prefix);
    } else if (item.kind === "project") {
      openList(item.project.prefix);
    } else {
      runCommand(item.command);
    }
  }

  function onKeyDown(event: KeyboardEvent<HTMLInputElement>) {
    // A key the drag guard already handled is not handled again.
    if (event.nativeEvent.isComposing || event.defaultPrevented) return;
    const mod = event.metaKey || event.ctrlKey;
    const pressed = event.key;
    if (pressed === "ArrowDown" || pressed === "ArrowUp") {
      const step = pressed === "ArrowDown" ? 1 : -1;
      setActive(Math.min(Math.max(current + step, 0), items.length - 1));
      setMoved(true);
    } else if (pressed === "Enter") {
      const typed = text.trim();
      if (!pickingProject && !moved && !mod && displayIdPattern.test(typed)) {
        const [typedPrefix = "", number = ""] = typed.toUpperCase().split("-");
        openTask(`${typedPrefix}-${number}`, typedPrefix);
      } else if (!settling) {
        activate(items[current], mod);
      }
    } else if (pressed === "Escape") {
      // Handled here so the list's own Escape (close the detail) does not
      // also run for the same press.
      closePalette();
    } else if (mod && event.shiftKey && pressed.toLowerCase() === "k") {
      // The command palette shortcut from inside the palette: the typed text
      // becomes a command search, or the palette closes if it already is one.
      if (commandMode) closePalette();
      else {
        setText(`${commandPrefix}${text.trimStart()}`);
        setActive(0);
        setMoved(false);
      }
    } else if (mod && pressed.toLowerCase() === "k") {
      closePalette();
    } else {
      return;
    }
    event.preventDefault();
  }

  function renderItem(item: Item) {
    if (item.kind === "hit" || item.kind === "recent") {
      const { task, snippet } = item.hit;
      return (
        <>
          <TaskId id={task.display_id} />
          <span className={styles.title}>
            <Highlighted text={snippet === "" ? task.title : snippet} />
          </span>
          <span className={styles.meta}>
            {task.prefix} · {task.status_name}
          </span>
        </>
      );
    }
    if (item.kind === "project") {
      return (
        <>
          <span className={styles.id}>{item.project.prefix}</span>
          <span className={styles.title}>{item.project.name}</span>
        </>
      );
    }
    return <span className={styles.title}>{item.command.label}</span>;
  }

  const firstRecent = items.findIndex((item) => item.kind === "recent");
  const firstCommand = items.findIndex((item) => item.kind === "command");
  return (
    <>
      <input
        className={styles.input}
        role="combobox"
        aria-label="Search tasks and commands"
        aria-expanded
        aria-controls="palette-results"
        aria-activedescendant={items[current] ? `palette-${items[current].id}` : undefined}
        placeholder={
          pickingProject
            ? "Switch to project"
            : `Search tasks, or type ${commandPrefix} for commands`
        }
        autoFocus
        autoComplete="off"
        value={text}
        onChange={(event) => {
          setText(event.target.value);
          setActive(0);
          setMoved(false);
        }}
        onKeyDown={onKeyDown}
      />
      {settling && (
        <div className={styles.group} role="status">
          Searching…
        </div>
      )}
      {searching && !settling && search.isSuccess && hits.length === 0 && (
        <div className={styles.group} role="status">
          No matching tasks. Type {commandPrefix} first to search commands.
        </div>
      )}
      <div id="palette-results" role="listbox" aria-label="Results" className={styles.results}>
        {items.map((item, index) => (
          <div key={item.id}>
            {index === firstRecent && (
              <div className={styles.group} aria-hidden>
                Recent tasks
              </div>
            )}
            {index === firstCommand && (
              <div className={styles.group} aria-hidden>
                Commands
              </div>
            )}
            <div
              id={`palette-${item.id}`}
              role="option"
              aria-selected={index === current}
              data-active={index === current || undefined}
              className={styles.option}
              onMouseMove={() => setActive(index)}
              onClick={() => activate(item, false)}
            >
              {renderItem(item)}
            </div>
          </div>
        ))}
      </div>
    </>
  );
}

export function CommandPalette() {
  const open = usePaletteOpen();
  const [newProjectOpen, setNewProjectOpen] = useState(false);
  const [overrideMode, setOverrideMode] = useState<"on" | "off" | null>(null);
  const [addingToInbox, setAddingToInbox] = useState(false);
  const inbox = useInbox();
  return (
    <>
      <Dialog.Root open={open} onOpenChange={(next) => !next && closePalette()}>
        <Dialog.Portal>
          <Dialog.Overlay className={styles.overlay} />
          <DialogContent className={styles.dialog} aria-describedby={undefined}>
            <Dialog.Title className={styles.visuallyHidden}>Command palette</Dialog.Title>
            <PaletteBody
              onNewProject={() => setNewProjectOpen(true)}
              onAutoStartOverride={setOverrideMode}
              onAddToInbox={() => setAddingToInbox(true)}
            />
          </DialogContent>
        </Dialog.Portal>
      </Dialog.Root>
      <NewProjectDialog open={newProjectOpen} onOpenChange={setNewProjectOpen} />
      <AutoStartOverrideDialog mode={overrideMode} onClose={() => setOverrideMode(null)} />
      {addingToInbox && inbox && (
        <AddToInboxSheet inbox={inbox} onClose={() => setAddingToInbox(false)} />
      )}
    </>
  );
}
