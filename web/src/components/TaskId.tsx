import styles from "./TaskId.module.css";

// The ID drawn as a quiet rounded box. The prefix and number are separate
// spans only for color; the text content stays the plain ID so a selection
// copies it, and the box edge is CSS.
export function TaskId({
  id,
  size,
  className,
}: {
  id: string;
  size?: "lg";
  // Layout from the caller (flex, min-width). The look is this component's.
  className?: string | undefined;
}) {
  const cut = id.lastIndexOf("-") + 1;
  return (
    <span
      className={className ? `${styles.tag} ${className}` : styles.tag}
      data-testid="task-id"
      data-size={size}
    >
      {cut > 0 ? (
        <>
          <span className={styles.prefix} data-part="prefix">
            {id.slice(0, cut)}
          </span>
          <span className={styles.number} data-part="number">
            {id.slice(cut)}
          </span>
        </>
      ) : (
        id
      )}
    </span>
  );
}
