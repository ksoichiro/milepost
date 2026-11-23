import { Fragment } from "react";
import { useNavigate } from "@tanstack/react-router";
import { useMerged } from "../../api/queries";
import { Skeleton } from "../../components/Skeleton";
import { useViewport } from "../../lib/useViewport";
import { Route } from "../../routes/p.$prefix.branches";
import { TaskLink } from "./TaskLink";
import styles from "./BranchesScreen.module.css";

function dateOffset(date: string, days: number): string {
  const value = new Date(`${date}T12:00:00Z`);
  value.setUTCDate(value.getUTCDate() + days);
  return value.toISOString().slice(0, 10);
}

export function MergedView({ prefix }: { prefix: string }) {
  const search = Route.useSearch();
  const navigate = useNavigate({ from: "/p/$prefix/branches" });
  const query = useMerged(prefix, search.from, search.to);
  const phone = useViewport() === "phone";
  const setRange = (from: string, to: string) =>
    void navigate({ search: (old) => ({ ...old, from, to }) });
  const defaultRange = useMerged(prefix);
  const chooseShortcut = async (fromOffset: number, toOffset: number) => {
    const result = await defaultRange.refetch();
    if (!result.isSuccess) return;
    const today = dateOffset(result.data.to, 1);
    setRange(dateOffset(today, fromOffset), dateOffset(today, toOffset));
  };
  const data = query.data;
  const items = (data?.items ?? []).filter((item) => !search.hide_reviewed || !item.review);
  return (
    <>
      <div className={styles.controls}>
        <button
          className={styles.button}
          disabled={defaultRange.isFetching}
          onClick={() => void chooseShortcut(0, 0)}
        >
          Today
        </button>
        <button
          className={styles.button}
          disabled={defaultRange.isFetching}
          onClick={() => void chooseShortcut(-1, -1)}
        >
          Yesterday
        </button>
        <button
          className={styles.button}
          disabled={defaultRange.isFetching}
          onClick={() => void chooseShortcut(-6, 0)}
        >
          Last 7 days
        </button>
        <input
          type="date"
          aria-label="Pick date"
          value={data && data.from === data.to ? data.from : ""}
          onChange={(e) => {
            if (e.target.value) setRange(e.target.value, e.target.value);
          }}
        />
        <label>
          <input
            type="checkbox"
            checked={!!search.hide_reviewed}
            onChange={(e) =>
              void navigate({
                search: (old) => ({ ...old, hide_reviewed: e.target.checked ? 1 : undefined }),
              })
            }
          />{" "}
          Hide reviewed
        </label>
      </div>
      {data === undefined ? (
        query.isPending ? (
          <Skeleton rows={4} />
        ) : (
          <p role="alert">Could not load merged changes.</p>
        )
      ) : (
        <>
          <p className={styles.hint}>{data.repo_path || "No repo path"}</p>
          {data.error && (
            <p role="status" className={styles.error}>
              {data.error}
            </p>
          )}
          {items.length === 0 ? (
            <p className={styles.empty}>No merged changes.</p>
          ) : (
            <ul className={styles.list} aria-label="Merged changes">
              {items.map((item, index) => {
                const date = item.merged_at.slice(0, 10);
                const heading =
                  data.from !== data.to &&
                  (index === 0 || items[index - 1]?.merged_at.slice(0, 10) !== date);
                return (
                  <Fragment key={item.sha}>
                    {heading && (
                      <li className={styles.dateHeading}>
                        <h2>{date}</h2>
                      </li>
                    )}
                    <li className={styles.row} data-phone={phone || undefined}>
                      <div className={styles.head}>
                        <time dateTime={item.merged_at}>{item.merged_at.slice(11, 16)}</time>
                        {(item.tasks ?? []).length === 0 ? (
                          <span>No task</span>
                        ) : (
                          item.tasks?.map((task) => (
                            <span key={task.record_id}>
                              <TaskLink prefix={prefix} id={task.display_id} /> {task.title}
                            </span>
                          ))
                        )}
                        <span className={styles.name}>
                          {item.branch ||
                            (item.pull_requests?.[0] ? `#${item.pull_requests[0].number}` : "")}
                        </span>
                      </div>
                      <div className={styles.meta}>
                        <span>
                          {item.diff.files} files +{item.diff.additions} -{item.diff.deletions}
                        </span>
                        {item.kinds?.map((kind) => (
                          <span key={kind} className={styles.badge} data-kind={kind}>
                            {kind}
                          </span>
                        ))}
                      </div>
                    </li>
                  </Fragment>
                );
              })}
            </ul>
          )}
        </>
      )}
    </>
  );
}
