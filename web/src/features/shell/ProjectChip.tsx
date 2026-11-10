import { Inbox } from "lucide-react";
import type { Project } from "../../api/types";

// The prefix of a project in the rail and the phone menu, or an inbox icon
// for the inbox so it reads as a place rather than one more project.
export function ProjectChip({ project, className }: { project: Project; className?: string }) {
  if (project.inbox) {
    return (
      <span className={className} role="img" aria-label={`Inbox ${project.prefix}`}>
        <Inbox size={14} aria-hidden />
      </span>
    );
  }
  return <span className={className}>{project.prefix}</span>;
}
