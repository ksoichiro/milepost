import * as DropdownMenu from "@radix-ui/react-dropdown-menu";
import { Link } from "@tanstack/react-router";
import {
  CalendarClock,
  ChevronDown,
  Flag,
  GitBranch,
  HardDrive,
  ListTodo,
  MessageSquare,
  Search,
  Settings,
  SlidersHorizontal,
  Sparkles,
  SquareTerminal,
  Tag,
} from "lucide-react";
import {
  useAttentionCounts,
  useProjects,
  useTerminalsAvailable,
  useWorkingCounts,
} from "../../api/queries";
import { openPalette } from "../palette/paletteState";
import { openTerminal } from "../terminal/terminalState";
import { AttentionBadge } from "./AttentionBadge";
import { WorkingBadge } from "./WorkingBadge";
import { inboxFirst } from "./inboxFirst";
import { ProjectChip } from "./ProjectChip";
import styles from "./ProjectMenu.module.css";

// The phone replacement for the rail: the same destinations in one menu.
export function ProjectMenu({
  currentPrefix,
  side = "bottom",
  version = null,
}: {
  currentPrefix?: string;
  // "top" when the bar sits at the bottom of the screen, so the menu opens up.
  side?: "top" | "bottom";
  // Kept out of the top bar: on a phone the project name needs that room more.
  version?: string | null;
}) {
  const { data } = useProjects();
  const projects = inboxFirst((data ?? []).filter((project) => project.archived_at === null));
  const attention = useAttentionCounts();
  const terminals = useTerminalsAvailable();
  const here = attention.get(currentPrefix ?? "");
  const working = useWorkingCounts().get(currentPrefix ?? "");
  const current = projects.find((project) => project.prefix === currentPrefix);
  const pendingSuggestions = current?.pending_suggestion_count ?? 0;
  const unreviewedMerged = current?.unreviewed_merged_count ?? 0;
  const mergedReview = current?.merged_review_enabled ?? true;

  return (
    <DropdownMenu.Root>
      <DropdownMenu.Trigger className={styles.trigger} aria-label="Project menu">
        <span className={styles.title}>{current ? current.name : "milepost"}</span>
        <ChevronDown size={16} aria-hidden />
      </DropdownMenu.Trigger>
      <DropdownMenu.Portal>
        <DropdownMenu.Content
          className={styles.content}
          align="start"
          side={side}
          sideOffset={side === "top" ? 8 : 4}
        >
          <DropdownMenu.Label className={styles.label}>Projects</DropdownMenu.Label>
          {projects.map((project) => {
            const needs = attention.get(project.prefix);
            return (
              <DropdownMenu.Item key={project.id} className={styles.item} asChild>
                <Link to="/p/$prefix" params={{ prefix: project.prefix }}>
                  <ProjectChip project={project} className={styles.prefix} />
                  <span className={styles.name}>{project.name}</span>
                  <AttentionBadge
                    count={(needs?.tasks ?? 0) + (needs?.chats ?? 0)}
                    className={styles.attention}
                  />
                  <span className={styles.count}>{project.open_task_count}</span>
                </Link>
              </DropdownMenu.Item>
            );
          })}
          {currentPrefix !== undefined && (
            <>
              <DropdownMenu.Separator className={styles.separator} />
              <DropdownMenu.Item className={styles.item} asChild>
                <Link to="/p/$prefix" params={{ prefix: currentPrefix }}>
                  <ListTodo size={14} aria-hidden />
                  <span className={styles.name}>Tasks</span>
                  <WorkingBadge count={working?.tasks ?? 0} className={styles.working} />
                  <AttentionBadge count={here?.tasks ?? 0} className={styles.attention} />
                </Link>
              </DropdownMenu.Item>
              <DropdownMenu.Item className={styles.item} asChild>
                <Link to="/p/$prefix/milestones" params={{ prefix: currentPrefix }}>
                  <Flag size={14} aria-hidden />
                  Milestones
                </Link>
              </DropdownMenu.Item>
              <DropdownMenu.Item className={styles.item} asChild>
                <Link to="/p/$prefix/labels" params={{ prefix: currentPrefix }}>
                  <Tag size={14} aria-hidden />
                  Labels
                </Link>
              </DropdownMenu.Item>
              <DropdownMenu.Item className={styles.item} asChild>
                <Link to="/p/$prefix/schedules" params={{ prefix: currentPrefix }}>
                  <CalendarClock size={14} aria-hidden />
                  Schedules
                </Link>
              </DropdownMenu.Item>
              <DropdownMenu.Item className={styles.item} asChild>
                <Link to="/p/$prefix/branches" params={{ prefix: currentPrefix }}>
                  <GitBranch size={14} aria-hidden />
                  Branches
                </Link>
              </DropdownMenu.Item>
              {mergedReview && (
                <DropdownMenu.Item className={styles.item} asChild>
                  <Link
                    to="/p/$prefix/branches"
                    params={{ prefix: currentPrefix }}
                    search={{ view: "merged" }}
                  >
                    <GitBranch size={14} aria-hidden />
                    <span className={styles.name}>Merged</span>
                    <AttentionBadge
                      count={unreviewedMerged}
                      label="Unreviewed merges"
                      className={styles.attention}
                    />
                  </Link>
                </DropdownMenu.Item>
              )}
              <DropdownMenu.Item className={styles.item} asChild>
                <Link to="/p/$prefix/ask" params={{ prefix: currentPrefix }}>
                  <MessageSquare size={14} aria-hidden />
                  <span className={styles.name}>Ask</span>
                  <WorkingBadge count={working?.chats ?? 0} className={styles.working} />
                  <AttentionBadge count={here?.chats ?? 0} className={styles.attention} />
                </Link>
              </DropdownMenu.Item>
              <DropdownMenu.Item className={styles.item} asChild>
                <Link to="/p/$prefix/refine" params={{ prefix: currentPrefix }}>
                  <Sparkles size={14} aria-hidden />
                  <span className={styles.name}>Refine</span>
                  <AttentionBadge
                    count={pendingSuggestions}
                    label="Pending suggestions"
                    className={styles.attention}
                  />
                </Link>
              </DropdownMenu.Item>
              <DropdownMenu.Item className={styles.item} asChild>
                <Link to="/p/$prefix/settings" params={{ prefix: currentPrefix }}>
                  <Settings size={14} aria-hidden />
                  Settings
                </Link>
              </DropdownMenu.Item>
              {terminals && (
                <DropdownMenu.Item
                  className={styles.item}
                  onSelect={() => openTerminal({ project: currentPrefix })}
                >
                  <SquareTerminal size={14} aria-hidden /> Terminal
                </DropdownMenu.Item>
              )}
            </>
          )}
          <DropdownMenu.Separator className={styles.separator} />
          <DropdownMenu.Item className={styles.item} onSelect={openPalette}>
            <Search size={14} aria-hidden /> Search
          </DropdownMenu.Item>
          <DropdownMenu.Item className={styles.item} asChild>
            <Link to="/disk">
              <HardDrive size={14} aria-hidden />
              Disk
            </Link>
          </DropdownMenu.Item>
          <DropdownMenu.Item className={styles.item} asChild>
            <Link to="/preferences">
              <SlidersHorizontal size={14} aria-hidden />
              Preferences
            </Link>
          </DropdownMenu.Item>
          {version !== null && (
            <DropdownMenu.Label className={styles.label} data-testid="server-version">
              {version}
            </DropdownMenu.Label>
          )}
        </DropdownMenu.Content>
      </DropdownMenu.Portal>
    </DropdownMenu.Root>
  );
}
