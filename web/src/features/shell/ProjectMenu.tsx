import * as DropdownMenu from "@radix-ui/react-dropdown-menu";
import { Link } from "@tanstack/react-router";
import { ChevronDown, Search } from "lucide-react";
import { useProjects } from "../../api/queries";
import { openPalette } from "../palette/paletteState";
import styles from "./ProjectMenu.module.css";

// The phone replacement for the rail: the same destinations in one menu.
export function ProjectMenu({ currentPrefix }: { currentPrefix?: string }) {
  const { data } = useProjects();
  const projects = (data ?? []).filter((project) => project.archived_at === null);
  const current = projects.find((project) => project.prefix === currentPrefix);

  return (
    <DropdownMenu.Root>
      <DropdownMenu.Trigger className={styles.trigger} aria-label="Project menu">
        <span className={styles.title}>{current ? current.name : "fuda"}</span>
        <ChevronDown size={16} aria-hidden />
      </DropdownMenu.Trigger>
      <DropdownMenu.Portal>
        <DropdownMenu.Content className={styles.content} align="start" sideOffset={4}>
          <DropdownMenu.Label className={styles.label}>Projects</DropdownMenu.Label>
          {projects.map((project) => (
            <DropdownMenu.Item key={project.id} className={styles.item} asChild>
              <Link to="/p/$prefix" params={{ prefix: project.prefix }}>
                <span className={styles.prefix}>{project.prefix}</span>
                <span className={styles.name}>{project.name}</span>
                <span className={styles.count}>{project.open_task_count}</span>
              </Link>
            </DropdownMenu.Item>
          ))}
          {currentPrefix !== undefined && (
            <>
              <DropdownMenu.Separator className={styles.separator} />
              <DropdownMenu.Item className={styles.item} asChild>
                <Link to="/p/$prefix" params={{ prefix: currentPrefix }}>
                  Tasks
                </Link>
              </DropdownMenu.Item>
              <DropdownMenu.Item className={styles.item} asChild>
                <Link to="/p/$prefix/milestones" params={{ prefix: currentPrefix }}>
                  Milestones
                </Link>
              </DropdownMenu.Item>
              <DropdownMenu.Item className={styles.item} asChild>
                <Link to="/p/$prefix/labels" params={{ prefix: currentPrefix }}>
                  Labels
                </Link>
              </DropdownMenu.Item>
              <DropdownMenu.Item className={styles.item} asChild>
                <Link to="/p/$prefix/ask" params={{ prefix: currentPrefix }}>
                  Ask
                </Link>
              </DropdownMenu.Item>
              <DropdownMenu.Item className={styles.item} asChild>
                <Link to="/p/$prefix/settings" params={{ prefix: currentPrefix }}>
                  Settings
                </Link>
              </DropdownMenu.Item>
            </>
          )}
          <DropdownMenu.Separator className={styles.separator} />
          <DropdownMenu.Item className={styles.item} onSelect={openPalette}>
            <Search size={14} aria-hidden /> Search
          </DropdownMenu.Item>
          <DropdownMenu.Item className={styles.item} asChild>
            <Link to="/preferences">Preferences</Link>
          </DropdownMenu.Item>
        </DropdownMenu.Content>
      </DropdownMenu.Portal>
    </DropdownMenu.Root>
  );
}
