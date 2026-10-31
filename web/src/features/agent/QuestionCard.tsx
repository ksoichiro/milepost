import { useState } from "react";
import { ApiError } from "../../api/client";
import { useAnswerAgent } from "../../api/mutations";
import styles from "./PromptCard.module.css";
import type { TimelineItem } from "./timeline";

type Card = Extract<TimelineItem, { kind: "card" }>;

type Question = {
  question: string;
  header: string;
  options: string[];
  multiSelect: boolean;
};

function parseQuestions(input: unknown): Question[] {
  const list = (input as { questions?: unknown } | null)?.questions;
  if (!Array.isArray(list)) return [];
  return list.map((q: Record<string, unknown>) => ({
    question: typeof q.question === "string" ? q.question : "",
    header: typeof q.header === "string" ? q.header : "",
    options: Array.isArray(q.options)
      ? q.options.map((o: { label?: unknown }) => (typeof o.label === "string" ? o.label : ""))
      : [],
    multiSelect: q.multiSelect === true,
  }));
}

export function QuestionCard({ sessionId, item }: { sessionId: string; item: Card }) {
  const answer = useAnswerAgent(sessionId);
  const questions = parseQuestions(item.input);
  // Chosen labels and the typed text, by question index.
  const [chosen, setChosen] = useState<Record<number, string[]>>({});
  const [other, setOther] = useState<Record<number, string>>({});
  const conflict = answer.error instanceof ApiError && answer.error.status === 409;

  // The typed text replaces the chosen labels when present.
  function valueOf(i: number): string {
    const typed = (other[i] ?? "").trim();
    return typed !== "" ? typed : (chosen[i] ?? []).join(", ");
  }
  const complete = questions.every((_, i) => valueOf(i) !== "");

  function toggle(i: number, label: string, multi: boolean) {
    setChosen((prev) => {
      const current = prev[i] ?? [];
      if (!multi) return { ...prev, [i]: [label] };
      return {
        ...prev,
        [i]: current.includes(label) ? current.filter((l) => l !== label) : [...current, label],
      };
    });
  }

  function submit() {
    const answers: Record<string, string> = {};
    questions.forEach((q, i) => {
      answers[q.question] = valueOf(i);
    });
    answer.mutate({
      request_id: item.requestId,
      behavior: "allow",
      updated_input: { ...(item.input as object), answers },
    });
  }

  return (
    <div className={styles.card} data-testid="question-card">
      {questions.map((q, i) => (
        <fieldset key={i} className={styles.question}>
          <legend className={styles.header}>{q.header}</legend>
          <div>{q.question}</div>
          <div className={styles.options}>
            {q.options.map((label) =>
              q.multiSelect ? (
                <label key={label} className={styles.check}>
                  <input
                    type="checkbox"
                    checked={(chosen[i] ?? []).includes(label)}
                    onChange={() => toggle(i, label, true)}
                  />
                  {label}
                </label>
              ) : (
                <button
                  key={label}
                  type="button"
                  className={styles.option}
                  aria-pressed={(chosen[i] ?? []).includes(label)}
                  onClick={() => toggle(i, label, false)}
                >
                  {label}
                </button>
              ),
            )}
          </div>
          <input
            className={styles.input}
            aria-label={`Other: ${q.question}`}
            placeholder="Other"
            value={other[i] ?? ""}
            onChange={(event) => setOther((prev) => ({ ...prev, [i]: event.target.value }))}
          />
        </fieldset>
      ))}
      <div className={styles.actions}>
        <button
          type="button"
          className={styles.button}
          disabled={!complete || answer.isPending}
          onClick={submit}
        >
          Submit
        </button>
        {conflict && <span className={styles.conflict}>Already answered</span>}
      </div>
    </div>
  );
}
