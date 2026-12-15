import { useId, useState } from "react";
import { Send } from "lucide-react";
import { ApiError } from "../../api/client";
import { useAnswerAgent } from "../../api/mutations";
import { ButtonIcon } from "../../components/ButtonIcon";
import styles from "./PromptCard.module.css";
import { useNotifySent } from "./sentSignal";
import type { TimelineItem } from "./timeline";

type Card = Extract<TimelineItem, { kind: "card" }>;

type Option = { label: string; description: string };

type Question = {
  question: string;
  header: string;
  options: Option[];
  multiSelect: boolean;
};

function parseQuestions(input: unknown): Question[] {
  const list = (input as { questions?: unknown } | null)?.questions;
  if (!Array.isArray(list)) return [];
  // The input comes from the agent, so skip anything that is not shaped like a question.
  return list.filter(isRecord).map((q) => ({
    question: typeof q.question === "string" ? q.question : "",
    header: typeof q.header === "string" ? q.header : "",
    options: Array.isArray(q.options)
      ? q.options.filter(isRecord).flatMap((o) =>
          typeof o.label === "string"
            ? [
                {
                  label: o.label,
                  description: typeof o.description === "string" ? o.description : "",
                },
              ]
            : [],
        )
      : [],
    multiSelect: q.multiSelect === true,
  }));
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

export function QuestionCard({ sessionId, item }: { sessionId: string; item: Card }) {
  const answer = useAnswerAgent(sessionId);
  const notifySent = useNotifySent();
  const questions = parseQuestions(item.input);
  const idPrefix = useId();
  // Chosen labels and the typed text, by question index.
  const [chosen, setChosen] = useState<Record<number, string[]>>({});
  const [other, setOther] = useState<Record<number, string>>({});
  const conflict = answer.error instanceof ApiError && answer.error.status === 409;

  // Single select keeps the choice and the typed text exclusive (see below), so at most one
  // is set. Multi select sends the checked labels followed by the typed text.
  function valueOf(i: number): string {
    const typed = (other[i] ?? "").trim();
    return [...(chosen[i] ?? []), ...(typed !== "" ? [typed] : [])].join(", ");
  }
  // An empty list would otherwise count as complete and send no answers.
  const complete = questions.length > 0 && questions.every((_, i) => valueOf(i) !== "");

  function toggle(i: number, label: string, multi: boolean) {
    if (!multi) setOther((prev) => ({ ...prev, [i]: "" }));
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
    answer.mutate(
      {
        request_id: item.requestId,
        behavior: "allow",
        updated_input: { ...(item.input as object), answers },
      },
      { onSuccess: notifySent },
    );
  }

  return (
    <div className={styles.card} data-testid="question-card">
      {questions.length === 0 && (
        <pre className={styles.pre} aria-label="Question data">
          {JSON.stringify(item.input, null, 2)}
        </pre>
      )}
      {questions.map((q, i) => (
        <fieldset key={i} className={styles.question}>
          <legend className={styles.header}>{q.header}</legend>
          <div>{q.question}</div>
          <div
            className={
              q.options.some((o) => o.description !== "") ? styles.optionsStacked : styles.options
            }
          >
            {q.options.map(({ label, description }, j) => {
              // The label alone names the control, so the answer and the tests see just the
              // label; the description is read out as its description.
              const labelId = `${idPrefix}-${i}-${j}`;
              const descId = description !== "" ? `${labelId}-d` : undefined;
              const text = (
                <span className={styles.optionText}>
                  <span id={labelId}>{label}</span>
                  {descId && (
                    <span id={descId} className={styles.description}>
                      {description}
                    </span>
                  )}
                </span>
              );
              return q.multiSelect ? (
                <label key={label} className={styles.check}>
                  <input
                    type="checkbox"
                    aria-labelledby={labelId}
                    aria-describedby={descId}
                    checked={(chosen[i] ?? []).includes(label)}
                    onChange={() => toggle(i, label, true)}
                  />
                  {text}
                </label>
              ) : (
                <button
                  key={label}
                  type="button"
                  className={styles.option}
                  aria-labelledby={labelId}
                  aria-describedby={descId}
                  aria-pressed={(chosen[i] ?? []).includes(label)}
                  onClick={() => toggle(i, label, false)}
                >
                  {text}
                </button>
              );
            })}
          </div>
          <input
            className={styles.input}
            aria-label={`Other: ${q.question}`}
            placeholder="Other"
            value={other[i] ?? ""}
            onChange={(event) => {
              setOther((prev) => ({ ...prev, [i]: event.target.value }));
              if (!q.multiSelect) setChosen((prev) => ({ ...prev, [i]: [] }));
            }}
          />
        </fieldset>
      ))}
      <div className={styles.actions}>
        <button
          type="button"
          className={styles.button}
          // After success the card stays until the stream marks it answered, so keep it
          // disabled to avoid a second send that would come back as a 409.
          disabled={!complete || answer.isPending || answer.isSuccess}
          onClick={submit}
        >
          <ButtonIcon icon={Send} />
          Submit
        </button>
        {conflict && <span className={styles.conflict}>Already answered</span>}
      </div>
    </div>
  );
}
