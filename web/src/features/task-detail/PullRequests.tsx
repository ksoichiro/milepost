import { useEffect } from "react";
import { Link } from "@tanstack/react-router";
import { X } from "lucide-react";
import {
  useOpenPaseoAgent,
  useRefreshPullRequests,
  useUnlinkPullRequest,
} from "../../api/mutations";
import { usePaseoStatus } from "../../api/queries";
import type { TaskDetail } from "../../api/types";
import { relativeTime } from "../../lib/relativeTime";
import { useViewport } from "../../lib/useViewport";
import { PRStatusIcon } from "../pull-requests/PRStatusIcon";
import { prWords } from "../pull-requests/prStatus";
import styles from "./Section.module.css";
import prStyles from "./PullRequests.module.css";

// The part of the URL before /pull/<n>, e.g. "o/r" for github.com/o/r/pull/3.
function repoOf(url: string): string {
  try {
    const path = new URL(url).pathname.split("/").filter(Boolean);
    const at = path.lastIndexOf("pull");
    return at > 0 ? path.slice(0, at).join("/") : "";
  } catch {
    return "";
  }
}

export function PullRequests({ task }: { task: TaskDetail }) {
  const unlink = useUnlinkPullRequest();
  const openAgent = useOpenPaseoAgent();
  const paseo = usePaseoStatus();
  // The dialog hides its open button on a phone too: Paseo Desktop is not there.
  const phone = useViewport() === "phone";
  const pullRequests = task.pull_requests ?? [];
  const refresh = useRefreshPullRequests();
  const refreshPullRequests = refresh.mutate;
  const hasPullRequests = pullRequests.length > 0;
  // Keyed on the task, not the detail object: polling replaces the object
  // every few seconds and must not ask GitHub each time.
  useEffect(() => {
    if (hasPullRequests) refreshPullRequests(task.display_id);
  }, [task.display_id, hasPullRequests, refreshPullRequests]);
  if (pullRequests.length === 0) return null;
  // A fuda agent records its session ID as the agent; those open the Agent tab.
  const sessionIds = new Set((task.agent_sessions ?? []).map((session) => session.id));
  const canOpen = paseo.data?.available === true && !phone;

  return (
    <section className={styles.section} aria-label="Pull requests">
      <div className={styles.bar}>
        <h3 className={styles.heading}>Pull requests</h3>
      </div>
      <ul className={styles.list}>
        {pullRequests.map((pr) => (
          <li key={pr.id} className={styles.row}>
            <a className={prStyles.number} href={pr.url} target="_blank" rel="noopener noreferrer">
              <PRStatusIcon pr={pr} />#{pr.number}
            </a>
            <span className={styles.id}>{repoOf(pr.url)}</span>
            {pr.branch && <span className={prStyles.branch}>{pr.branch}</span>}
            {pr.agent_id && (
              <span className={`${styles.id} ${prStyles.agent}`} title={pr.agent_id}>
                {pr.agent_id}
              </span>
            )}
            <span className={prStyles.spacer} />
            <span className={prStyles.status}>{prWords(pr, { glyphs: true })}</span>
            <span
              className={prStyles.time}
              title={pr.checked_at ? new Date(pr.checked_at).toLocaleString() : undefined}
            >
              {pr.checked_at
                ? `${pr.watching ? "Watching, checked" : "checked"} ${relativeTime(pr.checked_at)}`
                : "Status unknown"}
            </span>
            {pr.agent_id && sessionIds.has(pr.agent_id) && (
              <Link
                to="."
                className={styles.link}
                search={(previous: Record<string, unknown>) => ({
                  ...previous,
                  tab: "agent",
                  session: pr.agent_id,
                })}
              >
                Open agent session
              </Link>
            )}
            {pr.agent_id && !sessionIds.has(pr.agent_id) && canOpen && (
              <button
                type="button"
                className={styles.link}
                disabled={openAgent.isPending}
                onClick={() => openAgent.mutate(pr.agent_id)}
              >
                Open in Paseo Desktop
              </button>
            )}
            <button
              type="button"
              className={styles.icon}
              aria-label={`Remove PR #${pr.number}`}
              title={`Remove PR #${pr.number}`}
              onClick={() => {
                if (!window.confirm(`Remove PR #${pr.number} from this task?`)) return;
                unlink.mutate({ id: task.display_id, prId: pr.id });
              }}
            >
              <X size={14} aria-hidden />
            </button>
          </li>
        ))}
      </ul>
    </section>
  );
}
