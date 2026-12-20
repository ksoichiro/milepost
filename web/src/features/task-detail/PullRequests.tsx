import { useEffect, useState, type FormEvent, type KeyboardEvent } from "react";
import { Link } from "@tanstack/react-router";
import { X } from "lucide-react";
import {
  useLinkPullRequest,
  useRefreshPullRequests,
  useUnlinkPullRequest,
} from "../../api/mutations";
import type { TaskDetail } from "../../api/types";
import { relativeTime } from "../../lib/relativeTime";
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

// The web has no process to take a branch or agent from, so the owner types
// the URL and, if they like, the branch (like `milepost pr add --branch`).
function AddPullRequestForm({ taskId, onClose }: { taskId: string; onClose(): void }) {
  const link = useLinkPullRequest();
  const [url, setUrl] = useState("");
  const [branch, setBranch] = useState("");
  const trimmed = url.trim();

  function submit(event: FormEvent) {
    event.preventDefault();
    if (trimmed === "" || link.isPending) return;
    // On failure the toast says why and the form keeps what was typed.
    link.mutate({ id: taskId, url: trimmed, branch: branch.trim() }, { onSuccess: onClose });
  }

  function onKeyDown(event: KeyboardEvent<HTMLFormElement>) {
    // Escape during IME composition cancels the conversion, not the form.
    if (event.key !== "Escape" || event.nativeEvent.isComposing) return;
    // The form owns Escape: it must not close the detail behind it.
    event.preventDefault();
    event.stopPropagation();
    onClose();
  }

  return (
    <form className={prStyles.form} onSubmit={submit} onKeyDown={onKeyDown}>
      <input
        className={`${prStyles.input} ${prStyles.url}`}
        type="url"
        inputMode="url"
        aria-label="Pull request URL"
        placeholder="https://github.com/owner/repo/pull/123"
        value={url}
        onChange={(event) => setUrl(event.target.value)}
        autoFocus
      />
      <input
        className={`${prStyles.input} ${prStyles.branchInput}`}
        type="text"
        aria-label="Branch (optional)"
        placeholder="Branch (optional)"
        value={branch}
        onChange={(event) => setBranch(event.target.value)}
      />
      <div className={prStyles.formActions}>
        <button type="button" className={prStyles.secondary} onClick={onClose}>
          Cancel
        </button>
        <button
          type="submit"
          className={prStyles.primary}
          disabled={trimmed === "" || link.isPending}
        >
          Link
        </button>
      </div>
    </form>
  );
}

export function PullRequests({ task }: { task: TaskDetail }) {
  const unlink = useUnlinkPullRequest();
  const pullRequests = task.pull_requests ?? [];
  const refresh = useRefreshPullRequests();
  const refreshPullRequests = refresh.mutate;
  const hasPullRequests = pullRequests.length > 0;
  const [adding, setAdding] = useState(false);
  // Keyed on the task, not the detail object: polling replaces the object
  // every few seconds and must not ask GitHub each time.
  useEffect(() => {
    if (hasPullRequests) refreshPullRequests(task.display_id);
  }, [task.display_id, hasPullRequests, refreshPullRequests]);
  // A milepost agent records its session ID as the agent; those open the Agent tab.
  const sessionIds = new Set((task.agent_sessions ?? []).map((session) => session.id));

  return (
    <section className={styles.section} aria-label="Pull requests">
      <div className={styles.bar}>
        <h3 className={styles.heading}>Pull requests</h3>
        <div className={styles.actions}>
          <button type="button" className={styles.link} onClick={() => setAdding(true)}>
            Add
          </button>
        </div>
      </div>
      {adding && <AddPullRequestForm taskId={task.display_id} onClose={() => setAdding(false)} />}
      {hasPullRequests && (
        <ul className={styles.list}>
          {pullRequests.map((pr) => (
            <li key={pr.id} className={`${styles.row} ${prStyles.row}`}>
              <a
                className={prStyles.number}
                href={pr.url}
                target="_blank"
                rel="noopener noreferrer"
              >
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
      )}
    </section>
  );
}
