import styles from "./CodeView.module.css";

// One line of code, highlighted once its HTML is there.
export function LineText({ text, html }: { text: string; html: string | undefined }) {
  return html !== undefined ? (
    <span className={styles.text} dangerouslySetInnerHTML={{ __html: html }} />
  ) : (
    <span className={styles.text}>{text}</span>
  );
}
