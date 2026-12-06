import { type ReactNode, useState } from "react";
import { useAISearchStats } from "../../api/queries";
import type { components } from "../../api/schema";
import { Skeleton } from "../../components/Skeleton";
import { relativeTime } from "../../lib/relativeTime";
import screen from "./RefineAnalysisScreen.module.css";
import styles from "./AISearchStats.module.css";

type Stats = components["schemas"]["AISearchStats"];

const maxDays = 365;
const maxSearches = 1000;

function plural(count: number, noun: string): string {
  return `${count} ${noun}${count === 1 ? "" : "s"}`;
}

function share(part: number, whole: number): string {
  return whole === 0 ? "" : ` (${Math.round((part * 100) / whole)}%)`;
}

function duration(seconds: number): string {
  if (seconds < 60) return `${Math.round(seconds)} s`;
  return `${Math.floor(seconds / 60)} min ${Math.round(seconds % 60)} s`;
}

// An empty period counts every recorded search.
function parseDays(text: string): number | null {
  if (text.trim() === "") return 0;
  if (!/^\d+$/.test(text)) return null;
  const value = Number(text);
  return value >= 1 && value <= maxDays ? value : null;
}

function parseLimit(text: string): number | null {
  if (!/^\d+$/.test(text)) return null;
  const value = Number(text);
  return value >= 1 && value <= maxSearches ? value : null;
}

function When({ at }: { at: string }) {
  return (
    <time dateTime={at} title={new Date(at).toLocaleString()}>
      {relativeTime(at)}
    </time>
  );
}

function Totals({ stats }: { stats: Stats }) {
  const rows: [string, ReactNode][] = [
    [
      "Searches",
      <>
        {stats.searches}
        {stats.oldest !== null && (
          <>
            {" "}
            since <When at={stats.oldest} />
          </>
        )}
      </>,
    ],
    [
      "Outcome",
      `${stats.succeeded} succeeded, ${stats.failed} failed` +
        (stats.running > 0 ? `, ${stats.running} running` : ""),
    ],
    [
      "Result",
      `${stats.filter_only} Filter${share(stats.filter_only, stats.succeeded)}, ` +
        `${stats.judged} AI picked${share(stats.judged, stats.succeeded)}`,
    ],
    ["Saved", `${stats.saved} saved, ${stats.from_saved_filter} from a saved filter`],
    [
      "Backends",
      (stats.backends ?? []).map((b) => `${b.key || "unknown"} ${b.count}`).join(", ") || "None",
    ],
    [
      "Time",
      `${duration(stats.average_seconds)} on average, ${duration(stats.longest_seconds)} at most`,
    ],
  ];
  return (
    <dl className={styles.totals} aria-label="AI search totals">
      {rows.map(([term, value]) => (
        <div key={term} className={styles.total}>
          <dt>{term}</dt>
          <dd>{value}</dd>
        </div>
      ))}
    </dl>
  );
}

function Conditions({ stats }: { stats: Stats }) {
  const conditions = stats.conditions ?? [];
  return (
    <section aria-labelledby="ai-conditions-heading" className={screen.block}>
      <h3 id="ai-conditions-heading" className={styles.minorHeading}>
        Conditions
      </h3>
      <ul className={styles.list} aria-label="Conditions">
        {conditions.map((condition) => (
          <li key={condition.text} className={styles.item}>
            <p className={styles.text}>{condition.text}</p>
            <p className={screen.hint}>
              {plural(condition.count, "run")}, {condition.judged} AI picked
              {condition.saved && ", saved"}
              {condition.from_saved_filter > 0 &&
                `, ${condition.from_saved_filter} from a saved filter`}
              , last <When at={condition.last_at} />
            </p>
            {(condition.queries ?? []).length > 0 && (
              <p className={styles.queries}>
                Filter:{" "}
                {(condition.queries ?? []).map((query) => (
                  <code key={query} className={styles.query}>
                    {query}
                  </code>
                ))}
              </p>
            )}
          </li>
        ))}
      </ul>
    </section>
  );
}

function Judged({ stats }: { stats: Stats }) {
  const searches = stats.judged_searches ?? [];
  return (
    <section aria-labelledby="ai-judged-heading" className={screen.block}>
      <h3 id="ai-judged-heading" className={styles.minorHeading}>
        AI picked
      </h3>
      {searches.length === 0 ? (
        <p className={screen.empty}>Every search was answered by the filter alone.</p>
      ) : (
        <ul className={styles.list} aria-label="AI picked searches">
          {searches.map((search) => {
            const matches = search.matches ?? [];
            return (
              <li key={search.id} className={styles.item}>
                <p className={styles.text}>{search.text}</p>
                <p className={screen.hint}>Judged: {search.remainder || "(no remainder)"}</p>
                <p className={screen.hint}>
                  Picked {matches.length} of {plural(search.compared, "task")}
                  {search.query !== "" && (
                    <>
                      {" "}
                      after <code className={styles.query}>{search.query}</code>
                    </>
                  )}
                  , <When at={search.created_at} />
                </p>
                {matches.length > 0 && (
                  <details className={styles.details}>
                    <summary>Picked tasks</summary>
                    <ul className={styles.matches}>
                      {matches.map((match) => (
                        <li key={match.task_id}>
                          <span className={styles.id}>{match.display_id}</span> {match.title}
                          {match.reason !== "" && (
                            <span className={screen.hint}> {match.reason}</span>
                          )}
                        </li>
                      ))}
                    </ul>
                  </details>
                )}
              </li>
            );
          })}
        </ul>
      )}
    </section>
  );
}

function Failures({ stats }: { stats: Stats }) {
  const failures = stats.failures ?? [];
  return (
    <section aria-labelledby="ai-failures-heading" className={screen.block}>
      <h3 id="ai-failures-heading" className={styles.minorHeading}>
        Failures
      </h3>
      {failures.length === 0 ? (
        <p className={screen.empty}>No failed searches.</p>
      ) : (
        <ul className={styles.list} aria-label="Failures">
          {failures.map((failure) => (
            <li key={failure.error} className={styles.item}>
              <p className={styles.errorText}>{failure.error || "(no message)"}</p>
              <p className={screen.hint}>
                {plural(failure.count, "search")}, last <When at={failure.last_at} />
              </p>
            </li>
          ))}
        </ul>
      )}
    </section>
  );
}

export function AISearchStats({ prefix }: { prefix: string }) {
  const [daysText, setDaysText] = useState("");
  const [limitText, setLimitText] = useState(String(maxSearches));
  // The last valid range: an invalid field keeps the summary shown.
  const [range, setRange] = useState({ days: 0, limit: maxSearches });
  const query = useAISearchStats(prefix, range.days, range.limit);
  const daysValid = parseDays(daysText) !== null;
  const limitValid = parseLimit(limitText) !== null;

  const change = (nextDays: string, nextLimit: string) => {
    setDaysText(nextDays);
    setLimitText(nextLimit);
    const days = parseDays(nextDays);
    const limit = parseLimit(nextLimit);
    if (days !== null && limit !== null) setRange({ days, limit });
  };

  const stats = query.data;
  return (
    <section aria-labelledby="ai-searches-heading" className={screen.block}>
      <h2 id="ai-searches-heading" className={screen.subheading}>
        AI searches
      </h2>
      <p className={screen.hint}>
        What the Tasks view AI search was asked and how it answered, counted from its records. Use
        it to find conditions that could become filters and the reasons searches fail. Nothing is
        sent to the AI here. Leave Search period empty to count every recorded search.
      </p>
      <div className={screen.form}>
        <label className={screen.field}>
          Search period (days)
          <input
            className={screen.input}
            type="number"
            min={1}
            max={maxDays}
            placeholder="All"
            value={daysText}
            aria-invalid={!daysValid}
            onChange={(changed) => change(changed.target.value, limitText)}
          />
        </label>
        <label className={screen.field}>
          Max searches
          <input
            className={screen.input}
            type="number"
            min={1}
            max={maxSearches}
            value={limitText}
            aria-invalid={!limitValid}
            onChange={(changed) => change(daysText, changed.target.value)}
          />
        </label>
      </div>
      {stats === undefined ? (
        query.isPending ? (
          <Skeleton rows={3} />
        ) : (
          <p role="alert">Could not load AI searches.</p>
        )
      ) : stats.searches === 0 ? (
        <p className={screen.empty}>No AI searches in this range.</p>
      ) : (
        <>
          <Totals stats={stats} />
          <Conditions stats={stats} />
          <Judged stats={stats} />
          <Failures stats={stats} />
        </>
      )}
    </section>
  );
}
