import { Link } from "@tanstack/react-router";
import styles from "./BranchesScreen.module.css";

export function TaskLink({ prefix, id }: { prefix: string; id: string }) {
  return (
    <Link to="/p/$prefix/tasks/$id" params={{ prefix, id }} className={styles.taskLink}>
      {id}
    </Link>
  );
}
