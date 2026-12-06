import { useState } from "react";
import { useStartRefineAnalysis } from "../../api/mutations";
import { errorMessage } from "../../api/mutations.tasks";
import { useRefineAnalyses } from "../../api/queries";
import type { components } from "../../api/schema";
import { Skeleton } from "../../components/Skeleton";
import { relativeTime } from "../../lib/relativeTime";
import { AISearchStats } from "./AISearchStats";
import styles from "./RefineAnalysisScreen.module.css";
import { SuggestionItem } from "./SuggestionItem";

type Analysis = components["schemas"]["RefineAnalysis"];

const stateLabel = { running: "Running", succeeded: "Succeeded", failed: "Failed" } as const;
const triggerLabel = { manual: "Manual", auto: "Auto" } as const;

function inRange(text: string, min: number, max: number): boolean {
  if (!/^\d+$/.test(text)) return false;
  const value = Number(text);
  return value >= min && value <= max;
}

function plural(count: number, noun: string): string {
  return `${count} ${noun}${count === 1 ? "" : "s"}`;
}

function AnalysisItem({ prefix, analysis }: { prefix: string; analysis: Analysis }) {
  const suggestions = analysis.suggestions ?? [];
  return (
    <li
      id={`analysis-${analysis.id}`}
      className={styles.analysis}
      aria-label={`Analysis ${analysis.created_at}`}
    >
      <div className={styles.analysisHead}>
        <span className={styles.state} data-state={analysis.state}>
          {stateLabel[analysis.state]}
        </span>
        <span>{triggerLabel[analysis.trigger]}</span>
        <time dateTime={analysis.created_at} title={new Date(analysis.created_at).toLocaleString()}>
          {relativeTime(analysis.created_at)}
        </time>
        <span className={styles.hint}>
          {plural(analysis.refinements, "refinement")}, {plural(analysis.blanks, "blank")}
        </span>
      </div>
      {analysis.state === "failed" && analysis.error !== "" && (
        <p className={styles.error}>{analysis.error}</p>
      )}
      {analysis.state === "succeeded" && suggestions.length === 0 && (
        <p className={styles.hint}>No suggestions.</p>
      )}
      {suggestions.length > 0 && (
        <ul className={styles.suggestions} aria-label="Suggestions">
          {suggestions.map((suggestion) => (
            <SuggestionItem key={suggestion.id} prefix={prefix} suggestion={suggestion} />
          ))}
        </ul>
      )}
    </li>
  );
}

export function RefineAnalysisScreen({ prefix }: { prefix: string }) {
  const query = useRefineAnalyses(prefix);
  const start = useStartRefineAnalysis(prefix);
  const [days, setDays] = useState("7");
  const [maxRuns, setMaxRuns] = useState("100");

  if (query.data === undefined) {
    return (
      <section className={styles.screen}>
        <h1 className={styles.heading}>Refine</h1>
        {query.isPending ? <Skeleton rows={4} /> : <p role="alert">Could not load analyses.</p>}
      </section>
    );
  }

  const analyses = query.data;
  const running = analyses.some((analysis) => analysis.state === "running");
  const valid = inRange(days, 1, 90) && inRange(maxRuns, 1, 500);
  // Which analyses hold suggestions that still wait for a decision, so the
  // owner need not scan the whole list for them.
  const pendingByAnalysis = analyses
    .map((analysis) => ({
      analysis,
      count: (analysis.suggestions ?? []).filter((suggestion) => suggestion.status === "pending")
        .length,
    }))
    .filter((entry) => entry.count > 0);
  const pendingTotal = pendingByAnalysis.reduce((sum, entry) => sum + entry.count, 0);
  const inEffect = analyses
    .flatMap((analysis) => analysis.suggestions ?? [])
    .filter((suggestion) => suggestion.status === "approved");

  return (
    <section className={styles.screen}>
      <h1 className={styles.heading}>Refine</h1>
      <p className={styles.hint}>
        Analyses the blanks that recent Refine runs left and the answers you gave, and suggests
        rules that reduce repeated questions. Run an analysis, then Approve or Reject each
        suggestion. An approved suggestion is added to this project&apos;s Refine prompt. A reason
        given on Reject or Revoke helps the next analysis. Period and Max runs set how much history
        is analysed.
      </p>

      <form
        className={styles.form}
        onSubmit={(submitted) => {
          submitted.preventDefault();
          if (valid && !running) {
            start.mutate({ period_days: Number(days), max_runs: Number(maxRuns) });
          }
        }}
      >
        <label className={styles.field}>
          Period (days)
          <input
            className={styles.input}
            type="number"
            min={1}
            max={90}
            value={days}
            onChange={(changed) => setDays(changed.target.value)}
          />
        </label>
        <label className={styles.field}>
          Max runs
          <input
            className={styles.input}
            type="number"
            min={1}
            max={500}
            value={maxRuns}
            onChange={(changed) => setMaxRuns(changed.target.value)}
          />
        </label>
        <button
          type="submit"
          className={styles.button}
          disabled={!valid || running || start.isPending}
        >
          Run
        </button>
      </form>
      {start.isError && (
        <p role="alert" className={styles.error}>
          {errorMessage(start.error)}
        </p>
      )}

      {pendingTotal > 0 && (
        <section aria-labelledby="pending-heading" className={styles.block}>
          <h2 id="pending-heading" className={styles.subheading}>
            Waiting for your decision ({pendingTotal})
          </h2>
          <ul className={styles.suggestions} aria-label="Analyses with pending suggestions">
            {pendingByAnalysis.map(({ analysis, count }) => (
              <li key={analysis.id}>
                <button
                  type="button"
                  className={styles.button}
                  onClick={() =>
                    document
                      .getElementById(`analysis-${analysis.id}`)
                      ?.scrollIntoView({ behavior: "smooth", block: "start" })
                  }
                >
                  {plural(count, "pending suggestion")} from {relativeTime(analysis.created_at)}
                </button>
              </li>
            ))}
          </ul>
        </section>
      )}

      <section aria-labelledby="in-effect-heading" className={styles.block}>
        <h2 id="in-effect-heading" className={styles.subheading}>
          In effect
        </h2>
        {inEffect.length === 0 ? (
          <p className={styles.empty}>Nothing in effect. Approve a suggestion below.</p>
        ) : (
          <ul className={styles.suggestions} aria-label="Approved suggestions">
            {inEffect.map((suggestion) => (
              <SuggestionItem
                key={suggestion.id}
                prefix={prefix}
                suggestion={suggestion}
                revokeOnly
              />
            ))}
          </ul>
        )}
      </section>

      <section aria-labelledby="analyses-heading" className={styles.block}>
        <h2 id="analyses-heading" className={styles.subheading}>
          Analyses
        </h2>
        {analyses.length === 0 ? (
          <p className={styles.empty}>No analyses yet. Run one to get suggestions.</p>
        ) : (
          <ul className={styles.analyses} aria-label="Analyses">
            {analyses.map((analysis) => (
              <AnalysisItem key={analysis.id} prefix={prefix} analysis={analysis} />
            ))}
          </ul>
        )}
      </section>

      <AISearchStats prefix={prefix} />
    </section>
  );
}
