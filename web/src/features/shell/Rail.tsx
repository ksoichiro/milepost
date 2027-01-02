import * as DropdownMenu from "@radix-ui/react-dropdown-menu";
import * as Tooltip from "@radix-ui/react-tooltip";
import { Link, useLocation } from "@tanstack/react-router";
import {
  CalendarClock,
  ChevronsUpDown,
  Flag,
  FolderOpen,
  GitBranch,
  GitMerge,
  Info,
  ListTodo,
  MessageSquare,
  PanelLeftClose,
  PanelLeftOpen,
  Sparkles,
  Search,
  SquareTerminal,
  Settings,
  SlidersHorizontal,
  HardDrive,
  Tag,
} from "lucide-react";
import {
  createContext,
  Fragment,
  useContext,
  useRef,
  type ReactElement,
  type RefObject,
} from "react";
import {
  useAttentionCounts,
  useProjects,
  useTerminalsAvailable,
  useWorkingCounts,
} from "../../api/queries";
import { InstanceBadge } from "../../components/InstanceBadge";
import { OfflineBadge } from "../../components/OfflineBadge";
import { instanceLabel } from "../../lib/base";
import { QueueBadge } from "../../offline/QueueBadge";
import { openPalette } from "../palette/paletteState";
import { RefineIndicator } from "../refine/RefineIndicator";
import { WaitingSessionsIndicator } from "../agent/WaitingSessionsIndicator";
import { WorkingAgentsIndicator } from "../agent/WorkingAgentsIndicator";
import { openTerminal } from "../terminal/terminalState";
import { UsageButton } from "../usage/UsageButton";
import { AttentionBadge } from "./AttentionBadge";
import { WorkingBadge } from "./WorkingBadge";
import { HistoryNav } from "./HistoryNav";
import { inboxFirst } from "./inboxFirst";
import { ProjectChip } from "./ProjectChip";
import { attentionLabel, projectRowLabel, sessionsLabel } from "./attentionLabel";
import styles from "./Rail.module.css";

type Section =
  "tasks" | "milestones" | "labels" | "schedules" | "branches" | "ask" | "refine" | "settings";

// The detail route lives under the list (/p/MOD/tasks/MOD-1), so anything
// that is not milestones, labels, schedules, branches, ask, refine or settings belongs to Tasks. A chat
// (/p/MOD/ask/<id>) belongs to Ask.
// A long project menu opens on the current project: focusing it scrolls it
// into view and starts the arrow keys from there. It waits a frame, until the
// menu is mounted, has its height and has taken the focus itself.
function focusCurrent(menu: RefObject<HTMLDivElement | null>) {
  requestAnimationFrame(() => {
    const current = menu.current?.querySelector<HTMLElement>('[aria-current="page"]');
    if (!current) return;
    current.focus({ preventScroll: true });
    current.scrollIntoView?.({ block: "nearest" });
  });
}

// Null outside a project (Preferences), where the rail shows the project
// opened last but none of its sections is the current page.
function sectionOf(pathname: string): Section | null {
  const parts = pathname.split("/");
  if (parts[1] !== "p") return null;
  const segment = parts[3];
  return segment === "milestones" ||
    segment === "labels" ||
    segment === "schedules" ||
    segment === "branches" ||
    segment === "ask" ||
    segment === "refine" ||
    segment === "settings"
    ? segment
    : "tasks";
}

// True while the rail shows its labels. The tooltip is portaled out of the
// rail, so it learns this from context and Rail.module.css hides it on wide
// screens only when the labels are visible.
const FullRailContext = createContext(true);

// Labels are visible on a full rail; on the icon rail (768px to 1023px, or a
// wide screen with the rail collapsed) the tooltip carries the label.
// `extra` keeps the tooltip on a full rail too, for a label that says more than
// the visible text does (the counts kept out of a project row's badge).
function RailTip({
  label,
  extra = false,
  children,
}: {
  label: string;
  extra?: boolean;
  children: ReactElement;
}) {
  const full = useContext(FullRailContext);
  return (
    <Tooltip.Root>
      <Tooltip.Trigger asChild>{children}</Tooltip.Trigger>
      <Tooltip.Portal>
        <Tooltip.Content
          side="right"
          sideOffset={6}
          className={styles.tooltip}
          data-full-rail={(full && !extra) || undefined}
        >
          {label}
        </Tooltip.Content>
      </Tooltip.Portal>
    </Tooltip.Root>
  );
}

export function Rail({
  currentPrefix,
  version = null,
  collapsed = false,
  onToggle,
}: {
  currentPrefix?: string;
  version?: string | null;
  // Wide screens only: the rail narrows to icons instead of leaving. Narrower
  // screens are always the icon rail and get no toggle.
  collapsed?: boolean;
  onToggle?: () => void;
}) {
  const { data } = useProjects();
  const projects = inboxFirst((data ?? []).filter((project) => project.archived_at === null));
  const attention = useAttentionCounts();
  const terminals = useTerminalsAvailable();
  const here = attention.get(currentPrefix ?? "");
  const taskAttention = here?.tasks ?? 0;
  const chatAttention = here?.chats ?? 0;
  const workingHere = useWorkingCounts().get(currentPrefix ?? "");
  const taskWorking = workingHere?.tasks ?? 0;
  const chatWorking = workingHere?.chats ?? 0;
  const currentProject = projects.find((project) => project.prefix === currentPrefix);
  const pendingSuggestions = currentProject?.pending_suggestion_count ?? 0;
  const unreviewedMerged = currentProject?.unreviewed_merged_count ?? 0;
  const mergedReview = currentProject?.merged_review_enabled ?? true;
  const { pathname, search } = useLocation();
  // With Merged review off a ?view=merged URL shows the branch list, so the
  // Branches item stays the current one.
  const merged =
    mergedReview &&
    sectionOf(pathname) === "branches" &&
    "view" in search &&
    search.view === "merged";
  const section = sectionOf(pathname);
  const projectMenu = useRef<HTMLDivElement>(null);
  // The current project's own sessions show on Tasks and Ask, so the switcher
  // counts the others. Without a current project it counts them all.
  let otherNeeds = 0;
  for (const project of projects) {
    if (project.prefix === currentPrefix) continue;
    const needs = attention.get(project.prefix);
    otherNeeds += (needs?.tasks ?? 0) + (needs?.chats ?? 0);
  }
  const needsLabel = currentProject ? "Needs you in other projects" : "Needs you";
  const switcherLabel = currentProject ? `Project: ${currentProject.name}` : "Projects";
  const current = (name: Section) => (section === name ? "page" : undefined);

  return (
    <Tooltip.Provider delayDuration={300}>
      <FullRailContext.Provider value={!collapsed}>
        <aside className={styles.rail} data-collapsed={collapsed || undefined}>
          <div className={styles.brand}>
            <HistoryNav className={styles.history} buttonClassName={styles.hide} />
            {onToggle && (
              <button
                type="button"
                className={styles.hide}
                aria-label={collapsed ? "Show sidebar" : "Hide sidebar"}
                title={collapsed ? "Show sidebar (⌘B)" : "Hide sidebar (⌘B)"}
                onClick={onToggle}
              >
                {collapsed ? (
                  <PanelLeftOpen size={16} aria-hidden />
                ) : (
                  <PanelLeftClose size={16} aria-hidden />
                )}
              </button>
            )}
          </div>

          <div className={styles.badges}>
            <InstanceBadge label={instanceLabel} />
            <OfflineBadge />
            <QueueBadge />
          </div>

          <nav aria-label="Projects" className={`${styles.group} ${styles.project}`}>
            <DropdownMenu.Root onOpenChange={(open) => open && focusCurrent(projectMenu)}>
              <RailTip label={attentionLabel(switcherLabel, otherNeeds, needsLabel)}>
                <DropdownMenu.Trigger
                  className={`${styles.item} ${styles.switcher}`}
                  aria-label={switcherLabel}
                >
                  {currentProject ? (
                    <ProjectChip project={currentProject} className={styles.prefix} />
                  ) : (
                    <FolderOpen size={16} aria-hidden className={styles.icon} />
                  )}
                  <span className={styles.label}>{currentProject?.name ?? "Projects"}</span>
                  <AttentionBadge
                    count={otherNeeds}
                    label={needsLabel}
                    className={styles.attention}
                  />
                  <ChevronsUpDown size={14} aria-hidden className={styles.chevron} />
                </DropdownMenu.Trigger>
              </RailTip>
              <DropdownMenu.Portal>
                <DropdownMenu.Content
                  className={styles.menu}
                  align="start"
                  side="bottom"
                  sideOffset={4}
                  collisionPadding={8}
                  ref={projectMenu}
                >
                  {projects.map((project) => {
                    const needs = attention.get(project.prefix);
                    const needsCount = (needs?.tasks ?? 0) + (needs?.chats ?? 0);
                    const here = project.prefix === currentPrefix;
                    const row = (
                      <DropdownMenu.Item className={styles.menuItem} asChild>
                        <Link
                          to="/p/$prefix"
                          params={{ prefix: project.prefix }}
                          aria-current={here ? "page" : undefined}
                        >
                          <ProjectChip project={project} className={styles.prefix} />
                          <span className={styles.menuName}>{project.name}</span>
                          <AttentionBadge count={needsCount} className={styles.menuAttention} />
                          <span className={styles.menuCount} data-testid="open-count">
                            {project.open_task_count}
                          </span>
                        </Link>
                      </DropdownMenu.Item>
                    );
                    // The name and counts are visible in the menu, so only a row
                    // with counts kept out of its badge needs the tooltip.
                    return project.unreviewed_merged_count + project.pending_suggestion_count >
                      0 ? (
                      <RailTip
                        key={project.id}
                        extra
                        label={projectRowLabel(
                          `${project.name} (${project.open_task_count} open)`,
                          needsCount,
                          project.unreviewed_merged_count,
                          project.pending_suggestion_count,
                        )}
                      >
                        {row}
                      </RailTip>
                    ) : (
                      <Fragment key={project.id}>{row}</Fragment>
                    );
                  })}
                </DropdownMenu.Content>
              </DropdownMenu.Portal>
            </DropdownMenu.Root>
            {currentProject && terminals && (
              <RailTip label={`Terminal in ${currentProject.name}`} extra>
                <button
                  type="button"
                  className={styles.terminal}
                  aria-label="Terminal"
                  onClick={() => openTerminal({ project: currentProject.prefix })}
                >
                  <SquareTerminal size={16} aria-hidden />
                </button>
              </RailTip>
            )}
          </nav>

          {currentPrefix !== undefined && (
            <nav aria-label="Project sections" className={styles.group}>
              <ul className={styles.list}>
                <li>
                  <RailTip label={sessionsLabel("Tasks", taskAttention, taskWorking)}>
                    <Link
                      to="/p/$prefix"
                      params={{ prefix: currentPrefix }}
                      activeOptions={{ exact: true, includeSearch: false }}
                      className={styles.item}
                      aria-current={current("tasks")}
                    >
                      <ListTodo size={16} aria-hidden className={styles.icon} />
                      <span className={styles.label}>Tasks</span>
                      <WorkingBadge count={taskWorking} className={styles.working} />
                      <AttentionBadge count={taskAttention} className={styles.attention} />
                    </Link>
                  </RailTip>
                </li>
                <li>
                  <RailTip label="Milestones">
                    <Link
                      to="/p/$prefix/milestones"
                      params={{ prefix: currentPrefix }}
                      className={styles.item}
                      aria-current={current("milestones")}
                    >
                      <Flag size={16} aria-hidden className={styles.icon} />
                      <span className={styles.label}>Milestones</span>
                    </Link>
                  </RailTip>
                </li>
                <li>
                  <RailTip label="Labels">
                    <Link
                      to="/p/$prefix/labels"
                      params={{ prefix: currentPrefix }}
                      className={styles.item}
                      aria-current={current("labels")}
                    >
                      <Tag size={16} aria-hidden className={styles.icon} />
                      <span className={styles.label}>Labels</span>
                    </Link>
                  </RailTip>
                </li>
                <li>
                  <RailTip label="Schedules">
                    <Link
                      to="/p/$prefix/schedules"
                      params={{ prefix: currentPrefix }}
                      className={styles.item}
                      aria-current={current("schedules")}
                    >
                      <CalendarClock size={16} aria-hidden className={styles.icon} />
                      <span className={styles.label}>Schedules</span>
                    </Link>
                  </RailTip>
                </li>
                <li>
                  <RailTip label="Branches">
                    <Link
                      to="/p/$prefix/branches"
                      params={{ prefix: currentPrefix }}
                      className={styles.item}
                      activeOptions={{ exact: true, includeSearch: true }}
                      aria-current={merged ? undefined : current("branches")}
                    >
                      <GitBranch size={16} aria-hidden className={styles.icon} />
                      <span className={styles.label}>Branches</span>
                    </Link>
                  </RailTip>
                </li>
                {mergedReview && (
                  <li>
                    <RailTip label={attentionLabel("Merged", unreviewedMerged, "Unreviewed")}>
                      <Link
                        to="/p/$prefix/branches"
                        params={{ prefix: currentPrefix }}
                        search={{ view: "merged" }}
                        className={styles.item}
                      >
                        <GitMerge size={16} aria-hidden className={styles.icon} />
                        <span className={styles.label}>Merged</span>
                        <AttentionBadge
                          count={unreviewedMerged}
                          label="Unreviewed merges"
                          className={styles.attention}
                        />
                      </Link>
                    </RailTip>
                  </li>
                )}
                <li>
                  <RailTip label={sessionsLabel("Ask", chatAttention, chatWorking)}>
                    <Link
                      to="/p/$prefix/ask"
                      params={{ prefix: currentPrefix }}
                      className={styles.item}
                      aria-current={current("ask")}
                    >
                      <MessageSquare size={16} aria-hidden className={styles.icon} />
                      <span className={styles.label}>Ask</span>
                      <WorkingBadge count={chatWorking} className={styles.working} />
                      <AttentionBadge count={chatAttention} className={styles.attention} />
                    </Link>
                  </RailTip>
                </li>
                <li>
                  <RailTip label={attentionLabel("Refine", pendingSuggestions, "Pending")}>
                    <Link
                      to="/p/$prefix/refine"
                      params={{ prefix: currentPrefix }}
                      className={styles.item}
                      aria-current={current("refine")}
                    >
                      <Sparkles size={16} aria-hidden className={styles.icon} />
                      <span className={styles.label}>Refine</span>
                      <AttentionBadge
                        count={pendingSuggestions}
                        label="Pending suggestions"
                        className={styles.attention}
                      />
                    </Link>
                  </RailTip>
                </li>
                <li>
                  <RailTip label="Settings">
                    <Link
                      to="/p/$prefix/settings"
                      params={{ prefix: currentPrefix }}
                      className={styles.item}
                      aria-current={current("settings")}
                    >
                      <Settings size={16} aria-hidden className={styles.icon} />
                      <span className={styles.label}>Settings</span>
                    </Link>
                  </RailTip>
                </li>
              </ul>
            </nav>
          )}

          <div className={styles.footer}>
            <div className={styles.indicators}>
              <WaitingSessionsIndicator variant="rail" />
              <WorkingAgentsIndicator variant="rail" />
              <RefineIndicator variant="rail" />
            </div>
            <UsageButton className={`${styles.item} ${styles.usage}`} align="start" side="right">
              <span className={styles.label}>Usage</span>
            </UsageButton>
            <RailTip label="Search (⌘K)">
              <button type="button" className={styles.item} onClick={openPalette}>
                <Search size={16} aria-hidden className={styles.icon} />
                <span className={styles.label}>Search</span>
                <kbd className={styles.kbd}>⌘K</kbd>
              </button>
            </RailTip>
            <RailTip label="Disk">
              <Link to="/disk" className={styles.item}>
                <HardDrive size={16} aria-hidden className={styles.icon} />
                <span className={styles.label}>Disk</span>
              </Link>
            </RailTip>
            <RailTip label="Preferences">
              <Link to="/preferences" className={styles.item}>
                <SlidersHorizontal size={16} aria-hidden className={styles.icon} />
                <span className={styles.label}>Preferences</span>
              </Link>
            </RailTip>
            {version !== null && (
              <>
                <div className={styles.version} data-testid="server-version">
                  {version}
                </div>
                <RailTip label={`Server version ${version}`}>
                  <button
                    type="button"
                    className={styles.versionButton}
                    aria-label="Show server version"
                  >
                    <Info size={16} aria-hidden />
                  </button>
                </RailTip>
              </>
            )}
          </div>
        </aside>
      </FullRailContext.Provider>
    </Tooltip.Provider>
  );
}
