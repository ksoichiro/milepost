import { useState, type JSX } from "react";
import { useSendAgentMessage } from "../../api/mutations";
import { isOnline, useOnline } from "../../lib/online";
import styles from "./ReplySuggestions.module.css";
import { extractSuggestions, replyText, suggestionSource } from "./suggestions";
import type { TimelineItem } from "./timeline";

// Buttons for the numbered options in the agent's last message, so a choice
// is one tap instead of typing "2" on a phone.
export function ReplySuggestions({
  sessionId,
  items,
  sessionState,
}: {
  sessionId: string;
  items: TimelineItem[];
  sessionState: string;
}): JSX.Element | null {
  const send = useSendAgentMessage(sessionId);
  const online = useOnline();
  // Keyed on the turn so a new message starts without the old choices.
  const [chosen, setChosen] = useState<{ seq: number; picks: (number | undefined)[] }>({
    seq: -1,
    picks: [],
  });
  const source = suggestionSource(items, sessionState);
  const topics = source === undefined ? [] : extractSuggestions(source.text);
  if (source === undefined || topics.length === 0) return null;

  const resultSeq = source.resultSeq;
  const picks = chosen.seq === resultSeq ? chosen.picks : [];
  const disabled = !online || send.isPending;
  const single = topics.length === 1;

  function submit(next: (number | undefined)[]) {
    if (!isOnline()) return;
    send.mutateAsync({ text: replyText(topics, next), imageIds: [] }).catch(() => {
      // The failure is shown below from send.error; the choices stay.
    });
  }

  function pick(topic: number, number: number) {
    const next = [...picks];
    next[topic] = single ? number : next[topic] === number ? undefined : number;
    if (single) {
      submit(next);
      return;
    }
    setChosen({ seq: resultSeq, picks: next });
  }

  const complete = topics.every((_, i) => picks[i] !== undefined);

  return (
    <div className={styles.strip}>
      {topics.map((topic, i) => (
        <fieldset key={i} className={styles.topic}>
          {topic.heading !== undefined && !single && (
            <legend className={styles.heading}>{topic.heading}</legend>
          )}
          <div className={styles.options}>
            {topic.options.map((option) => (
              <button
                key={option.number}
                type="button"
                className={styles.option}
                aria-pressed={single ? undefined : picks[i] === option.number}
                disabled={disabled}
                title={online ? undefined : "offline"}
                onClick={() => pick(i, option.number)}
              >
                {option.label}
              </button>
            ))}
          </div>
        </fieldset>
      ))}
      {!single && (
        <button
          type="button"
          className={styles.send}
          disabled={!complete || disabled}
          title={online ? undefined : "offline"}
          onClick={() => submit(picks)}
        >
          Send
        </button>
      )}
      {send.isError && (
        <p className={styles.error} role="alert">
          {send.error.message}
        </p>
      )}
    </div>
  );
}
