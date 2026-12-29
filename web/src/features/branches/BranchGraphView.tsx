import { useNavigate } from "@tanstack/react-router";
import { useEffect, useMemo, useRef, useState } from "react";
import { useBranchGraph } from "../../api/queries";
import type { GraphCommit, GraphTag, ProjectBranch } from "../../api/types";
import { Skeleton } from "../../components/Skeleton";
import { relativeTime } from "../../lib/relativeTime";
import { useViewport } from "../../lib/useViewport";
import styles from "./BranchGraphView.module.css";
import { shortSha, stageLabels } from "./branchText";
import { layoutGraph, type GraphRow } from "./graphLayout";
import { TaskLink } from "./TaskLink";

// Geometry of a graph cell in px. The dot sits at DOT_Y; lines that leave the
// row run to 100% of its height, so a row that wraps its labels stays joined.
const LANE = 14;
const PHONE_LANE = 10;
const SQUEEZED = 3;
const PAD = 8;
const DOT_Y = 14;
const BEND = 28;
// Matches the server's default page and limit.
export const GRAPH_PAGE = 300;
export const GRAPH_MAX = 3000;
const COLORS = [
  "var(--accent)",
  "var(--ok)",
  "var(--warn)",
  "var(--lane-4)",
  "var(--lane-5)",
  "var(--lane-6)",
];

function laneColor(lane: number): string {
  return COLORS[lane % COLORS.length] ?? "var(--fg-muted)";
}

// The first `full` lanes keep their width and the rest are squeezed into thin
// lines next to them, so the subjects keep most of the row even when older
// history leaves many lines open. Phone lanes are narrower too.
const DESKTOP_FULL = 10;
const PHONE_FULL = 3;

function laneX(lane: number, full: number): number {
  const step = full === PHONE_FULL ? PHONE_LANE : LANE;
  if (lane < full) return PAD + lane * step;
  return PAD + full * step + (lane - full) * SQUEEZED;
}

function cellWidth(width: number, full: number): number {
  return laneX(Math.max(width - 1, 0), full) + PAD;
}

function GraphCell({ row, full, width }: { row: GraphRow; full: number; width: number }) {
  const x = (lane: number) => laneX(lane, full);
  const stroke = (lane: number) => (lane < full ? 2 : 1);
  return (
    <div className={styles.cell} style={{ width: cellWidth(width, full) }}>
      <svg className={styles.svg} aria-hidden="true">
        {row.edges.map((e, i) => {
          const color = laneColor(e.kind === "out" ? e.to : e.from);
          const sw = stroke(e.kind === "out" ? e.to : e.from);
          if (e.kind === "pass") {
            return (
              <line
                key={i}
                x1={x(e.from)}
                y1={0}
                x2={x(e.from)}
                y2="100%"
                stroke={color}
                strokeWidth={sw}
              />
            );
          }
          if (e.kind === "in") {
            return (
              <line
                key={i}
                x1={x(e.from)}
                y1={0}
                x2={x(e.to)}
                y2={DOT_Y}
                stroke={color}
                strokeWidth={sw}
              />
            );
          }
          if (e.from === e.to) {
            return (
              <line
                key={i}
                x1={x(e.from)}
                y1={DOT_Y}
                x2={x(e.to)}
                y2="100%"
                stroke={color}
                strokeWidth={sw}
              />
            );
          }
          return (
            <g key={i} stroke={color} strokeWidth={sw}>
              <line x1={x(e.from)} y1={DOT_Y} x2={x(e.to)} y2={BEND} />
              <line x1={x(e.to)} y1={BEND} x2={x(e.to)} y2="100%" />
            </g>
          );
        })}
        <circle
          cx={x(row.lane)}
          cy={DOT_Y}
          r={row.lane < full ? 4 : 2.5}
          fill={laneColor(row.lane)}
        />
      </svg>
    </div>
  );
}

function Label({ prefix, branch }: { prefix: string; branch: ProjectBranch }) {
  const tasks = branch.tasks ?? [];
  const merge = branch.merge;
  const isMain = branch.name === "main";
  const stage = !branch.exists ? "deleted" : merge.known ? merge.stage : "unknown";
  return (
    <span className={styles.label} aria-label={`Branch ${branch.name}`}>
      <span className={styles.name} data-stage={isMain ? "main" : stage}>
        {branch.name}
      </span>
      {!isMain && (
        <span className={styles.stage} data-stage={stage} title={merge.error || undefined}>
          {!branch.exists
            ? `Deleted, ${(stageLabels[merge.stage] ?? merge.stage).toLowerCase()}`
            : merge.known
              ? (stageLabels[merge.stage] ?? merge.stage)
              : "Unknown"}
        </span>
      )}
      {tasks.map((task) => (
        <span key={task.record_id} className={styles.task}>
          <TaskLink prefix={prefix} id={task.display_id} /> {task.title}
        </span>
      ))}
    </span>
  );
}

function TagLabel({ tag }: { tag: GraphTag }) {
  return (
    <span className={styles.tag} aria-label={`Tag ${tag.name}`}>
      <span aria-hidden="true">⌖ </span>
      {tag.name}
    </span>
  );
}

// #N in a subject links to the pull request: the URL milepost recorded, else the
// origin's pull request page, else it stays text.
function Subject({ commit, webUrl }: { commit: GraphCommit; webUrl: string }) {
  const parts = commit.subject.split(/(#\d+\b)/);
  return (
    <span className={styles.subject} title={commit.subject}>
      {parts.map((part, i) => {
        const n = /^#(\d+)$/.exec(part)?.[1];
        if (n === undefined) return part;
        const recorded = (commit.pull_requests ?? []).find((pr) => String(pr.number) === n)?.url;
        const href = recorded ?? (webUrl !== "" ? `${webUrl}/pull/${n}` : undefined);
        if (href === undefined) return part;
        return (
          <a key={i} href={href} target="_blank" rel="noreferrer" className={styles.prLink}>
            {part}
          </a>
        );
      })}
    </span>
  );
}

function CommitRow({
  prefix,
  commit,
  row,
  full,
  width,
  labels,
  tags,
  highlighted,
  webUrl,
}: {
  prefix: string;
  webUrl: string;
  commit: GraphCommit;
  row: GraphRow;
  full: number;
  width: number;
  labels: ProjectBranch[];
  tags: GraphTag[];
  highlighted: boolean;
}) {
  const ref = useRef<HTMLLIElement>(null);
  const navigate = useNavigate();
  useEffect(() => {
    // jsdom has no scrollIntoView.
    if (highlighted) ref.current?.scrollIntoView?.({ block: "center" });
  }, [highlighted]);
  const commitTasks = commit.tasks ?? [];
  const task = [...labels.flatMap((b) => b.tasks ?? []), ...commitTasks][0];
  return (
    <li
      ref={ref}
      className={styles.row}
      data-clickable={task !== undefined ? "true" : undefined}
      data-highlighted={highlighted ? "true" : undefined}
      aria-current={highlighted ? "true" : undefined}
      aria-label={`Commit ${shortSha(commit.sha)}`}
      onClick={(event) => {
        // The task links inside handle their own clicks.
        if (task === undefined || (event.target as Element).closest("a") !== null) return;
        void navigate({ to: "/p/$prefix/tasks/$id", params: { prefix, id: task.display_id } });
      }}
    >
      <GraphCell row={row} full={full} width={width} />
      <div className={styles.content}>
        <div className={styles.line}>
          <span className={styles.sha}>{shortSha(commit.sha)}</span>
          <Subject commit={commit} webUrl={webUrl} />
          <time
            className={styles.time}
            dateTime={commit.committed_at}
            title={new Date(commit.committed_at).toLocaleString()}
          >
            {relativeTime(commit.committed_at)}
          </time>
        </div>
        {(labels.length > 0 || tags.length > 0) && (
          <div className={styles.labels}>
            {labels.map((b) => (
              <Label key={b.name} prefix={prefix} branch={b} />
            ))}
            {tags.map((t) => (
              <TagLabel key={t.name} tag={t} />
            ))}
          </div>
        )}
        {commitTasks.length > 0 && (
          <div className={styles.labels} aria-label="Tasks of this commit">
            {commitTasks.map((t) => (
              <span key={t.record_id} className={styles.task}>
                <TaskLink prefix={prefix} id={t.display_id} /> {t.title}
              </span>
            ))}
          </div>
        )}
      </div>
    </li>
  );
}

export function BranchGraphView({ prefix, highlight }: { prefix: string; highlight?: string }) {
  const [limit, setLimit] = useState(GRAPH_PAGE);
  const query = useBranchGraph(prefix, limit);
  const phone = useViewport() === "phone";
  const data = query.data;
  const commits = useMemo(() => data?.commits ?? [], [data]);
  const branches = useMemo(() => data?.branches ?? [], [data]);
  const mainTip = branches.find((b) => b.name === "main" && b.exists)?.tip;
  const rows = useMemo(() => layoutGraph(commits, mainTip), [commits, mainTip]);
  const labelsBySha = useMemo(() => {
    const m = new Map<string, ProjectBranch[]>();
    for (const b of branches) m.set(b.tip, [...(m.get(b.tip) ?? []), b]);
    return m;
  }, [branches]);
  const tagsBySha = useMemo(() => {
    const m = new Map<string, GraphTag[]>();
    for (const t of data?.tags ?? []) m.set(t.sha, [...(m.get(t.sha) ?? []), t]);
    return m;
  }, [data]);

  if (data === undefined) {
    return query.isPending ? (
      <Skeleton rows={6} />
    ) : (
      <p role="alert">Could not load the branch graph.</p>
    );
  }
  const full = phone ? PHONE_FULL : DESKTOP_FULL;
  // One width for all rows keeps the subjects aligned.
  const width = Math.max(1, ...rows.map((r) => r.width));
  const unplaced = data.unplaced ?? [];
  const highlightTip = branches.find((b) => b.name === highlight)?.tip;
  const missing = highlight !== undefined && highlightTip === undefined;
  // A local branch always has a label, but its tip may be older than the
  // loaded commits.
  const older = highlightTip !== undefined && !commits.some((c) => c.sha === highlightTip);
  const loadingOlder = query.isPlaceholderData;
  return (
    <>
      <p className={styles.hint}>
        {data.repo_path !== "" ? (
          <span className={styles.mono}>{data.repo_path}</span>
        ) : (
          "No repo path"
        )}
        {
          " · Local branches, newest commits first. Click a commit that has a task to open it. Squash, rebase and fast-forward merges show as a branch that stops at its tip."
        }
      </p>
      {data.error !== undefined && data.error !== "" && (
        <p role="status" className={styles.error}>
          {data.error}
        </p>
      )}
      {missing && (
        <p role="status" className={styles.hint}>
          Branch <span className={styles.mono}>{highlight}</span> is not in the graph.
        </p>
      )}
      {older && (
        <p role="status" className={styles.hint}>
          Branch <span className={styles.mono}>{highlight}</span> is older than the loaded history.
        </p>
      )}
      {commits.length === 0 ? (
        !data.error && <p className={styles.empty}>No commits.</p>
      ) : (
        <ol className={styles.graph} aria-label="Commit graph">
          {commits.map((commit, i) => {
            const row = rows[i];
            if (row === undefined) return null;
            return (
              <CommitRow
                key={commit.sha}
                prefix={prefix}
                commit={commit}
                row={row}
                full={full}
                width={width}
                labels={labelsBySha.get(commit.sha) ?? []}
                tags={tagsBySha.get(commit.sha) ?? []}
                highlighted={highlightTip === commit.sha}
                webUrl={data.web_url}
              />
            );
          })}
          {data.truncated && (
            <li className={styles.more}>
              Older history hidden, {commits.length} commits shown.
              {limit < GRAPH_MAX && (
                <button
                  type="button"
                  className={styles.button}
                  disabled={loadingOlder}
                  onClick={() => setLimit((n) => Math.min(n + GRAPH_PAGE, GRAPH_MAX))}
                >
                  {loadingOlder ? "Loading…" : "Load older"}
                </button>
              )}
            </li>
          )}
        </ol>
      )}
      {unplaced.length > 0 && (
        <details className={styles.unplaced}>
          <summary>
            {unplaced.length} deleted {unplaced.length === 1 ? "branch is" : "branches are"} not on
            the graph
          </summary>
          <ul aria-label="Deleted branches not on the graph">
            {unplaced.map((b) => (
              <li key={b.name} aria-label={`Branch ${b.name}`}>
                <span className={styles.mono}>{b.name}</span>
                {(b.tasks ?? []).map((task) => (
                  <span key={task.record_id} className={styles.task}>
                    {" "}
                    <TaskLink prefix={prefix} id={task.display_id} /> {task.title}
                  </span>
                ))}
              </li>
            ))}
          </ul>
        </details>
      )}
    </>
  );
}
