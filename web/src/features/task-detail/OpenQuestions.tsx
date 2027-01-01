import { useId, useState } from "react";
import {
  answerBlank,
  findBlanks,
  labelParts,
  recommendedAnswer,
  type Blank,
} from "../refine/blanks";
import styles from "./OpenQuestions.module.css";

type Props = {
  text: string;
  onChange(text: string): void;
  // Present only while an applied refine awaits the owner's review.
  review?: { onReview(): void; saved: boolean; busy: boolean };
  // Opens the Ask tab about one question, given its plain text.
  onAsk?(question: string): void;
};

function Row({
  blank,
  onAnswer,
  onAsk,
}: {
  blank: Blank;
  onAnswer(answer: string): void;
  onAsk?(question: string): void;
}) {
  const id = useId();
  const [answer, setAnswer] = useState("");
  const ready = answer.trim() !== "";
  const parts = labelParts(blank.label);
  const plain = parts.map((part) => part.text).join("");
  const recommended = recommendedAnswer(blank.label);
  const submit = () => {
    if (ready) onAnswer(answer);
  };

  return (
    <li className={styles.row}>
      <span id={id} className={styles.label}>
        {parts.map((part, index) =>
          part.code ? (
            <code key={index} className={styles.code}>
              {part.text}
            </code>
          ) : (
            part.text
          ),
        )}
      </span>
      <input
        className={styles.input}
        aria-label={`Answer ${plain}`}
        value={answer}
        onChange={(event) => setAnswer(event.target.value)}
        onKeyDown={(event) => {
          if (event.nativeEvent.isComposing) return;
          if (event.key === "Enter") {
            event.preventDefault();
            submit();
          } else if (event.key === "Escape") {
            // Like the body textarea: leave the field, a second one closes.
            event.preventDefault();
            event.stopPropagation();
            event.currentTarget.blur();
          }
        }}
      />
      <button
        type="button"
        className={styles.button}
        aria-describedby={id}
        disabled={!ready}
        onClick={submit}
      >
        Answer
      </button>
      {recommended && (
        <button
          type="button"
          className={styles.button}
          aria-describedby={id}
          onClick={() => onAnswer(recommended)}
        >
          Accept
        </button>
      )}
      {onAsk && (
        <button
          type="button"
          className={styles.button}
          aria-label={`Ask about ${plain}`}
          onClick={() => onAsk(plain)}
        >
          Ask
        </button>
      )}
    </li>
  );
}

function QuestionList({
  blanks,
  onAnswer,
  onAsk,
}: {
  blanks: Blank[];
  onAnswer(blank: Blank, answer: string): void;
  onAsk?(question: string): void;
}) {
  // Rows are keyed by label and occurrence, not offset, so answering one
  // keeps the half-typed answers of the rows after it.
  const seen = new Map<string, number>();
  const keyed = blanks.map((blank) => {
    const count = seen.get(blank.label) ?? 0;
    seen.set(blank.label, count + 1);
    return { blank, key: `${blank.label}#${count}` };
  });
  return (
    <ul className={styles.list}>
      {keyed.map(({ blank, key }) => (
        <Row key={key} blank={blank} onAsk={onAsk} onAnswer={(answer) => onAnswer(blank, answer)} />
      ))}
    </ul>
  );
}

// The blanks refine left in the body, listed above it so they are seen
// first. It works on the text being edited, so an answer is an ordinary
// edit that autosave picks up and an unsaved edit is never lost.
export function OpenQuestions({ text, onChange, review, onAsk }: Props) {
  const all = findBlanks(text);
  const blanks = all.filter((blank) => !blank.duringWork);
  const during = all.filter((blank) => blank.duringWork);
  // Once the last blank is answered here, the box says so instead of
  // vanishing under the cursor.
  const [answered, setAnswered] = useState(false);
  const [duringAnswered, setDuringAnswered] = useState(false);
  // Marking reviewed removes `review`; the box must go with it even though
  // a blank was answered here, so the confirmation is not left without a button.
  const [hadReview, setHadReview] = useState(false);
  if (review && !hadReview) setHadReview(true);
  if (!review && hadReview) {
    setHadReview(false);
    setAnswered(false);
    setDuringAnswered(false);
  }

  // With nothing answered here, a review-only box is about the applied refine,
  // not about questions.
  const title =
    blanks.length > 0
      ? `Open questions (${blanks.length})`
      : answered
        ? "Open questions"
        : "Refine applied";
  const duringTitle = during.length > 0 ? `Ask during work (${during.length})` : "Ask during work";
  return (
    <>
      {(blanks.length > 0 || answered || review) && (
        <section
          className={blanks.length === 0 ? `${styles.box} ${styles.answered}` : styles.box}
          aria-label={title}
        >
          <h4 className={styles.title}>{title}</h4>
          {blanks.length === 0 ? (
            <p className={styles.hint}>
              {answered
                ? "All open questions are answered."
                : "Read the refined description, then mark it reviewed."}
            </p>
          ) : (
            <>
              <p className={styles.hint}>Answer these before starting work.</p>
              {review && (
                <p className={styles.hint}>
                  Mark reviewed becomes available once every question is answered.
                </p>
              )}
              <QuestionList
                blanks={blanks}
                onAsk={onAsk}
                onAnswer={(blank, answer) => {
                  setAnswered(true);
                  onChange(answerBlank(text, blank, answer));
                }}
              />
            </>
          )}
          {review && (
            <button
              type="button"
              className={styles.button}
              disabled={blanks.length > 0 || !review.saved || review.busy}
              onClick={review.onReview}
            >
              Mark reviewed
            </button>
          )}
        </section>
      )}
      {(during.length > 0 || duringAnswered) && (
        <section className={`${styles.box} ${styles.during}`} aria-label={duringTitle}>
          <h4 className={styles.title}>{duringTitle}</h4>
          {during.length === 0 ? (
            <p className={styles.hint}>All of these are answered.</p>
          ) : (
            <>
              <p className={styles.hint}>
                The agent asks you about these once there is something to look at. You can also
                answer now.
              </p>
              <QuestionList
                blanks={during}
                onAsk={onAsk}
                onAnswer={(blank, answer) => {
                  setDuringAnswered(true);
                  onChange(answerBlank(text, blank, answer));
                }}
              />
            </>
          )}
        </section>
      )}
    </>
  );
}
